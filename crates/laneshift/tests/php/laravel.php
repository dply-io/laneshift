<?php
// Drives real Illuminate components so the Rust crate is tested against genuine Laravel formats.
// usage: php laravel.php <cmd> '<json args>'   -> prints one JSON document
require __DIR__.'/vendor/autoload.php';

use Illuminate\Container\Container;
use Illuminate\Encryption\Encrypter;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Redis\RedisManager;
use Illuminate\Cache\RedisStore;
use Illuminate\Cache\Repository;
use Illuminate\Session\CacheBasedSessionHandler;
use Illuminate\Session\DatabaseSessionHandler;
use Illuminate\Session\Store;
use Illuminate\Queue\RedisQueue;
use Illuminate\Database\Capsule\Manager as DB;

require __DIR__.'/RunLaneJob.php';
require __DIR__.'/Fixture.php';

function key_bytes(string $k): string { return str_starts_with($k, 'base64:') ? base64_decode(substr($k, 7)) : $k; }
function redis_mgr(array $a): RedisManager {
    $u = parse_url($a['redis']);
    return new RedisManager(new Container, 'phpredis', ['default' => [
        'host' => $u['host'], 'port' => $u['port'] ?? 6379, 'database' => (int) ltrim($u['path'] ?? '/0', '/'),
        'options' => ['prefix' => $a['redis_prefix'] ?? ''],
    ]]);
}
function cache_repo(array $a): Repository { return new Repository(new RedisStore(redis_mgr($a), $a['cache_prefix'], 'default')); }
function login_key(): string { return 'login_web_'.sha1('Illuminate\Auth\SessionGuard'); }
function out($v) { echo json_encode($v, JSON_UNESCAPED_SLASHES); }

[$cmd, $a] = [$argv[1], json_decode($argv[2] ?? '{}', true)];
$key = isset($a['key']) ? key_bytes($a['key']) : null;
$enc = $key ? new Encrypter($key, $a['cipher'] ?? 'AES-256-CBC') : null;

require __DIR__.'/../../../../tests/Fixtures/session_stores.php';
function ss_redis(array $a) { return $a['driver'] === 'redis' ? new CacheBasedSessionHandler(cache_repo($a), 120) : null; }

switch ($cmd) {
case 'store_write':
    out(ss_write($a, ss_redis($a)));
    break;
case 'store_read':
    out(ss_read($a, ss_redis($a)));
    break;
case 'remember': // SessionGuard's "remember me"
    require __DIR__.'/../../../../tests/Fixtures/remember.php';
    out(remember_guard($a));
    break;
case 'encrypt_cookie': // what EncryptCookies sends for a cookie
    out(rawurlencode($enc->encrypt(CookieValuePrefix::create($a['name'], $key).$a['value'], false)));
    break;
case 'xsrf': // XSRF-TOKEN cookie value
    out(rawurlencode($enc->encrypt(CookieValuePrefix::create('XSRF-TOKEN', $key).$a['value'], false)));
    break;
case 'decrypt_cookie': // PHP decrypting a cookie produced by Rust
    $p = $enc->decrypt(rawurldecode($a['cookie']), false);
    out(['valid' => CookieValuePrefix::validate($a['name'], $p, [$key]) !== null, 'value' => CookieValuePrefix::remove($p)]);
    break;
case 'session_redis': // write a session exactly as Laravel's redis session driver does
    $h = new CacheBasedSessionHandler(cache_repo($a), 120);
    $s = new Store('laravel_session', $h, $a['id'], $a['serialization'] ?? 'php');
    $s->start(); $s->put('_token', $a['csrf']); $s->put('flash', ['a' => 1, 'b' => [true, null, 1.5]]);
    if (!empty($a['user'])) $s->put(login_key(), $a['user']);
    if (isset($a['password'])) { // what SessionGuard::login and AuthenticateSession store
        $guard = new Illuminate\Auth\SessionGuard('web', new Illuminate\Auth\EloquentUserProvider(new Illuminate\Hashing\BcryptHasher, 'x'), $s, hashKey: $a['key']);
        $s->put('password_hash_web', $guard->hashPasswordForCookie($a['password']));
    }
    $s->save();
    out(rawurlencode($enc->encrypt(CookieValuePrefix::create('laravel_session', $key).$s->getId(), false)));
    break;
case 'session_read': // start() as a request would: decodes, and rebuilds the ViewErrorBag from JSON
    $s = new Store('laravel_session', new CacheBasedSessionHandler(cache_repo($a), 120), $a['id'], $a['serialization']);
    $s->start();
    out(['errors' => $s->get('errors')?->getBag('default')->messages(), 'old' => $s->get('_old_input'), 'flash' => $s->get('inertia.flash_data'), '_flash' => $s->get('_flash')]);
    break;
case 'session_db':
    $db = new DB; $db->addConnection(['driver' => 'sqlite', 'database' => $a['db']]); $db->setAsGlobal();
    $h = new DatabaseSessionHandler($db->getConnection(), 'sessions', 120, new Container);
    $s = new Store('laravel_session', $h, $a['id'], $a['serialization'] ?? 'php');
    $s->start(); $s->put('_token', $a['csrf']);
    if (!empty($a['user'])) $s->put(login_key(), $a['user']);
    $s->save();
    out(rawurlencode($enc->encrypt(CookieValuePrefix::create('laravel_session', $key).$s->getId(), false)));
    break;
case 'cache_put':
    cache_repo($a)->put($a['k'], $a['v'], $a['ttl'] ?? 60); out(true); break;
case 'cache_get':
    out(cache_repo($a)->get($a['k'])); break;
case 'lock_acquire': // returns owner or null
    $l = cache_repo($a)->getStore()->lock($a['name'], 30); out($l->get() ? $l->owner() : null); break;
case 'lock_release_owner':
    $l = cache_repo($a)->getStore()->restoreLock($a['name'], $a['owner']); out($l->release()); break;
case 'queue_push': // Laravel pushes a job addressed to a lane
    $q = new RedisQueue(redis_mgr($a), 'default', 'default', 60);
    $q->setContainer(new Container);
    $id = $q->push(new Laneshift\Bridge\RunLaneJob($a['lane'], $a['handler'], $a['args']), '', $a['queue']);
    out($id); break;
case 'queue_pop': // real RedisQueue::pop on something Rust pushed
    $q = new RedisQueue(redis_mgr($a), 'default', 'default', 60);
    $q->setContainer(new Container);
    $j = $q->pop($a['queue']);
    if (!$j) { out(null); break; }
    $p = $j->payload(); $cmdObj = unserialize($p['data']['command']);
    out(['payload' => $p, 'class' => get_class($cmdObj), 'lane' => $cmdObj->lane, 'handler' => $cmdObj->handler,
         'args' => $cmdObj->args, 'attempts' => $j->attempts()]);
    break;
case 'queue_size':
    out((new RedisQueue(redis_mgr($a), 'default', 'default', 60))->size($a['queue'])); break;

// ---- round 2 -------------------------------------------------------------------------------------
case 'rl': // real Illuminate RateLimiter on the Redis store: ops = [[op, key, ...], ...]
    $rl = new Illuminate\Cache\RateLimiter(cache_repo($a)); $res = [];
    foreach ($a['ops'] as $op) {
        $res[] = match ($op[0]) {
            'hit' => $rl->hit($op[1], $op[2] ?? 60), 'attempts' => (int) $rl->attempts($op[1]),
            'too_many' => $rl->tooManyAttempts($op[1], $op[2]), 'remaining' => $rl->remaining($op[1], $op[2]),
            'clear' => $rl->clear($op[1]), 'available_in' => $rl->availableIn($op[1]),
            'forget' => cache_repo($a)->forget($op[1]),
            'clean' => $rl->cleanRateLimiterKey($op[1]),
        };
    }
    out($res); break;
case 'sanctum_seed': // real Sanctum createToken(): returns plain text tokens + ids
    $env = Fixture\boot($a['db']); $res = [];
    foreach ($a['users'] as $u) { Fixture\User::create(['id' => $u, 'name' => "u$u"]); }
    foreach ($a['tokens'] as $t) {
        $user = Fixture\User::find($t['user']);
        $n = $user->createToken($t['name'], $t['abilities'] ?? ['*'], isset($t['expires']) ? Carbon\Carbon::now()->addSeconds($t['expires']) : null);
        if (isset($t['created_ago'])) { $n->accessToken->forceFill(['created_at' => Carbon\Carbon::now()->subMinutes($t['created_ago'])])->save(); }
        $res[] = ['plain' => $n->plainTextToken, 'id' => $n->accessToken->id];
    }
    out($res); break;
case 'sanctum_check': // what PHP's Sanctum thinks of a bearer string
    Fixture\boot($a['db']);
    $t = Laravel\Sanctum\PersonalAccessToken::findToken($a['token']);
    out($t ? ['id' => $t->id, 'tokenable_id' => $t->tokenable_id, 'abilities' => $t->abilities, 'last_used_at' => $t->last_used_at?->toDateTimeString()] : null); break;
case 'down_cookie':
    Fixture\boot($a['db'] ?? ':memory:');
    out(['cookie' => Illuminate\Foundation\Http\MaintenanceModeBypassCookie::create($a['secret'])->getValue(),
         'valid' => isset($a['check']) ? Illuminate\Foundation\Http\MaintenanceModeBypassCookie::isValid(rawurldecode($a['check']), $a['secret']) : null]); break;
case 'down_cache': // CacheBasedMaintenanceMode payload as `artisan down` stores it with the cache driver
    cache_repo($a)->put($a['down_key'], $a['payload']); out(true); break;
case 'down_cache_clear':
    out(cache_repo($a)->forget($a['down_key'])); break;
case 'flags_set': // what Laneshift\Flags::set() stores (ARCHITECTURE.md section 18): cache `laneshift:feature:<name>` forever + the name index
    $c = cache_repo($a);
    foreach ($a['flags'] as $n => $v) { $c->forever('laneshift:feature:'.$n, $v); }
    $c->forever('laneshift:feature-index', array_keys($a['flags']));
    out(true); break;
default: fwrite(STDERR, "unknown cmd\n"); exit(2);
}
