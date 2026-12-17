<?php

// The PHP app of the end-to-end test (e2e_test.go): a real Laravel kernel with the web middleware, AuthenticateSession
// included. STATE is a writable directory; everything else is Laravel's own environment.
//   php app.php setup            create the users and sessions tables
//   php -S host:port app.php     serve

use Illuminate\Database\Schema\Blueprint;
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\Schema;

require __DIR__.'/../../testdata/vendor/autoload.php';

class TestUser extends Illuminate\Foundation\Auth\User
{
    use Illuminate\Database\Eloquent\SoftDeletes;

    protected $table = 'users';

    protected $guarded = [];
}

$state = getenv('STATE');
foreach (['bootstrap/cache', 'storage/framework/views', 'storage/logs'] as $d) {
    @mkdir("$state/$d", 0700, true);
}

$app = Application::configure(basePath: $state)
    ->withMiddleware(function (Middleware $middleware) {
        $middleware->web(append: [Illuminate\Session\Middleware\AuthenticateSession::class]);
    })
    ->withExceptions(function (Exceptions $exceptions) {})
    ->booting(function () {
        config([
            'session.serialization' => getenv('SERIALIZATION'),
            'auth.providers.users.model' => TestUser::class,
        ]);
    })
    ->booted(function () {
        Route::middleware('web')->group(function () {
            Route::get('/whoami', fn (Request $r) => [
                'id' => session()->getId(),
                'user' => Auth::id(),
                'token' => csrf_token(),
                'session' => collect(session()->all())->except('errors', 'object', 'when')->all(),
                'errors' => session('errors')?->getBag('default')->toArray(),
                'object' => is_object(session('object')) ? get_class(session('object')) : session('object'),
                'when' => is_object(session('when')) ? get_class(session('when')) : null,
                'number' => gettype(session('number')),
            ]);
            // where AuthenticateSession sends a session it ends
            Route::get('/login', fn () => ['login' => true])->name('login');
            Route::post('/login', function (Request $r) {
                abort_unless(Auth::attempt($r->only('email', 'password'), $r->boolean('remember')), 401);
                session()->regenerate();

                return ['ok' => true];
            });
            // a login without a password, as a magic link or social login does
            Route::post('/login-as', function (Request $r) {
                abort_unless(Auth::loginUsingId((int) $r->input('id'), $r->boolean('remember')), 401);
                session()->regenerate();

                return ['ok' => true];
            });
            Route::post('/logout', function (Request $r) {
                Auth::logout();
                session()->invalidate();
                session()->regenerateToken();

                return ['ok' => true];
            });
            Route::post('/logout-current', function () {
                Auth::logoutCurrentDevice();
                session()->invalidate();

                return ['ok' => true];
            });
            Route::post('/logout-others', function (Request $r) {
                Auth::logoutOtherDevices($r->input('password'));

                return ['ok' => true];
            });
            Route::post('/put', function (Request $r) {
                session([$r->input('key') => $r->input('value')]);

                return ['ok' => true];
            });
            Route::post('/objects', function () {
                session(['object' => (object) ['a' => 1], 'when' => now(), 'number' => 5]);

                return ['ok' => true];
            });
            Route::post('/flash', function () {
                session()->flash('status', 'from php');

                return redirect('/whoami')->withErrors(['name' => 'php says no']);
            });
        });
        Route::getRoutes()->refreshNameLookups();
    })
    ->create();

if (PHP_SAPI === 'cli') {
    $app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
    Schema::dropIfExists('users');
    Schema::dropIfExists('sessions');
    Schema::create('users', function (Blueprint $t) {
        $t->id();
        $t->string('name');
        $t->string('email')->unique();
        $t->timestamp('email_verified_at')->nullable();
        $t->string('password')->nullable();
        $t->rememberToken();
        $t->timestamps();
        $t->softDeletes();
    });
    Schema::create('sessions', function (Blueprint $t) {
        $t->string('id')->primary();
        $t->foreignId('user_id')->nullable()->index();
        $t->string('ip_address', 45)->nullable();
        $t->text('user_agent')->nullable();
        $t->longText('payload');
        $t->integer('last_activity')->index();
    });
    TestUser::create(['name' => 'Ann', 'email' => 'ann@example.com', 'password' => Hash::make('secret')]);
    TestUser::create(['name' => 'Bob', 'email' => 'bob@example.com', 'password' => Hash::make('hunter22')]);
    TestUser::create(['name' => 'Carol', 'email' => 'carol@example.com', 'password' => null]);
    TestUser::create(['name' => 'Dan', 'email' => 'dan@example.com', 'password' => null]);

    return;
}

$app->handleRequest(Request::capture());
