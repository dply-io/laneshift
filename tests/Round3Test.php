<?php

use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Redis as LaravelRedis;
use Laneshift\Cache;
use Laneshift\Canary;
use Laneshift\ExportExtras;
use Laneshift\RouteMap;
use Laneshift\Top;

function canaryRoutes(): array
{
    return [
        ['path' => '/api/v2/*', 'lane' => 'php', 'methods' => ['get', 'POST'], 'canary' => ['percent' => 10, 'lane' => 'rust', 'sticky' => 'session',
            'rollback' => ['max_error_rate' => 0.05, 'max_diff_rate' => 0.1, 'min_requests' => 50, 'window_seconds' => 60]]],
        ['path' => '/shop/*', 'lane' => 'rust', 'canary' => ['percent' => 5, 'lane' => 'php', 'sticky' => 'ip'], 'cache' => ['ttl' => 30, 'vary' => ['Accept-Language'], 'tags' => ['products']]],
    ];
}

function useRedis(): void
{
    $addr = redisAddr();
    if (! $addr) {
        test()->markTestSkipped('no redis (set LANESHIFT_TEST_REDIS, e.g. docker run -p 6391:6379 redis:7-alpine)');
    }
    config(['database.redis.default' => ['host' => $addr[0], 'port' => $addr[1], 'database' => 6], 'database.redis.cache' => ['host' => $addr[0], 'port' => $addr[1], 'database' => 6],
        'database.redis.client' => 'phpredis', 'database.redis.options.prefix' => 'lp_', 'cache.default' => 'redis', 'cache.prefix' => 'r3-', 'cache.stores.redis.connection' => 'cache',
        'laneshift.routes' => canaryRoutes(), 'laneshift.flags.store' => 'redis']);
    app()->forgetInstance('redis');
    app()->forgetInstance(RouteMap::class);
    LaravelRedis::connection('cache')->flushdb();
}

it('validates and exports canary and cache options', function () {
    $lanes = ['lanes' => ['rust' => ['url' => 'http://127.0.0.1:7001']]];
    $map = new RouteMap($lanes + ['routes' => canaryRoutes()]);
    expect($map->validate())->toBe([]);
    $e = $map->export()['routes'];
    expect($e[0]['canary'])->toBe(['percent' => 10, 'lane' => 'rust', 'sticky' => 'session', 'rollback' => ['max_error_rate' => 0.05, 'max_diff_rate' => 0.1, 'min_requests' => 50, 'window_seconds' => 60]])
        ->and($e[1]['canary'])->toBe(['percent' => 5, 'lane' => 'php', 'sticky' => 'ip'])
        ->and($e[1]['cache'])->toBe(['ttl' => 30, 'vary' => ['Accept-Language'], 'tags' => ['products']]);

    $bad = fn (array $r) => (new RouteMap($lanes + ['routes' => [$r + ['path' => '/x', 'lane' => isset($r['canary']) ? 'php' : 'rust']]]))->validate();
    expect($bad(['canary' => ['percent' => 101, 'lane' => 'rust']]))->toHaveCount(1)
        ->and($bad(['canary' => ['percent' => 5, 'lane' => 'php']]))->toHaveCount(1)          // same lane
        ->and($bad(['canary' => ['percent' => 5, 'lane' => 'go']]))->toHaveCount(1)           // unconfigured
        ->and($bad(['canary' => ['percent' => 5, 'lane' => 'rust', 'sticky' => 'cookie']]))->toHaveCount(1)
        ->and($bad(['canary' => ['percent' => 5, 'lane' => 'rust', 'rollback' => ['max_error_rate' => 2, 'min_requests' => 0]]]))->toHaveCount(2)
        ->and($bad(['cache' => ['ttl' => 0]]))->toHaveCount(1)
        ->and($bad(['cache' => ['ttl' => 5, 'tags' => ['a,b']]]))->toHaveCount(1);
    expect((new RouteMap($lanes + ['routes' => [['path' => '/x', 'lane' => 'rust', 'canary' => ['percent' => 5, 'lane' => 'rust']]]]))->validate())->not->toBeEmpty();
    // one side must be php
    $two = ['lanes' => ['rust' => ['url' => 'http://a'], 'go' => ['url' => 'http://b']], 'routes' => [['path' => '/x', 'lane' => 'rust', 'canary' => ['percent' => 5, 'lane' => 'go']]]];
    expect((new RouteMap($two))->validate())->toHaveCount(1);
});

it('keeps the canary route key stable: md5 of METHODS|path', function () {
    expect(Canary::routeKey(['path' => '/api/v2/*', 'methods' => ['get', 'POST']]))->toBe(md5('GET,POST|/api/v2/*'))
        ->and(Canary::routeKey(['path' => '/a', 'methods' => ['post', 'GET', 'get']]))->toBe(md5('GET,POST|/a')) // as the proxy
        ->and(Canary::routeKey(['path' => '/a']))->toBe(md5('|/a'));
});

it('canary list/set/promote/rollback write the §21 hash the proxy reads', function () {
    useRedis();
    $r = LaravelRedis::connection('cache');
    $key = 'r3-laneshift:canary:'.md5('GET,POST|/api/v2/*');

    $this->artisan('laneshift:canary list')->expectsOutputToContain('/api/v2/*')->assertSuccessful();
    $this->artisan('laneshift:canary set /api/v2/* 25')->assertSuccessful();
    $h = $r->hgetall($key);
    expect($h['percent'])->toBe('25')->and($h)->toHaveKey('updated_at')->and($h)->not->toHaveKey('rolled_back_at');

    $this->artisan('laneshift:canary rollback /api/v2/*')->assertSuccessful();
    $h = $r->hgetall($key);
    expect($h['percent'])->toBe('0')->and($h['reason'])->toBe('manual')->and((int) $h['rolled_back_at'])->toBeGreaterThan(time() - 5);
    $this->artisan('laneshift:canary list')->expectsOutputToContain('rolled back')->assertSuccessful();

    $this->artisan('laneshift:canary promote /api/v2/*')->assertSuccessful();
    $h = $r->hgetall($key);
    expect($h['percent'])->toBe('100')->and($h)->not->toHaveKey('rolled_back_at')->and($h)->not->toHaveKey('reason');

    // the proxy may have rolled back on its own: PHP reads that state too
    $r->hmset($key, ['percent' => 0, 'rolled_back_at' => 1700000000, 'reason' => 'error_rate 0.2 > 0.05', 'updated_at' => 1700000000]);
    $s = app(Canary::class ?? null) ?? null;
    $c = new Canary(app(RouteMap::class));
    expect($c->state($c->routes()[0]))->toBe(['percent' => 0, 'rolled_back_at' => 1700000000, 'reason' => 'error_rate 0.2 > 0.05', 'updated_at' => 1700000000]);

    $this->artisan('laneshift:canary set /api/v2/* 101')->assertFailed();
    $this->artisan('laneshift:canary set /nope 5')->assertFailed();
    $this->artisan('laneshift:canary set '.md5('|/shop/*').' 7')->assertSuccessful(); // by route key
    expect($r->hget('r3-laneshift:canary:'.md5('|/shop/*'), 'percent'))->toBe('7');
});

it('forgetTag deletes tagged entries and the tag set atomically, leaving other tags', function () {
    useRedis();
    $r = LaravelRedis::connection('cache');
    // what the proxy writes: entry JSON + tag set of full entry keys
    foreach (['a', 'b', 'c'] as $i) {
        $r->set("r3-laneshift:rcache:$i", json_encode(['status' => 200, 'headers' => [], 'body_b64' => '']), 'EX', 60);
    }
    $r->sadd('r3-laneshift:rctag:products', 'lp_r3-laneshift:rcache:a', 'lp_r3-laneshift:rcache:b');
    $r->sadd('r3-laneshift:rctag:other', 'lp_r3-laneshift:rcache:c');

    expect(Cache::forgetTag('products'))->toBe(2)
        ->and($r->exists('r3-laneshift:rcache:a', 'r3-laneshift:rcache:b', 'r3-laneshift:rctag:products'))->toBe(0)
        ->and($r->exists('r3-laneshift:rcache:c'))->toBe(1)
        ->and(Cache::forgetTag('missing'))->toBe(0);

    $this->artisan('laneshift:cache:forget --tag=other')->expectsOutputToContain('1 cached')->assertSuccessful();
    expect($r->exists('r3-laneshift:rcache:c'))->toBe(0);

    $r->set('r3-laneshift:rcache:z', 'x');
    $r->sadd('r3-laneshift:rctag:t', 'lp_r3-laneshift:rcache:z');
    $r->set('r3-keepme', 'x');
    $this->artisan('laneshift:cache:forget --all')->assertSuccessful();
    expect($r->exists('r3-laneshift:rcache:z', 'r3-laneshift:rctag:t'))->toBe(0)->and($r->exists('r3-keepme'))->toBe(1);

    $this->artisan('laneshift:cache:forget')->assertFailed();
    $this->artisan('laneshift:cache:forget --tag=a --all')->assertFailed();
});

it('exports disks, broadcast and console from real Laravel config with 0600', function () {
    config([
        'filesystems.disks.s3' => ['driver' => 's3', 'key' => 'AK', 'secret' => 'SK', 'region' => 'eu-west-1', 'bucket' => 'b', 'url' => null, 'endpoint' => 'http://minio:9000', 'use_path_style_endpoint' => true, 'throw' => false],
        'filesystems.disks.ftp' => ['driver' => 'ftp', 'host' => 'x'],
        'broadcasting.default' => 'reverb',
        'broadcasting.connections.reverb' => ['driver' => 'reverb', 'key' => 'k', 'secret' => 's', 'app_id' => 123, 'options' => ['host' => 'localhost', 'port' => 8080, 'scheme' => 'http', 'useTLS' => false]],
        'laneshift.console.token' => 'tok',
    ]);
    $this->artisan('laneshift:export-config')->assertSuccessful();
    $f = storage_path('laneshift/config.json');
    $j = json_decode(file_get_contents($f), true);
    expect(substr(sprintf('%o', fileperms($f)), -4))->toBe('0600')
        ->and($j['disks']['s3'])->toBe(['driver' => 's3', 'key' => 'AK', 'secret' => 'SK', 'region' => 'eu-west-1', 'bucket' => 'b', 'endpoint' => 'http://minio:9000', 'use_path_style_endpoint' => true])
        ->and($j['disks'])->not->toHaveKey('ftp')
        ->and($j['disks']['local'])->toHaveKeys(['driver', 'root'])
        ->and($j['broadcast'])->toBe(['driver' => 'reverb', 'app_id' => '123', 'key' => 'k', 'secret' => 's', 'host' => 'localhost', 'port' => 8080, 'scheme' => 'http'])
        ->and($j['console'])->toBe(['token' => 'tok'])
        ->and($j['routes'])->toBeArray();
});

it('derives pusher host from cluster and omits empty sections', function () {
    $b = ExportExtras::broadcast(['default' => 'pusher', 'connections' => ['pusher' => ['driver' => 'pusher', 'key' => 'k', 'secret' => 's', 'app_id' => '9', 'options' => ['cluster' => 'mt1', 'useTLS' => true]]]]);
    expect($b)->toBe(['driver' => 'pusher', 'app_id' => '9', 'key' => 'k', 'secret' => 's', 'host' => 'api-mt1.pusher.com', 'port' => 443, 'scheme' => 'https'])
        ->and(ExportExtras::broadcast(['default' => 'log', 'connections' => ['log' => ['driver' => 'log']]]))->toBeNull()
        ->and(ExportExtras::console(['token' => null]))->toBeNull();
});

it('laneshift:top renders the proxy stats as tables, sending the bearer token', function () {
    Http::fake(['*' => Http::response([
        'uptime_seconds' => 3725,
        'lanes' => ['rust' => ['rps' => 12.5, 'p50' => 1.2, 'p95' => 4.8, 'p99' => 9, 'errors' => 2, 'inflight' => 1], 'php' => ['rps' => 3, 'p50' => 20, 'p95' => 80, 'p99' => 120, 'errors' => 0, 'inflight' => 0]],
        'routes' => [['path' => '/api/v2/*', 'lane' => 'php', 'hits' => 340, 'canary' => ['percent' => 10, 'lane' => 'rust', 'rolled_back_at' => 5], 'cache_hit_rate' => 0.75, 'shadow_diff_rate' => 0.01]],
    ])]);
    $this->artisan('laneshift:top --once --token=tok --url=http://127.0.0.1:8080/__laneshift/stats')
        ->expectsOutputToContain('uptime 1h 02m 05s')->expectsOutputToContain('12.5')->expectsOutputToContain('10% rust ROLLED BACK | 75.0%')->assertSuccessful();
    Http::assertSent(fn ($r) => $r->hasHeader('Authorization', 'Bearer tok') && $r->url() === 'http://127.0.0.1:8080/__laneshift/stats');
    expect(Top::lanes([])[1])->toBe([]);
});

it('laneshift:top explains a refused console', function () {
    Http::fake(['*' => Http::response('no', 401)]);
    $this->artisan('laneshift:top --once')->expectsOutputToContain('console.token')->assertFailed();
});
