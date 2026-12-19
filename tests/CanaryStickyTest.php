<?php

use Laneshift\RouteMap;

$lanes = ['lanes' => ['rust' => ['url' => 'http://127.0.0.1:7001']]];
$route = fn (string $sticky) => $lanes + ['routes' => [['path' => '/x', 'lane' => 'php', 'canary' => ['percent' => 30, 'lane' => 'rust', 'sticky' => $sticky]]]];

it('accepts and exports header:<Name> and cookie:<name> stickiness', function () use ($route) {
    foreach (['header:X-Tenant-Id', 'cookie:tenant', 'session', 'ip', 'none'] as $s) {
        $map = new RouteMap($route($s));
        expect($map->validate())->toBe([])
            ->and($map->export()['routes'][0]['canary']['sticky'])->toBe($s);
    }
});

it('rejects a malformed sticky value with a message naming the choices', function () use ($route) {
    foreach (['cookie', 'user', 'header:', 'cookie:', 'header:X Tenant', 'cookie:a;b', 'query:id', 'Header:X-A'] as $s) {
        $e = (new RouteMap($route($s)))->validate();
        expect($e)->toHaveCount(1)->and($e[0])->toContain('sticky: session|ip|none|header:<Name>|cookie:<name>');
    }
});
