<?php

use Laneshift\RouteMap;

it('matches first rule, honours methods, falls back to php', function () {
    $m = app(RouteMap::class);
    expect($m->laneFor('/search'))->toBe('rust')
        ->and($m->laneFor('/search/a/b'))->toBe('rust')
        ->and($m->laneFor('/export/x', 'GET'))->toBe('go')
        ->and($m->laneFor('/export/x', 'delete'))->toBe('php')
        ->and($m->laneFor('/api/v2/users'))->toBe('rust')
        ->and($m->match('/api/v2/u')['shadow'])->toBeTrue()
        ->and($m->laneFor('/about'))->toBe('php')
        ->and($m->laneFor('/a.b/search'))->toBe('php');
});

it('treats regex chars in paths literally', function () {
    $m = new RouteMap(['lanes' => ['go' => ['url' => 'http://x:1']], 'routes' => [['path' => '/a.b+c', 'lane' => 'go']]]);
    expect($m->laneFor('/a.b+c'))->toBe('go')->and($m->laneFor('/aXb+c'))->toBe('php');
});

it('validates config', function () {
    $bad = new RouteMap(['lanes' => ['Not A Lane' => ['url' => 'nope']], 'routes' => [['path' => 'x', 'lane' => 'go']], 'shadow' => ['sample' => 2]]);
    expect($bad->validate())->toHaveCount(5);
    expect(fn () => $bad->assertValid())->toThrow(InvalidArgumentException::class);
    expect(app(RouteMap::class)->validate())->toBe([]);
});

it('exports contract-shaped json', function () {
    $this->artisan('laneshift:export-config')->assertSuccessful();
    $j = json_decode(file_get_contents(storage_path('laneshift/config.json')), true);
    expect($j['lanes']['rust']['url'])->toBe('http://127.0.0.1:7001')
        ->and($j['routes'][1])->toBe(['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']])
        ->and($j['routes'][2]['shadow'])->toBeTrue()
        ->and($j['shadow']['sample'])->toBe(0.1);
});

it('exports read_only_session only for the lanes that set it', function () {
    $map = new \Laneshift\RouteMap(['lanes' => ['go' => ['url' => 'http://127.0.0.1:7002', 'read_only_session' => true], 'rust' => ['url' => 'http://127.0.0.1:7001']]]);
    expect((array) $map->export()['lanes'])->toBe(['go' => ['url' => 'http://127.0.0.1:7002', 'read_only_session' => true], 'rust' => ['url' => 'http://127.0.0.1:7001']]);
});

it('refuses to export invalid config', function () {
    config(['laneshift.routes' => [['path' => '/x', 'lane' => 'cobol']]]);
    app()->forgetInstance(RouteMap::class);
    $this->artisan('laneshift:export-config')->assertFailed();
});

it('exports route-level and top-level rate_limit', function () {
    $map = new Laneshift\RouteMap([
        'lanes' => ['rust' => ['url' => 'http://127.0.0.1:7001']],
        'routes' => [['path' => '/a*', 'lane' => 'rust', 'rate_limit' => ['max' => 5, 'window' => 20]], ['path' => '/b*', 'lane' => 'rust']],
        'rate_limit' => ['redis' => 'redis://x', 'prefix' => 'p-', 'default' => ['max' => 60, 'window' => 60]],
    ]);
    expect($map->validate())->toBe([]);
    $e = $map->export();
    expect($e['routes'][0]['rate_limit'])->toBe(['max' => 5, 'window' => 20])->and($e['routes'][1])->not->toHaveKey('rate_limit')
        ->and($e['rate_limit']['default'])->toBe(['max' => 60, 'window' => 60]);
    $bad = new Laneshift\RouteMap(['lanes' => ['rust' => ['url' => 'http://x']], 'routes' => [['path' => '/a', 'lane' => 'rust', 'rate_limit' => ['max' => 'x']]]]);
    expect($bad->validate())->not->toBeEmpty();
});

it('usedLanes lists route, canary and fallback lanes once', function () {
    $m = new Laneshift\RouteMap(['lanes' => ['rust' => ['url' => 'http://x:1'], 'go' => ['url' => 'http://x:2']], 'fallback_lane' => 'rust',
        'routes' => [['path' => '/a', 'lane' => 'php', 'canary' => ['percent' => 5, 'lane' => 'go']], ['path' => '/b', 'lane' => 'rust']]]);
    expect($m->usedLanes())->toBe(['rust', 'php', 'go']);
    expect((new Laneshift\RouteMap([]))->usedLanes())->toBe(['php']);
});
