<?php

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

beforeEach(function () {
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')));
    Schema::create('posts', function (Blueprint $t) {
        $t->id();
        $t->string('type');
        $t->json('meta')->nullable();
        $t->timestamps();
    });
});
afterEach(fn () => exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php'))));

it('scaffolds a go lane with health, maintenance, flags and models', function () {
    $this->artisan('laneshift:make:lane go reports --route=/reports/*')->assertSuccessful();
    $d = base_path('lanes/reports');
    foreach (['go.mod', 'main.go', 'laneshift.go', 'models/models.go'] as $f) {
        expect(file_exists("$d/$f"))->toBeTrue($f);
    }
    expect(file_get_contents("$d/main.go"))->toContain('"/reports/"', '/__laneshift/health', 'flagEnabled')
        ->and(file_get_contents("$d/go.mod"))->toContain('module laneshift.local/lane-reports')
        ->and(file_get_contents("$d/models/models.go"))->toContain('type Post struct');
    if (shell_exec('which go')) {
        exec("cd $d && go vet ./... 2>&1 && test -z \"\$(gofmt -l .)\" && go build -o /dev/null . 2>&1", $o, $c);
        expect($c)->toBe(0, implode("\n", $o));
    }
});

it('scaffolds a rust lane; models only add deps when present', function () {
    $this->artisan('laneshift:make:lane rust reports')->assertSuccessful();
    $d = base_path('lanes/reports');
    expect(file_get_contents("$d/src/main.rs"))->toContain('mod models;', 'starts_with("/reports/")', '/__laneshift/health')
        ->and(file_get_contents("$d/Cargo.toml"))->toContain('name = "reports"', 'sqlx')
        ->and(file_get_contents("$d/src/models.rs"))->toContain('pub struct Post');
    config(['laneshift.models.paths' => []]);
    $this->artisan('laneshift:make:lane rust plain --force')->assertSuccessful();
    expect(file_get_contents(base_path('lanes/plain/Cargo.toml')))->not->toContain('sqlx')
        ->and(file_get_contents(base_path('lanes/plain/src/main.rs')))->not->toContain('mod models;');
    if (shell_exec('which cargo') && getenv('LANESHIFT_SLOW')) {
        exec("cd $d && cargo build --offline 2>&1 || cargo build 2>&1", $o, $c);
        expect($c)->toBe(0, implode("\n", $o));
    }
});

it('wires config/laneshift.php when it is the published shape', function () {
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
    $this->artisan('laneshift:make:lane rust reports --route=/reports/*')->expectsOutputToContain('wired config')->assertSuccessful();
    $cfg = file_get_contents(config_path('laneshift.php'));
    expect($cfg)->toContain("['path' => '/reports/*', 'lane' => 'rust']")->toContain("base_path('lanes/reports')");
    $this->artisan('laneshift:make:lane rust reports --route=/reports/*')->expectsOutputToContain('skip')->assertSuccessful();
    expect(substr_count(file_get_contents(config_path('laneshift.php')), "'/reports/*'"))->toBe(1);
});

it('rejects bad input', function () {
    $this->artisan('laneshift:make:lane python x')->assertFailed();
    $this->artisan('laneshift:make:lane go Bad_Name')->assertFailed();
    $this->artisan('laneshift:make:lane go ok --route=/nostar')->assertFailed();
});

it('dry run prints the scaffold and writes nothing', function () {
    $this->artisan('laneshift:make:lane go reports --dry-run')->expectsOutputToContain('nothing written')->assertSuccessful();
    expect(is_dir(base_path('lanes/reports')))->toBeFalse();
});

it('says the route is already wired, and where, instead of asking for a hand edit', function () {
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
    file_put_contents(config_path('laneshift.php'), str_replace("'routes' => [\n", "'routes' => [\n        ['path' => '/export/*', 'lane' => 'go'],\n", file_get_contents(config_path('laneshift.php'))));
    $this->artisan('laneshift:make:lane go export --route=/export/*')
        ->expectsOutputToContain("Route /export/* is already in config/laneshift.php (line")
        ->doesntExpectOutputToContain('Wire it by hand')
        ->assertSuccessful();
});
