<?php

use App\Http\Controllers\AuthController;
use App\Http\Controllers\ContractsDemoController;
use App\Http\Controllers\DemoController;
use App\Http\Controllers\InertiaDemoController;
use App\Http\Middleware\HandleInertiaDemo;
use App\Http\Middleware\LocalOrSignedIn;
use App\Http\Controllers\LaneController;
use App\Http\Controllers\Round3Controller;
use App\Http\Controllers\MediaController;
use App\Http\Controllers\ShopController;
use Illuminate\Support\Facades\Route;

// Shop (PHP lane)
// / is the marketing site (site/dist); the demo's own home lives at /demo/home.
Route::get('/', [DemoController::class, 'site']);
Route::get('/assets/{path}', fn (string $path) => app(DemoController::class)->site('assets/'.$path))->where('path', '[A-Za-z0-9._\-/]+');
// Shared header assets (site/public/shared), reachable from every app on this origin.
// The demo menu data, live (guards evaluated now); static hosts use the exported site/public/shared/demo-pages.json.
Route::get('/shared/demo-pages.json', fn () => response()->json(\App\Support\DemoMenu::data()));
Route::get('/shared/account', fn () => view('account')); // the header's account links, for the static docs and site
Route::get('/shared/{path}', fn (string $path) => app(DemoController::class)->site('shared/'.$path))->where('path', '[A-Za-z0-9._\-]+');
// Art (site/public/art): icon sprite, logos, emblems, social images.
Route::get('/art/{path}', fn (string $path) => app(DemoController::class)->site('art/'.$path))->where('path', '[A-Za-z0-9._\-/]+');
Route::get('/favicon.svg', fn () => app(DemoController::class)->site('favicon.svg'));
// /demo itself is public/demo/ (static assets): php -S answers 404 for a bare directory, so home is /demo/home.
// /demo and /demo/ land here. /demo/ is also the static folder public/demo/, which php -S would answer 404: demo/server.php (the artisan serve
// router) lets a folder through to Laravel; php-fpm and Octane reach Laravel anyway.
Route::redirect('/demo', '/demo/home');
Route::get('/demo/home', [DemoController::class, 'home'])->name('home');
Route::get('/shop', [ShopController::class, 'index'])->name('shop');
Route::get('/shop/routes', [ShopController::class, 'routes'])->name('shop.routes');
Route::get('/shop/{slug}', [ShopController::class, 'show'])->name('product');
Route::get('/cart', [ShopController::class, 'cart'])->name('cart');
Route::get('/checkout', [ShopController::class, 'review']);
Route::get('/order/{id}', [ShopController::class, 'order'])->whereNumber('id');
Route::post('/cart/add', [ShopController::class, 'add'])->name('cart.add');
Route::post('/cart/clear', [ShopController::class, 'clear'])->name('cart.clear');
Route::post('/checkout', [ShopController::class, 'checkout'])->name('checkout');
Route::get('/login', [AuthController::class, 'form'])->name('login');
Route::post('/login', [AuthController::class, 'login']);
Route::post('/logout', [AuthController::class, 'logout'])->name('logout');

// One demo page per feature
Route::prefix('demo')->group(function () {
    Route::get('/routes', [DemoController::class, 'routes'])->name('demo.routes');
    Route::get('/search', [DemoController::class, 'search'])->name('demo.search');
    Route::get('/export', [DemoController::class, 'export'])->name('demo.export');
    Route::get('/session', [DemoController::class, 'session'])->name('demo.session');
    Route::get('/cache', [DemoController::class, 'cache'])->name('demo.cache');
    Route::get('/queue', [DemoController::class, 'queue'])->name('demo.queue');
    Route::get('/models', [DemoController::class, 'models'])->name('demo.models');
    Route::get('/shadow', [DemoController::class, 'shadow'])->name('demo.shadow');
    Route::get('/doctor', [DemoController::class, 'doctor'])->name('demo.doctor');
    Route::get('/ops', [DemoController::class, 'ops'])->name('demo.ops');
    Route::post('/ops/maintenance', [DemoController::class, 'maintenance']);
    Route::post('/ops/flags', [DemoController::class, 'flags']);
    Route::get('/events', [DemoController::class, 'events'])->name('demo.events');
    Route::get('/edge', [DemoController::class, 'edge'])->name('demo.edge');
    Route::get('/edge/log', [DemoController::class, 'edgeLog']);
    Route::get('/edge/limiter', [DemoController::class, 'edgeLimiter']);
    Route::post('/edge/limiter/hit', [DemoController::class, 'edgeLimiterHit']);
    Route::post('/edge/limiter/clear', [DemoController::class, 'edgeLimiterClear']);
    Route::get('/bench', [DemoController::class, 'bench'])->name('demo.bench');
    // feature 31: typed contracts
    Route::get('/contracts', [ContractsDemoController::class, 'index'])->name('demo.contracts');
    Route::get('/contracts/data', [ContractsDemoController::class, 'data']);
    Route::post('/contracts/matrix', [ContractsDemoController::class, 'matrix']);
    Route::post('/contracts/break', [ContractsDemoController::class, 'breakIt']);
    // round 3A: signed URLs, Crypt + Hash, validation, resources + pagination
    // one page per feature, served by php, rust and go
    foreach (['signed', 'crypt', 'validation', 'resources', 'storage', 'broadcast'] as $page) {
        Route::view('/'.$page, 'demo.'.$page)->name('demo.'.$page);
    }
    Route::get('/rust-storage/file/{path}', [MediaController::class, 'file'])->where('path', 'uploads/[A-Za-z0-9._-]+');
    foreach (['signed', 'crypt', 'validation', 'resources'] as $page) {
        Route::redirect('/'.$page.'-rust', '/demo/'.$page);
    }
    Route::redirect('/rust-storage', '/demo/storage');
    Route::redirect('/rust-broadcast', '/demo/broadcast');

});

// Round 3 (PHP side): canary, response cache with tag invalidation, live console
Route::prefix('demo')->group(function () {
    Route::get('/canary', [Round3Controller::class, 'canary'])->name('demo.canary');
    Route::post('/canary/{action}', [Round3Controller::class, 'canaryAct']);
    Route::get('/rcache', [Round3Controller::class, 'rcache'])->name('demo.rcache');
    // Cacheable: no session, no cookies (the proxy never caches a response with Set-Cookie).
    Route::get('/rcache/catalog', [Round3Controller::class, 'catalog'])->withoutMiddleware([
        \Illuminate\Session\Middleware\StartSession::class, \Illuminate\Cookie\Middleware\EncryptCookies::class,
        \Illuminate\Cookie\Middleware\AddQueuedCookiesToResponse::class, \Illuminate\View\Middleware\ShareErrorsFromSession::class,
        \Illuminate\Foundation\Http\Middleware\ValidateCsrfToken::class, \Illuminate\Foundation\Http\Middleware\PreventRequestForgery::class,
    ]);
    Route::post('/rcache/product', [Round3Controller::class, 'updateProduct']);
    Route::get('/console', [Round3Controller::class, 'console'])->name('demo.console');
    Route::get('/console/top', [Round3Controller::class, 'top']);
});
// The canary's PHP side: the same answer a lane gives, so the page can count who answered.
Route::get('/lane/go/ping', [LaneController::class, 'ping']);

// The PHP lane's side of the shared lane API (the Rust and Go lanes serve the same shapes)
Route::prefix('lane/php')->group(function () {
    Route::get('/session', [LaneController::class, 'session']);
    Route::post('/csrf', [LaneController::class, 'csrf']);
    Route::get('/cache', [LaneController::class, 'cacheGet'])->middleware(LocalOrSignedIn::class);
    Route::post('/cache', [LaneController::class, 'cachePut'])->middleware(LocalOrSignedIn::class);
    Route::post('/cache/forget', [LaneController::class, 'cacheForget'])->middleware(LocalOrSignedIn::class);
    Route::get('/cache/remember', [LaneController::class, 'cacheRemember']);
    Route::post('/lock', [LaneController::class, 'lock']);
    Route::post('/queue', [LaneController::class, 'queue']);
    Route::get('/products', [LaneController::class, 'products']);
    Route::get('/search', [LaneController::class, 'search']);
    Route::get('/ping', [LaneController::class, 'ping']);
    Route::get('/orders/{id}/timeline', [ShopController::class, 'timeline'])->whereNumber('id');
    Route::get('/sse', [LaneController::class, 'sse'])->middleware('throttle:20,1,sse');
    Route::get('/storage/list', [MediaController::class, 'list']);
    Route::post('/storage/put', [MediaController::class, 'put'])->middleware(LocalOrSignedIn::class);
});

// Round 3A: the PHP side of the signed / crypt / hash / validation / resource lane API
Route::prefix('lane/php')->controller(\App\Http\Controllers\Round3aController::class)->group(function () {
    Route::get('/signed/link', 'signedLink')->middleware(LocalOrSignedIn::class);
    Route::get('/signed/download/{id}', 'signedDownload')->name('r3a.download')->middleware('signed');
    Route::post('/signed/verify', 'signedVerify');
    Route::post('/crypt/encrypt', 'cryptEncrypt')->middleware(LocalOrSignedIn::class);
    Route::post('/crypt/decrypt', 'cryptDecrypt')->middleware(LocalOrSignedIn::class);
    Route::post('/crypt/cookie', 'cookieSet')->middleware(LocalOrSignedIn::class);
    Route::get('/crypt/cookie', 'cookieGet');
    Route::post('/hash/make', 'hashMake');
    Route::post('/hash/check', 'hashCheck');
    Route::post('/validate', 'validateForm');
    Route::get('/products/page', 'productsPage');
});

require __DIR__.'/livewire.php'; // feature 30: Livewire coexistence

// Shadow-diffed endpoint: the proxy sends it to Rust and replays it to this action.
Route::get('/api/v2/products', [LaneController::class, 'apiProducts']);

// The redesigned marketing site (site/dist), same origin.
Route::get('/site/{path?}', [DemoController::class, 'site'])->where('path', '.*');

// The built documentation site (docs/.vitepress/dist), served from the same origin.
Route::get('/docs/{path?}', [DemoController::class, 'docs'])->where('path', '.*');
// The AI-readable index and the whole docs in one file, also at the root where tools look for them (llms.txt convention).
Route::get('/llms.txt', fn () => app(DemoController::class)->docs('llms.txt'));
Route::get('/llms-full.txt', fn () => app(DemoController::class)->docs('llms-full.txt'));

// Fragments the demo pages fetch: shadow report, artisan output, the bench file.
Route::get('/demo/shadow/data', [DemoController::class, 'shadowData'])->middleware('throttle:30,1,widgets-artisan');
Route::get('/demo/doctor/data', [DemoController::class, 'doctorData'])->middleware('throttle:30,1,widgets-artisan');
Route::get('/demo/ops/data', [DemoController::class, 'opsData'])->middleware('throttle:30,1,widgets-artisan');
Route::get('/demo/routes/data', [DemoController::class, 'routesData'])->middleware('throttle:30,1,widgets-artisan');
Route::get('/demo/bench/results.json', [DemoController::class, 'benchResults']);

// Every lane answers the health contract; the proxy aggregates it.
Route::get('/__laneshift/health', fn () => response()->json(['ok' => true, 'lane' => 'php']));

// Proxy features (round 3): canary rollback demo with the proxy console embedded.
Route::prefix('demo/canary-live')->group(function () {
    Route::get('/', [\App\Http\Controllers\ProxyDemoController::class, 'canary'])->name('demo.canary-live');
    Route::get('/hit', fn () => \App\Http\Controllers\LaneParityController::canaryFailing()
        ? response()->json(['lane' => 'php', 'ok' => false, 'error' => 'induced failure'], 500)
        : response()->json(['lane' => 'php', 'ok' => true]));
    Route::get('/state', [\App\Http\Controllers\ProxyDemoController::class, 'canaryState']);
    Route::post('/percent', [\App\Http\Controllers\ProxyDemoController::class, 'canarySet']);
});

// Inertia (feature 32): the same page served by PHP here, and by the Rust and Go lanes at /lane/{rust,go}/inertia.
Route::middleware(HandleInertiaDemo::class)->prefix('demo/inertia')->group(function () {
    Route::get('/', [InertiaDemoController::class, 'index'])->name('demo.inertia');
    Route::post('/items', [InertiaDemoController::class, 'store']);
    Route::get('/start', [InertiaDemoController::class, 'start']);
});
