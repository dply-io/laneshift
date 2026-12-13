<?php

use Illuminate\Support\Facades\Http;
use Laneshift\Fallback;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;
use Laneshift\RouteMap;

function fbSchema(): void
{
    Schema::create('migrations', fn (Blueprint $t) => [$t->increments('id'), $t->string('migration'), $t->integer('batch')]);
    Schema::create('failed_jobs', function (Blueprint $t) {
        $t->id(); $t->string('uuid'); $t->text('connection'); $t->text('queue'); $t->longText('payload'); $t->longText('exception'); $t->timestamp('failed_at');
    });
    Schema::create('sessions', function (Blueprint $t) {
        $t->string('id'); $t->foreignId('user_id')->nullable(); $t->longText('payload'); $t->integer('last_activity');
    });
}

class MemFallback extends Fallback
{
    public ?string $v = null;

    public function live(): ?string { return $this->v; }

    protected function write(string $lane): void { $this->v = $lane; }

    public function clear(): void { $this->v = null; }
}

function withFallback(array $cfg): MemFallback
{
    config(['laneshift.fallback_lane' => $cfg['lane'] ?? 'php', 'laneshift.fallback_failover' => $cfg['failover'] ?? null,
        'laneshift.routes' => $cfg['routes'] ?? config('laneshift.routes')]);
    app()->forgetInstance(RouteMap::class);
    app()->instance(Fallback::class, $f = new MemFallback);

    return $f;
}

it('sends unmatched requests to the fallback lane and keeps pins', function () {
    $m = new RouteMap(['lanes' => ['rust' => ['url' => 'http://x:1']], 'fallback_lane' => 'rust',
        'routes' => [['path' => '/pinned*', 'lane' => 'php'], ['path' => '/go', 'lane' => 'rust']]]);
    expect($m->validate())->toBe([])
        ->and($m->laneFor('/about'))->toBe('rust')->and($m->laneFor('/pinned/x'))->toBe('php');
    expect($m->export())->toMatchArray(['fallback_lane' => 'rust'])->not->toHaveKey('fallback_failover');
    expect((new RouteMap(['lanes' => []]))->export())->not->toHaveKey('fallback_lane');
});

it('validates fallback_lane and fallback_failover', function () {
    $m = new RouteMap(['lanes' => ['rust' => ['url' => 'http://x:1']], 'fallback_lane' => 'go', 'fallback_failover' => 'python']);
    expect($m->validate())->toHaveCount(2);
    expect((new RouteMap(['lanes' => ['go' => ['url' => 'http://x:1']], 'fallback_lane' => 'go', 'fallback_failover' => 'php']))->validate())->toBe([]);
});

it('laneshift:fallback sets, shows and clears the override', function () {
    $f = withFallback(['lane' => 'php']);
    $this->artisan('laneshift:fallback rust')->expectsOutputToContain('fallback lane: rust (config php, live rust)')->assertSuccessful();
    expect($f->v)->toBe('rust');
    $this->artisan('laneshift:fallback status')->expectsOutputToContain('fallback lane: rust')->assertSuccessful();
    $this->artisan('laneshift:fallback --clear')->expectsOutputToContain('fallback lane: php (config php, live not set)')->assertSuccessful();
    $this->artisan('laneshift:fallback cobol')->assertFailed();
});

it('doctor warns about an unhealthy fallback lane and a missing or too broad pinned list, without failing', function () {
    fbSchema();
    withFallback(['lane' => 'rust']);
    $rustUp = false; // Http::fake stubs stack (first wins), so one stub reads this switch
    Http::fake(function ($r) use (&$rustUp) {
        return str_contains($r->url(), ':7001') ? ($rustUp ? Http::response(['ok' => true, 'lane' => 'rust']) : Http::response('boom', 500)) : Http::response(['ok' => true, 'lane' => 'go']);
    });
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('fallback lane rust is not healthy')->expectsOutputToContain('no route is pinned to php');

    withFallback(['lane' => 'go', 'routes' => [['path' => '/*', 'lane' => 'php']]]);
    $rustUp = true;
    $this->artisan('laneshift:export-config');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('pinned to php for GET')->expectsOutputToContain('All good')->assertSuccessful();
});
