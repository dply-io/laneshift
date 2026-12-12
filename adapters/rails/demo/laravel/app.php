<?php
// The demo's Laravel lane, a whole app in one file: whoami and visit, under /laravel and the movable /api.
// Run with `php -S 127.0.0.1:3921 app.php`.
require __DIR__.'/vendor/autoload.php';

use Illuminate\Foundation\Application;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Route;
use Laneshift\Rails\Rails;

$env = fn (string $key, string $fallback) => getenv($key) ?: $fallback;
foreach (['bootstrap/cache', 'storage/framework/views', 'storage/logs'] as $d) {
    is_dir(__DIR__."/$d") || mkdir(__DIR__."/$d", 0700, true);
}
$rails = Rails::open($env('LANESHIFT_CONFIG', __DIR__.'/../storage/laneshift/config.json'));

// Rails 8 authentication: signed cookie, then the `sessions` row. The raw Cookie header goes to the helper:
// these routes are in no middleware group, so no EncryptCookies, session or CSRF of Laravel's touches them.
$user = function (Request $request) use ($rails): object {
    $id = $rails->railsUserId((string) $request->headers->get('cookie'),
        fn (int $sid) => DB::table('sessions')->where('id', $sid)->value('user_id'));
    abort_if($id === null, 401, 'Unauthenticated.');

    return DB::table('users')->where('id', $id)->first(['id', 'email_address']);
};

$whoami = function (Request $request) use ($rails, $user) {
    $u = $user($request);
    $out = ['lane' => 'laravel', 'runtime' => 'Laravel '.app()->version().' on PHP '.PHP_VERSION,
        'user' => ['id' => $u->id, 'email' => $u->email_address], 'visits' => 0];
    foreach (['greeting', 'visits', 'last_write'] as $key) {
        if (($v = $rails->cacheRead($key)) !== null) {
            $out[$key] = $v;
        }
    }

    return response()->json($out);
};

$visit = function (Request $request) use ($rails, $user) {
    $session = $rails->session((string) $request->headers->get('cookie'));
    $token = $request->input('authenticity_token');
    abort_unless($rails->verifyCsrf($request->method(), $request->getPathInfo(), $request->headers->all(),
        is_string($token) ? $token : null, $session), 422, 'Invalid authenticity token.');
    $u = $user($request);
    $rails->cacheIncrement('visits', 1, 3600);
    $rails->cacheWrite('last_write', ['lane' => 'laravel', 'by' => $u->email_address], 3600);

    return response('', 303, ['Location' => '/?lane=laravel&wrote=1']);
};

$app = Application::configure(basePath: __DIR__)
    ->withRouting(using: function () use ($whoami, $visit) {
        Route::get('/__laneshift/health', fn () => ['ok' => true, 'lane' => 'laravel']);
        foreach (['/laravel', '/api'] as $prefix) { // /api/* is the route the proxy can move between runtimes
            Route::get("$prefix/whoami", $whoami);
            Route::post("$prefix/visit", $visit);
        }
    })
    ->withExceptions(fn () => null)
    ->booting(fn () => config([
        'logging.default' => 'stderr',
        'database.default' => 'sqlite',
        'database.connections.sqlite.database' => $env('DEMO_DB', __DIR__.'/../storage/development.sqlite3'),
        'database.connections.sqlite.busy_timeout' => 5000,
    ]))
    ->create();
$app->handleRequest(Request::capture());
