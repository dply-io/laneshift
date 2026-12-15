<?php

use App\Http\Middleware\ServedBy;
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;
use Illuminate\Http\Request;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
        // docs-widget demo routes: one file per widget group in routes/widgets/*.php (kept out of web.php on purpose)
        then: function () {
            // routes/lanes/*.php: the php lane's side of the three-lane demos (/lane/php/...), one file per feature
            foreach (array_merge(glob(__DIR__.'/../routes/widgets/*.php') ?: [], glob(__DIR__.'/../routes/lanes/*.php') ?: []) as $f) {
                \Illuminate\Support\Facades\Route::middleware('web')->group($f);
            }
        },
    )
    ->withMiddleware(function (Middleware $middleware): void {
        $middleware->append(ServedBy::class);
        $middleware->trustProxies(at: '*');
        // `php artisan down` writes these into storage/framework/down; lanes honor them too, so the ops page stays usable.
        $middleware->preventRequestsDuringMaintenance(except: ['demo/ops*', 'demo/*.js', 'demo/*.css', 'shared/*', 'art/*', 'up', '__laneshift/*', 'lane/*/maintenance*', 'lane/*/features', 'lane/*/flags', 'lane/*/info']);
    })
    ->withExceptions(function (Exceptions $exceptions): void {
        $exceptions->shouldRenderJsonWhen(
            fn (Request $request) => $request->is('api/*') || $request->is('lane/*') || $request->expectsJson(),
        );
    })->create();
