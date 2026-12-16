<?php
// The PHP lane's side of every /lane/<lane>/... endpoint the Rust and Go lanes serve (demo/lanes/PARITY.md). Where the two lanes name
// one thing differently, both names are served. POSTs need X-Laneshift-Demo: 1 or X-CSRF-TOKEN (checked in the controller).
use App\Http\Controllers\LaneParityController as P;
use App\Http\Middleware\LocalOrSignedIn;
use Illuminate\Support\Facades\Route;

$noCsrf = [\Illuminate\Foundation\Http\Middleware\ValidateCsrfToken::class, \Illuminate\Foundation\Http\Middleware\PreventRequestForgery::class];

Route::prefix('lane/php')->group(function () use ($noCsrf) {
    Route::get('/info', [P::class, 'info']);
    Route::get('/round3', [P::class, 'round3']);
    Route::get('/ws', [P::class, 'ws']);
    Route::get('/broadcast/ws', [P::class, 'ws']);
    Route::get('/trace', [P::class, 'traceInfo']);
    Route::get('/logs', [P::class, 'logs']);
    Route::get('/resources', [P::class, 'resources']);
    Route::get('/export/products.csv', [P::class, 'exportCsv']);
    Route::get('/export/products.json', [P::class, 'exportJson']);

    // sanctum
    Route::get('/whoami', [P::class, 'whoami']);
    Route::get('/protected', [P::class, 'protected']);
    Route::get('/me', [P::class, 'me']);
    Route::get('/me/export', [P::class, 'meExport']);
    Route::post('/tokens', [P::class, 'tokens'])->withoutMiddleware($noCsrf);

    // rate limit
    Route::get('/limited', [P::class, 'limited']);
    Route::get('/rate-limit', [P::class, 'limited']);
    Route::delete('/limited', [P::class, 'limitedReset'])->withoutMiddleware($noCsrf);
    Route::post('/rate-limit/reset', [P::class, 'limitedReset'])->withoutMiddleware($noCsrf);

    // flags + maintenance
    Route::get('/features', [P::class, 'features']);
    Route::get('/flags', [P::class, 'features']);
    Route::post('/features', [P::class, 'setFeature'])->withoutMiddleware($noCsrf);
    Route::get('/maintenance', [P::class, 'maintenance']);
    Route::post('/maintenance/down', [P::class, 'down'])->withoutMiddleware($noCsrf);
    Route::post('/maintenance/up', [P::class, 'up'])->withoutMiddleware($noCsrf);

    // canary + response cache
    Route::get('/canary/state', [P::class, 'canaryState']);
    Route::post('/canary/{action}', [P::class, 'canaryAct'])->whereIn('action', ['set', 'promote', 'rollback'])->withoutMiddleware($noCsrf);
    Route::get('/canary/failing', [P::class, 'failingGet']);
    Route::post('/canary/failing', [P::class, 'failingSet'])->withoutMiddleware($noCsrf);
    Route::get('/tagged', [P::class, 'tagged'])->withoutMiddleware([
        \Illuminate\Session\Middleware\StartSession::class, \Illuminate\Cookie\Middleware\EncryptCookies::class,
        \Illuminate\Cookie\Middleware\AddQueuedCookiesToResponse::class, \Illuminate\View\Middleware\ShareErrorsFromSession::class, ...$noCsrf,
    ]);
    Route::post('/tagged/forget', [P::class, 'taggedForget'])->withoutMiddleware($noCsrf);

    // storage
    Route::get('/uploads', [P::class, 'uploads']);
    Route::post('/upload', [P::class, 'upload'])->withoutMiddleware($noCsrf)->middleware(LocalOrSignedIn::class);
    Route::post('/storage/upload', [P::class, 'upload'])->withoutMiddleware($noCsrf)->middleware(LocalOrSignedIn::class);
    Route::post('/uploads/delete', [P::class, 'deleteUpload'])->withoutMiddleware($noCsrf);
    Route::post('/storage/delete', [P::class, 'deleteUpload'])->withoutMiddleware($noCsrf);
    Route::get('/files/{disk}/{path}', [P::class, 'file'])->where('path', 'uploads/[A-Za-z0-9._-]+')->middleware('signed')->name('lane.php.file');
    Route::get('/s3/presign', [P::class, 's3']);
    Route::get('/storage/s3', [P::class, 's3']);

    // broadcasting
    Route::post('/broadcast', [P::class, 'broadcast'])->withoutMiddleware($noCsrf)->middleware(LocalOrSignedIn::class);
    Route::post('/broadcast/event', [P::class, 'broadcast'])->withoutMiddleware($noCsrf)->middleware(LocalOrSignedIn::class);
    Route::post('/broadcast/auth', [P::class, 'broadcastAuth'])->withoutMiddleware($noCsrf);
    Route::get('/broadcast/log', [P::class, 'broadcastLog']);
    Route::get('/broadcast/received', [P::class, 'broadcastLog']);
});

// inertia: the same page as /demo/inertia, lane-prefixed
Route::middleware(\App\Http\Middleware\HandleInertiaDemo::class)->prefix('lane/php/inertia')->group(function () {
    Route::get('/', [\App\Http\Controllers\InertiaDemoController::class, 'index']);
    Route::post('/items', [\App\Http\Controllers\InertiaDemoController::class, 'store']);
});
