<?php

use Illuminate\Support\Facades\Route;
use Laneshift\AuthPins;
use Laneshift\ExportExtras;
use Laneshift\Proxy\Generator;
use Laneshift\RouteMap;

/** Login, logout, registration and password routes stay on PHP (docs/plans/login-writes.md). */
function authFixture(): array
{
    return json_decode(file_get_contents(__DIR__.'/../proxy/testdata/auth_paths.json'), true);
}

class AuthPinsDoorController
{
    public function login() {}

    public function loginStats() {}
}

beforeEach(function () {
    // an app with its own URIs: found by route name or by controller action
    Route::get('/konto/anmelden', fn () => '')->name('login');
    Route::post('/konto/neu/{token}', fn () => '')->name('password.store');
    Route::post('/enter', [AuthPinsDoorController::class, 'login']);
    Route::get('/blog/login-stats', [AuthPinsDoorController::class, 'loginStats'])->name('blog.login-stats');
});

it('pins the app\'s own auth routes from the router, for any method', function () {
    $pins = array_column(AuthPins::pins(), null, 'path');

    expect(array_keys($pins))->toContain('/konto/anmelden', '/konto/neu/*', '/enter')->not->toContain('/blog/login-stats')
        ->and($pins['/konto/anmelden'])->toBe(['path' => '/konto/anmelden', 'reason' => 'auth']);
});

it('exports them with the config', function () {
    $cfg = json_decode(ExportExtras::json(app(RouteMap::class)), true);

    expect($cfg['pins'])->toContain(['path' => '/enter', 'reason' => 'auth']);
});

it('matches the same paths as the proxy', function () {
    $re = '#(?i)^(?:'.AuthPins::PATTERN.')$#';
    foreach (authFixture()['auth'] as $path) {
        expect(preg_match($re, $path))->toBe(1, $path);
    }
    foreach (authFixture()['other'] as $path) {
        expect(preg_match($re, $path))->toBe(0, $path);
    }
});

it('rejects a config pin the proxy would refuse to start with', function () {
    foreach (['dashboard', ['path' => 'dashboard'], ['reason' => 'auth']] as $bad) {
        expect((new RouteMap(['pins' => [$bad]]))->validate())->not->toBeEmpty();
    }
    expect((new RouteMap(['pins' => ['/dashboard', ['path' => '/x', 'methods' => ['GET']]]]))->validate())->toBe([]);
});

it('keeps auth paths on PHP in the static proxy snippets too', function () {
    config(['laneshift.routes' => [['path' => '/*', 'lane' => 'rust']]]);
    $map = RouteMap::fromConfig(config('laneshift'));
    $auth = [...authFixture()['auth'], '/konto/anmelden', '/konto/neu/abc', '/enter'];

    // nginx: the first matching map entry wins
    preg_match_all('#^\t"~(\*?)(.+)" (\S+);$#m', Generator::nginx($map, ':8080'), $entries, PREG_SET_ORDER);
    $lane = function (string $key) use ($entries) {
        foreach ($entries as [, $i, $re, $lane]) {
            if (preg_match('#'.$re.'#'.($i ? 'i' : ''), $key)) {
                return $lane;
            }
        }

        return 'php';
    };
    // Caddy and Traefik: every lane rule excludes them
    preg_match('#RewriteRule "(.+?)" "[^"]+" \[P,L,NE,NC,E=proxy-nocanon:1,E=LANESHIFT_LANE:php\]#', Generator::apache($map, ':8080'), $apache);
    preg_match('#not path_regexp `(.+)`#', Generator::caddy($map, ':8080'), $caddy);
    preg_match('#&& !PathRegexp\(`(.+)`\)\'#', Generator::traefik($map), $traefik);

    foreach ($auth as $path) {
        expect($lane("POST:$path"))->toBe('php', "nginx $path")
            ->and(preg_match('#'.$caddy[1].'#', $path))->toBe(1, "caddy $path")
            ->and(preg_match('#'.$traefik[1].'#', $path))->toBe(1, "traefik $path")
            ->and(preg_match('#'.$apache[1].'#i', $path))->toBe(1, "apache $path");
    }
    expect($lane('GET:/search'))->toBe('rust')->and(preg_match('#'.$caddy[1].'#', '/search'))->toBe(0);
});
