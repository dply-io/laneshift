<?php

// Laravel's real "remember me" over a sqlite users table, for the Go and Rust tests (their fixtures require this).

use Illuminate\Auth\EloquentUserProvider;
use Illuminate\Auth\SessionGuard;
use Illuminate\Cookie\CookieJar;
use Illuminate\Database\Capsule\Manager as Capsule;
use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Hashing\BcryptHasher;
use Illuminate\Http\Request;
use Illuminate\Session\ArraySessionHandler;
use Illuminate\Session\Store;

class RememberedUser extends \Illuminate\Foundation\Auth\User
{
    use SoftDeletes;

    protected $table = 'users';
}

/**
 * ['sqlite' => file, 'app_key' => as written] and either 'value' (a decrypted remember cookie: who does it log
 * in?) or 'login' (a user id: what cookie does login($user, true) queue?).
 */
function remember_guard(array $cmd): array
{
    $capsule = new Capsule;
    $capsule->addConnection(['driver' => 'sqlite', 'database' => $cmd['sqlite']]);
    $capsule->setAsGlobal();
    $capsule->bootEloquent();

    $guard = new SessionGuard('web', new EloquentUserProvider(new BcryptHasher, RememberedUser::class),
        new Store('s', new ArraySessionHandler(120)), rehashOnLogin: false, hashKey: $cmd['app_key']);
    $request = Request::create('/');
    if (isset($cmd['value'])) {
        $request->cookies->set($guard->getRecallerName(), $cmd['value']);
    }
    $guard->setRequest($request);
    $guard->setCookieJar($jar = new CookieJar);

    if (isset($cmd['login'])) {
        $guard->login(RememberedUser::findOrFail($cmd['login']), true);

        return ['value' => $jar->queued($guard->getRecallerName())->getValue()];
    }
    $user = $guard->user();

    return ['name' => $guard->getRecallerName(), 'user' => $user ? (string) $user->getAuthIdentifier() : ''];
}
