<?php

use Laneshift\Features;

function addClean(): void
{
    exec('rm -rf '.escapeshellarg(base_path('lanes')).' '.escapeshellarg(config_path('laneshift.php')).' '.escapeshellarg(base_path('.env')));
}

function addPublish(): void
{
    @mkdir(config_path(), 0775, true);
    copy(dirname(__DIR__).'/config/laneshift.php', config_path('laneshift.php'));
}

function addLane(string $name, string $kind): void
{
    @mkdir(base_path("lanes/$name"), 0775, true);
    file_put_contents(base_path("lanes/$name/".($kind === 'rust' ? 'Cargo.toml' : 'go.mod')), '');
}

beforeEach(fn () => addClean());
afterEach(fn () => addClean());

it('lists every feature with whether it is set up here', function () {
    $this->artisan('laneshift:add')->expectsOutputToContain('response-cache')->expectsOutputToContain('steps only')->assertSuccessful();
    // every docs page under docs/features is a feature
    foreach (glob(dirname(__DIR__).'/docs/features/*.md') as $page) {
        $slug = basename($page, '.md');
        if ($slug !== 'add') {
            expect(Features::all())->toHaveKey($slug);
        }
    }
});

it('points every feature at a docs page and heading that exist', function () {
    foreach (Features::all() as $name => $f) {
        [$slug, $anchor] = array_pad(explode('#', $f['page']), 2, null);
        $src = file_get_contents(dirname(__DIR__)."/docs/features/$slug.md");
        $anchor && expect(preg_match('/^#{2,5} '.preg_quote(ucfirst(str_replace('-', ' ', $anchor)), '/').'\b/mi', $src))->toBe(1, "$name: #$anchor");
    }
});

it('dry run prints the change and writes nothing', function () {
    addPublish();
    addLane('rust', 'rust');
    file_put_contents(base_path('.env'), "APP_NAME=x\n");
    $before = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add canary --dry-run')
        ->expectsOutputToContain('Would change')->expectsOutputToContain('CACHE_STORE=redis')->expectsOutputToContain("'canary'")
        ->expectsOutputToContain('Undo:')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toBe($before)
        ->and(file_get_contents(base_path('.env')))->toBe("APP_NAME=x\n")
        ->and(file_exists(storage_path('laneshift/config.json')))->toBeFalse();
});

it('applies a route and an env key, then is idempotent', function () {
    addPublish();
    addLane('rust', 'rust');
    file_put_contents(base_path('.env'), "APP_NAME=x\n");
    $this->artisan('laneshift:add rate-limit')->expectsOutputToContain('Changed:')->expectsOutputToContain('Undo:')->assertSuccessful();
    $cfg = file_get_contents(config_path('laneshift.php'));
    expect($cfg)->toContain("['path' => '/lane-demo/rate-limit/*', 'lane' => 'rust']")
        ->and(file_exists(storage_path('laneshift/config.json')))->toBeTrue();
    $this->artisan('laneshift:add rate-limit')->expectsOutputToContain('already in config/laneshift.php')->assertSuccessful();
    expect(substr_count(file_get_contents(config_path('laneshift.php')), '/lane-demo/rate-limit/*'))->toBe(1);

    $this->artisan('laneshift:add response-cache')->assertSuccessful();
    $this->artisan('laneshift:add response-cache')->expectsOutputToContain('.env already has CACHE_STORE=redis')->assertSuccessful();
    expect(substr_count(file_get_contents(base_path('.env')), 'CACHE_STORE'))->toBe(1)
        ->and(file_get_contents(config_path('laneshift.php')))->toContain("'cache' => ['ttl' => 60, 'tags' => ['demo']]");
});

it('keeps the user\'s own config and .env values', function () {
    addPublish();
    addLane('go', 'go');
    file_put_contents(config_path('laneshift.php'), str_replace("'routes' => [\n", "'routes' => [\n        ['path' => '/lane-demo/sessions/*', 'lane' => 'go', 'methods' => ['GET']],\n", file_get_contents(config_path('laneshift.php'))));
    file_put_contents(base_path('.env'), "CACHE_STORE=database\n");
    $cfg = file_get_contents(config_path('laneshift.php'));
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('already in config/laneshift.php')->assertSuccessful();
    $this->artisan('laneshift:add cache')->expectsOutputToContain('.env has CACHE_STORE=database')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toBe($cfg)
        ->and(file_get_contents(base_path('.env')))->toBe("CACHE_STORE=database\n");
    $this->artisan('laneshift:add cache --force')->assertSuccessful();
    expect(file_get_contents(base_path('.env')))->toContain('CACHE_STORE=redis')->not->toContain('database');
});

it('uses --route and --lane, and a canary that RouteMap accepts', function () {
    addPublish();
    addLane('reports', 'go');
    $this->artisan('laneshift:add shadow --lane=reports --route=/reports/*')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("['path' => '/reports/*', 'lane' => 'go', 'shadow' => true]");
    $this->artisan('laneshift:add canary --lane=reports')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'canary' => ['percent' => 10, 'lane' => 'go', 'sticky' => 'session']");
});

it('pins a page for livewire only when told which', function () {
    addPublish();
    $this->artisan('laneshift:add livewire')->expectsOutputToContain('pass --route=')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->not->toContain("'pins'");
    $this->artisan('laneshift:add livewire --route=/dashboard')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->toContain("'pins' => ['/dashboard']");
    $this->artisan('laneshift:add livewire --route=/dashboard')->expectsOutputToContain('already pinned')->assertSuccessful();
});

it('skips with a pointer to install when there is no lane or config', function () {
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('laneshift:install')->assertSuccessful();
    addPublish();
    $this->artisan('laneshift:add sessions')->expectsOutputToContain('No lane project yet')->assertSuccessful();
    expect(file_get_contents(config_path('laneshift.php')))->not->toContain('lane-demo');
});

it('prints the steps for a feature with nothing to generate', function () {
    $this->artisan('laneshift:add signed-urls')->expectsOutputToContain('Nothing is generated')->expectsOutputToContain('Do by hand:')->expectsOutputToContain('nothing to undo')->assertSuccessful();
});

it('make-lane installs the config and starter lanes once', function () {
    $this->artisan('laneshift:add make-lane')->assertSuccessful();
    expect(file_exists(config_path('laneshift.php')))->toBeTrue()->and(file_exists(base_path('lanes/rust/Cargo.toml')))->toBeTrue();
    $this->artisan('laneshift:add make-lane')->expectsOutputToContain('already here')->assertSuccessful();
});

it('rejects a bad feature, lane or route', function () {
    $this->artisan('laneshift:add nope')->assertFailed();
    $this->artisan('laneshift:add cache --lane=Bad_Name')->assertFailed();
    $this->artisan('laneshift:add cache --lane=ghost')->assertFailed();
    $this->artisan('laneshift:add route-map --route=/a\'b')->assertFailed();
});
