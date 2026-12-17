<?php

use Illuminate\Session\Middleware\AuthenticateSession;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Route;
use Laneshift\ExportExtras;

beforeEach(function () {
    config([
        'database.redis.default' => ['host' => '127.0.0.1', 'port' => 6379, 'database' => '0'],
        'database.redis.options.prefix' => 'shop-database-', 'cache.prefix' => 'shop-cache-',
        'cache.default' => 'redis', 'cache.stores.redis' => ['driver' => 'redis', 'connection' => 'default'],
        'laneshift.flags.store' => null, 'session.driver' => 'redis', 'session.store' => null,
        'auth.defaults.guard' => 'web', 'auth.guards.web' => ['driver' => 'session', 'provider' => 'users'],
        'auth.providers.users' => ['driver' => 'eloquent', 'model' => Illuminate\Foundation\Auth\User::class],
    ]);
});

it('exports both prefixes, so a lane can name keys as Laravel does', function () {
    expect(ExportExtras::all()['redis']['prefix'])->toBe('shop-database-')
        ->and(ExportExtras::all()['cache'])->toBe(['prefix' => 'shop-cache-']);
});

it('exports an empty prefix as empty, not as absent', function () {
    config(['database.redis.options.prefix' => '', 'cache.prefix' => '']);
    expect(ExportExtras::all()['redis']['prefix'])->toBe('')->and(ExportExtras::all()['cache'])->toBe(['prefix' => '']);
});

it("prefers a store's own cache prefix, as CacheManager does", function () {
    config(['cache.stores.redis.prefix' => 'own-']);
    expect(ExportExtras::all()['cache'])->toBe(['prefix' => 'own-']);
});

it("takes the session store's prefix when the cache is not on Redis", function () {
    config(['cache.default' => 'file', 'cache.stores.file' => ['driver' => 'file']]);
    expect(ExportExtras::all()['cache'])->toBe(['prefix' => 'shop-cache-']);
});

it('says no password check is needed when no route authenticates the session', function () {
    Route::get('/plain', fn () => 1)->middleware('web');
    expect(ExportExtras::all()['session'])->toHaveKey('authenticate_session', false)->toHaveKey('users'); // lanes look the user up either way
});

it('asks lanes to check the password hash where a route uses AuthenticateSession', function () {
    Route::get('/account', fn () => 1)->middleware(['web', AuthenticateSession::class]);
    expect(ExportExtras::all()['session'])->toHaveKey('authenticate_session', true)
        ->toHaveKey('users', ['table' => 'users', 'id' => 'id', 'password' => 'password', 'remember_token' => 'remember_token']);
});

// artisan alone never builds the HTTP kernel, which is what hands groups and aliases to the router
it('sees authenticateSessions() and the auth.session alias from a console boot', function (string $mode) {
    $out = shell_exec(PHP_BINARY.' '.escapeshellarg(__DIR__.'/Fixtures/console_export.php').' '.$mode.' '.escapeshellarg($this->tmp.'/console-app'));
    expect($out)->toBe($mode === 'none' ? 'false' : 'true');
})->with(['none', 'group', 'alias']);

it('sees AuthenticateSession added to the web group', function () {
    Route::pushMiddlewareToGroup('web', AuthenticateSession::class);
    expect(ExportExtras::all()['session']['authenticate_session'])->toBeTrue();
});

it('names no table it cannot be sure of: lanes then treat logged-in users as guests', function () {
    config(['auth.providers.users' => ['driver' => 'ldap']]);
    Route::get('/account', fn () => 1)->middleware(AuthenticateSession::class);
    expect(ExportExtras::all()['session'])->toHaveKey('authenticate_session', true)->not->toHaveKey('users');
});

// Sanctum starts a session, and runs its check, for stateful requests only: lanes get the list of frontends
it("exports Sanctum's stateful frontends, and its password check apart from AuthenticateSession", function () {
    $class = 'App\Fake\EnsureFrontendRequestsAreStateful';
    class_exists($class) || class_alias((new class {})::class, $class);
    config(['sanctum.middleware.authenticate_session' => 'x', 'sanctum.stateful' => ['app.test', '', 'localhost:3000'], 'sanctum.guard' => ['web']]);
    Route::get('/api/me', fn () => 1)->middleware($class);
    expect(ExportExtras::all()['session'])->toHaveKey('authenticate_session', false)
        ->toHaveKey('sanctum_stateful', ['app.test', 'localhost:3000'])
        ->toHaveKey('sanctum_authenticate_session', true)->toHaveKey('users');

    // no stateful domain: an empty list, so lanes take no cookie on API requests
    config(['sanctum.stateful' => []]);
    expect(ExportExtras::all()['session'])->toHaveKey('sanctum_stateful', []);

    // the list does not depend on the password check
    config(['sanctum.stateful' => ['app.test'], 'sanctum.middleware.authenticate_session' => null]);
    expect(ExportExtras::all()['session'])->toHaveKey('sanctum_stateful', ['app.test'])
        ->not->toHaveKey('sanctum_authenticate_session');
});

it('exports no stateful frontend without statefulApi(), and no list at all without Sanctum', function () {
    expect(ExportExtras::all()['session'])->not->toHaveKey('sanctum_stateful');

    // Sanctum's default config names its check even when nothing is stateful
    config(['sanctum.stateful' => ['app.test'], 'sanctum.guard' => ['web'], 'sanctum.middleware.authenticate_session' => 'x']);
    expect(ExportExtras::all()['session'])->toHaveKey('sanctum_stateful', [])->not->toHaveKey('sanctum_authenticate_session');
});

it('keeps the password_hash_web vector the lanes test against in step with real Laravel', function () {
    $v = json_decode(file_get_contents(__DIR__.'/Fixtures/password_hash.json'), true);
    config(['app.key' => $v['app_key'], 'session.driver' => 'array', 'auth.providers.users' => ['driver' => 'database', 'table' => 'users']]);
    app('auth')->forgetGuards();
    Auth::guard('web')->login(new Illuminate\Auth\GenericUser(['id' => $v['user_id'], 'password' => $v['password']]));

    // Laravel before the HMAC stored the raw hash, which the lanes also accept
    $hmac = method_exists(Auth::guard('web'), 'hashPasswordForCookie');
    expect(session('password_hash_web'))->toBe($hmac ? $v['password_hash_web'] : $v['password']);
});
