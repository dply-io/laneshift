<?php

use Laneshift\Commands\ExportConfigCommand;
use Laneshift\RouteMap;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Laneshift\Flags;
use Laneshift\Maintenance;

/** Real Redis only: set LANESHIFT_TEST_REDIS=127.0.0.1:6391 (docker run -p 6391:6379 redis:7-alpine). */
function redisAddr(): ?array
{
    [$h, $p] = explode(':', getenv('LANESHIFT_TEST_REDIS') ?: '127.0.0.1:6391') + [1 => 6391];
    $s = @fsockopen($h, (int) $p, $e, $m, 0.3);

    return $s ? [$h, (int) $p] : null;
}

it('stores flags like the lanes expect: forever cache entry, serialized array', function () {
    $f = app(Flags::class);
    expect($f->enabled('x'))->toBeFalse();
    $f->set('new-checkout');
    $f->set('rollout', ['percentage' => 40, 'users' => [7, 'ann'], 'lanes' => ['rust']]);
    $f->set('off', false);
    expect(Cache::get('laneshift:feature:rollout'))->toBe(['enabled' => true, 'percentage' => 40, 'users' => ['7', 'ann'], 'lanes' => ['rust']])
        ->and(serialize(Cache::get('laneshift:feature:new-checkout')))->toBe('a:4:{s:7:"enabled";b:1;s:10:"percentage";i:100;s:5:"users";a:0:{}s:5:"lanes";a:0:{}}')
        ->and($f->enabled('new-checkout'))->toBeTrue()->and($f->enabled('off'))->toBeFalse()
        ->and(array_keys($f->all()))->toBe(['new-checkout', 'off', 'rollout']);
    Cache::forever('laneshift:feature:bare', true); // lane-written shorthand
    expect($f->enabled('bare'))->toBeTrue();
    $f->forget('rollout');
    expect($f->all())->not->toHaveKey('rollout')->and(Cache::has('laneshift:feature:rollout'))->toBeFalse();
});

it('evaluates users, lanes and percentage like the lanes', function () {
    $f = app(Flags::class);
    $f->set('r', ['percentage' => 50, 'users' => ['vip'], 'lanes' => ['php', 'go']]);
    expect($f->enabled('r', 'vip'))->toBeTrue()                      // listed user
        ->and($f->enabled('r', null))->toBeFalse()                   // guest below 100%
        ->and($f->enabled('r', 'u1', 'rust'))->toBeFalse()           // lane filter
        ->and($f->enabled('r', 'u1'))->toBe(Flags::bucket('r', 'u1') < 50)
        ->and(Flags::bucket('x', 'y'))->toBe(crc32('x:y') % 100);
    $f->set('half', ['percentage' => 0]);
    expect($f->enabled('half', 'u1'))->toBeFalse();
});

it('flags command lists, sets and forgets', function () {
    memRedisFlags();
    $this->artisan('laneshift:flags list')->expectsOutputToContain('No flags set')->assertSuccessful();
    $this->artisan('laneshift:flags set beta')->assertSuccessful();
    $this->artisan('laneshift:flags set pct 40 --users=1,2 --lanes=rust')->assertSuccessful();
    $this->artisan('laneshift:flags set bad nope')->assertFailed();
    $this->artisan('laneshift:flags list')->expectsOutputToContain('beta')->assertSuccessful();
    $this->artisan('laneshift:flags forget beta')->assertSuccessful();
    expect(app(Flags::class)->get('pct'))->toBe(['enabled' => true, 'percentage' => 40, 'users' => ['1', '2'], 'lanes' => ['rust']])
        ->and(array_keys(app(Flags::class)->all()))->toBe(['pct']);
});

it('decides maintenance like Laravel: except, redirect, status, retry', function () {
    expect(Maintenance::decide('/x', null))->toBeNull()
        ->and(Maintenance::decide('/x', ['status' => 503, 'retry' => 60]))->toBe(['status' => 503, 'headers' => ['Retry-After' => '60']])
        ->and(Maintenance::decide('/__laneshift/health', ['status' => 503]))->toBeNull()
        ->and(Maintenance::decide('/admin/users', ['except' => ['admin/*']]))->toBeNull()
        ->and(Maintenance::decide('/shop', ['except' => ['admin/*'], 'status' => 502, 'refresh' => 5]))->toBe(['status' => 502, 'headers' => ['Refresh' => '5']])
        ->and(Maintenance::decide('/a', ['redirect' => '/down']))->toBe(['status' => 302, 'headers' => ['Location' => '/down']])
        ->and(Maintenance::decide('/down', ['redirect' => '/down']))->toBe(['status' => 503, 'headers' => []]);
});

it('reads the cache maintenance driver and fails closed on a broken file', function () {
    config(['app.maintenance.driver' => 'cache', 'app.maintenance.store' => 'array', 'cache.default' => 'array']);
    $this->artisan('up');
    expect(Maintenance::payload())->toBeNull();
    Cache::forever('illuminate:foundation:down', ['status' => 503, 'retry' => 5]);
    expect(Maintenance::payload())->toMatchArray(['retry' => 5]);
    Cache::forget('illuminate:foundation:down');
    file_put_contents(Maintenance::file(), '{broken');
    expect(Maintenance::payload())->toBe([])->and(Maintenance::decide('/x', Maintenance::payload()))->toBe(['status' => 503, 'headers' => []]);
    @unlink(Maintenance::file());
});

it('reads the real down file written by artisan down', function () {
    $this->artisan('up');
    expect(Maintenance::payload())->toBeNull();
    $this->artisan('down --retry=30 --status=503');
    expect(Maintenance::payload())->toMatchArray(['retry' => 30, 'status' => 503]);
    $this->artisan('up');
});

/** Builds the scaffolded lane, runs it against real Redis and the real down file, and probes it over HTTP. */
dataset('lane kinds', fn () => array_keys(array_filter([
    'go' => shell_exec('which go'),
    'rust' => getenv('LANESHIFT_SLOW') ? shell_exec('which cargo') : null, // cargo + sqlx-free build, ~10s cold
])));

it('scaffolded lane honors artisan down and shared flags', function (string $kind) {
    if (! ($addr = redisAddr())) {
        $this->markTestSkipped('no redis (set LANESHIFT_TEST_REDIS)');
    }
    config(['database.redis.default' => ['host' => $addr[0], 'port' => $addr[1], 'database' => 5], 'database.redis.cache' => ['host' => $addr[0], 'port' => $addr[1], 'database' => 6],
        'database.redis.options.prefix' => 'lstest_', 'database.redis.client' => 'phpredis',
        'cache.default' => 'redis', 'cache.prefix' => 'lscache-', 'cache.stores.redis.connection' => 'cache']);
    $this->app->forgetInstance(Flags::class);
    $this->app->forgetInstance('redis');
    $this->app->forgetInstance('cache');
    $this->app->forgetInstance('cache.store');
    $flags = app(Flags::class);
    $flags->forget('example');
    $this->artisan('up');
    exec('rm -rf '.escapeshellarg(base_path('lanes')));
    $this->artisan("laneshift:make:lane $kind probe --route=/probe/*")->assertSuccessful();
    $dir = base_path('lanes/probe');
    $target = getenv('CARGO_TARGET_DIR') ?: "$dir/target";
    $bin = $kind === 'go' ? "$dir/probe-bin" : "$target/debug/probe";
    exec($kind === 'go' ? "cd $dir && go build -o probe-bin . 2>&1" : "cd $dir && CARGO_TARGET_DIR=$target cargo build 2>&1", $o, $c);
    expect($c)->toBe(0, implode("\n", $o));
    $sock = stream_socket_server('tcp://127.0.0.1:0');
    $port = (int) explode(':', stream_socket_get_name($sock, false))[1];
    fclose($sock);
    // a default app keeps the cache on its own database: the lane learns which from the export
    ExportConfigCommand::write(app(RouteMap::class), $config = $this->tmp.'/lane-config.json');
    $proc = proc_open([$bin], [1 => ['file', '/dev/null', 'w'], 2 => ['file', '/dev/null', 'w']], $pipes, $dir, [
        'PORT' => (string) $port, 'REDIS_URL' => "redis://$addr[0]:$addr[1]/5", // the prefixes come from the export
        'LANESHIFT_DOWN_FILE' => Maintenance::file(), 'APP_MAINTENANCE_DRIVER' => 'cache', 'LANESHIFT_CONFIG' => $config,
    ]);
    try {
        $base = "http://127.0.0.1:$port";
        for ($i = 0; $i < 50 && ! @fsockopen('127.0.0.1', $port); $i++) {
            usleep(100000);
        }
        $get = fn ($p) => Http::withHeaders(['Accept' => 'application/json'])->get($base.$p);
        // up: health + route, flag off then on (written by PHP, read by the lane)
        expect($get('/__laneshift/health')->json())->toMatchArray(['ok' => true, 'lane' => $kind, 'maintenance' => false]);
        expect($get('/probe/x')->json())->toMatchArray(['lane' => $kind, 'flag_example' => false]);
        $flags->set('example', true);
        expect($get('/probe/x')->json('flag_example'))->toBeTrue();
        $flags->set('example', false);
        expect($get('/probe/x')->json('flag_example'))->toBeFalse();
        // rollout + users + lanes: the lane must agree with PHP's evaluation for every user
        $flags->set('example', ['percentage' => 50, 'users' => ['vip'], 'lanes' => [$kind]]);
        foreach (['vip', 'u1', 'u2', 'u3', 'u4', 'u5', 'u6'] as $u) {
            expect($get("/probe/x?user=$u")->json('flag_example'))->toBe($flags->enabled('example', $u, $kind), $u);
        }
        expect($get('/probe/x')->json('flag_example'))->toBeFalse();   // guest below 100%
        $flags->set('example', ['lanes' => ['elsewhere']]);
        expect($get('/probe/x')->json('flag_example'))->toBeFalse();   // lane filter
        $flags->set('example', true);
        // down: 503 + Retry-After, health still ok but reports it
        $this->artisan('down --retry=45');
        $r = $get('/probe/x');
        expect($r->status())->toBe(503)->and($r->header('Retry-After'))->toBe('45')->and($r->json('message'))->toBe('Service Unavailable');
        expect($get('/__laneshift/health')->json())->toMatchArray(['ok' => true, 'maintenance' => true]);
        // except paths (set by a custom down file) pass through
        file_put_contents(Maintenance::file(), json_encode(['except' => ['probe/open*'], 'status' => 503]));
        expect($get('/probe/open/1')->status())->toBe(200)->and($get('/probe/closed')->status())->toBe(503);
        $this->artisan('up');
        expect($get('/probe/x')->status())->toBe(200);
        // cache driver: PHP-serialized payload under illuminate:foundation:down
        Cache::forever('illuminate:foundation:down', ['except' => ['probe/open*'], 'redirect' => null, 'retry' => 9, 'refresh' => null, 'secret' => null, 'status' => 503, 'template' => null]);
        $r = $get('/probe/x');
        expect($r->status())->toBe(503)->and($r->header('Retry-After'))->toBe('9')->and($get('/probe/open/2')->status())->toBe(200);
        Cache::forget('illuminate:foundation:down');
        expect($get('/probe/x')->status())->toBe(200);
        // unreadable down file fails closed
        file_put_contents(Maintenance::file(), '{not json');
        expect($get('/probe/x')->status())->toBe(503);
    } finally {
        proc_terminate($proc);
        proc_close($proc);
        $flags->forget('example');
        $this->artisan('up');
        exec('rm -rf '.escapeshellarg(base_path('lanes')));
    }
})->with('lane kinds');

/** A RedisStore by type (what the command checks) that keeps its entries in memory. */
class MemRedisStore extends \Illuminate\Cache\RedisStore
{
    public array $d = [];

    public function __construct() {}

    public function get($key) { return $this->d[$key] ?? null; }

    public function forever($key, $value) { $this->d[$key] = $value; return true; }

    public function forget($key) { unset($this->d[$key]); return true; }
}

it('flags set and forget refuse a cache store that is not Redis, naming the fix', function () {
    $this->artisan('laneshift:flags set beta')->expectsOutputToContain('CACHE_STORE=redis')->assertFailed();
    $this->artisan('laneshift:flags forget beta')->expectsOutputToContain('Redis cache store')->assertFailed();
    expect(app(Flags::class)->get('beta'))->toBeNull();
    $this->artisan('laneshift:flags list')->assertSuccessful();
});

function memRedisFlags(): \Illuminate\Cache\Repository
{
    $repo = new \Illuminate\Cache\Repository(new MemRedisStore);
    app()->instance(Flags::class, new Flags($repo));
    Cache::extend('memredis', fn () => $repo);
    config(['cache.stores.mem' => ['driver' => 'memredis'], 'laneshift.flags.store' => 'mem']);

    return $repo;
}

it('flags set works on a Redis cache store', function () {
    $repo = memRedisFlags();
    $this->artisan('laneshift:flags set beta 40')->expectsOutputToContain('set beta 40')->assertSuccessful();
    expect($repo->get('laneshift:feature:beta')['percentage'])->toBe(40);
});
