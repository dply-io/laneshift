<?php

use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Route;
use Laneshift\Commands\MiddlewareCommand;

function middlewareStatuses(): array
{
    $out = [];
    foreach (MiddlewareCommand::report(app(Laneshift\RouteMap::class))['rules'] as $rule) {
        foreach ($rule['routes'] as $r) {
            $out[$r['route']] = array_column($r['middleware'], 'status', 'name');
        }
    }

    return $out;
}

it('marks what helpers and the proxy cover, and skips PHP and pinned routes', function () {
    config(['laneshift.routes' => [
        ['path' => '/search*', 'lane' => 'rust', 'rate_limit' => ['max' => 60, 'window' => 60]],
        ['path' => '/export/*', 'lane' => 'go'],
        ['path' => '/login', 'lane' => 'go'],
    ]]);
    Route::middleware(['web', 'auth', 'throttle:60,1'])->get('/search', fn () => 1);
    Route::middleware(['auth:sanctum', 'throttle:api', 'signed'])->get('/export/{id}', fn () => 1);
    Route::middleware('auth')->get('/login', fn () => 1)->name('login');
    Route::middleware('auth')->get('/home', fn () => 1);

    $s = middlewareStatuses();
    expect($s)->toHaveKeys(['GET /search', 'GET /export/{id}'])->not->toHaveKeys(['GET /login', 'GET /home'])
        ->and($s['GET /search']['Illuminate\Routing\Middleware\ThrottleRequests:60,1'])->toBe('proxy')
        ->and($s['GET /search']['Illuminate\Auth\Middleware\Authenticate'])->toBe('helper')
        ->and($s['GET /export/{id}']['Illuminate\Routing\Middleware\ThrottleRequests:api'])->toBe('helper')
        ->and(array_unique(array_values($s['GET /search'] + $s['GET /export/{id}'])))->not->toContain('NOT COVERED');

    $this->artisan('laneshift:middleware --fail-on-uncovered')->assertSuccessful();
});

it('sees explicit route bindings', function () {
    Route::bind('thing', fn ($v) => $v);
    Route::middleware(Illuminate\Routing\Middleware\SubstituteBindings::class)->get('/export/{thing}', fn () => 1);

    expect(middlewareStatuses()['GET /export/{thing}'][Illuminate\Routing\Middleware\SubstituteBindings::class])->toBe('NOT COVERED');
});

it('warns about uncovered middleware, fails CI, and lets the app list what its lane handles', function () {
    Illuminate\Support\Facades\Http::fake(); // doctor must not call a running lane
    Route::middleware(['can:see-reports', 'verified'])->get('/search', fn () => 1);

    expect(MiddlewareCommand::uncovered(app(Laneshift\RouteMap::class)))->toBe(2);
    $this->artisan('laneshift:middleware')->assertSuccessful();
    expect(Artisan::call('laneshift:middleware', ['--fail-on-uncovered' => true]))->toBe(1)
        ->and(Artisan::output())->toContain('NOT COVERED')->toContain('2 route middleware not covered');
    $this->artisan('laneshift:doctor')->expectsOutputToContain('2 route middleware not covered');

    config(['laneshift.middleware_handled' => ['Illuminate\Auth\Middleware\Authorize', 'Illuminate\Auth\Middleware\EnsureEmailIsVerified']]);
    $this->artisan('laneshift:middleware --fail-on-uncovered')->assertSuccessful();
});
