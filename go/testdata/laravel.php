<?php
// Cross-language fixture: drives REAL Illuminate components so Go tests can
// prove byte-level compatibility. Usage: php laravel.php '<json command>'
// Needs a composer vendor dir with illuminate/{encryption,support,session,cache,redis,queue,cookie,database} + predis.
namespace Laneshift\Bridge {
    class RunLaneJob { public $lane; public $handler; public $payload; }
}
namespace {

$vendor = getenv('LARAVEL_VENDOR') ?: __DIR__ . '/vendor';
require $vendor . '/autoload.php';

use Illuminate\Container\Container;
use Illuminate\Cache\Repository;
use Illuminate\Cache\RedisStore;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Encryption\Encrypter;
use Illuminate\Redis\RedisManager;
use Illuminate\Session\CacheBasedSessionHandler;
use Illuminate\Session\DatabaseSessionHandler;
use Illuminate\Session\Store;
use Illuminate\Database\Capsule\Manager as Capsule;
use Illuminate\Queue\RedisQueue;

$cmd = json_decode($argv[1], true);
$container = new Container();
Container::setInstance($container);

function redisManager(array $cmd, $container) {
    $opts = isset($cmd['redis_prefix']) ? ['prefix' => $cmd['redis_prefix']] : [];
    return new RedisManager($container, 'predis', [
        'client' => 'predis', 'options' => $opts,
        'default' => ['url' => $cmd['redis_url']],
    ]);
}
function keyOf(string $appKey): string {
    return base64_decode(substr($appKey, 7));
}
function cacheRepo(array $cmd, $container): Repository {
    $redis = redisManager($cmd, $container);
    return new Repository(new RedisStore($redis, $cmd['cache_prefix'], 'default'));
}

class SanctumUser extends \Illuminate\Database\Eloquent\Model {
    use \Laravel\Sanctum\HasApiTokens;
    protected $table = 'users';
    protected $guarded = [];
}
function sanctumBoot(array $cmd, $container) {
    $container->instance('config', new \Illuminate\Config\Repository(['sanctum' => ['token_prefix' => $cmd['prefix'] ?? '']]));
    $container->instance('date', new \Illuminate\Support\DateFactory);
    \Illuminate\Support\Facades\Facade::setFacadeApplication($container);
    touch($cmd['sqlite']); // the sqlite connector resolves existing paths without needing base_path()
    $cap = new Capsule;
    $cap->addConnection(['driver' => 'sqlite', 'database' => $cmd['sqlite']]);
    $cap->setAsGlobal();
    $cap->bootEloquent();
    $schema = $cap->schema();
    if (! $schema->hasTable('users')) {
        $schema->create('users', function ($t) { $t->id(); $t->string('name'); $t->timestamps(); });
        SanctumUser::create(['name' => 'Ada']);
    }
    if (! $schema->hasTable('personal_access_tokens')) {
        $schema->create('personal_access_tokens', function ($t) {
            $t->id(); $t->morphs('tokenable'); $t->text('name'); $t->string('token', 64)->unique();
            $t->text('abilities')->nullable(); $t->timestamp('last_used_at')->nullable();
            $t->timestamp('expires_at')->nullable()->index(); $t->timestamps();
        });
    }
}

require __DIR__ . '/../../tests/Fixtures/session_stores.php';
function ssRedis(array $a, $container) { return $a['driver'] === 'redis' ? new CacheBasedSessionHandler(cacheRepo($a, $container), 120) : null; }

$out = [];
switch ($cmd['op']) {
case 'store_write':
    $out = ss_write($cmd, ssRedis($cmd, $container));
    break;
case 'store_read':
    $out = ss_read($cmd, ssRedis($cmd, $container));
    break;
case 'make_session':
    $key = keyOf($cmd['app_key']);
    $enc = new Encrypter($key, 'AES-256-CBC');
    if ($cmd['driver'] === 'redis') {
        $handler = new CacheBasedSessionHandler(cacheRepo($cmd, $container), 120);
    } else {
        $cap = new Capsule;
        $cap->addConnection(['driver' => 'sqlite', 'database' => $cmd['sqlite']]);
        $cap->setAsGlobal();
        $handler = new DatabaseSessionHandler($cap->getConnection(), 'sessions', 120);
    }
    $store = new Store($cmd['cookie'], $handler, null, $cmd['serialization'] ?? 'php');
    $store->start();
    $store->put('_token', $cmd['token']);
    if (!empty($cmd['user_id'])) {
        $store->put('login_web_' . sha1('Illuminate\\Auth\\SessionGuard'), $cmd['user_id']);
    }
    $store->put('flash_demo', ['a' => 1, 'b' => [true, null, 1.5, 'x']]);
    if (isset($cmd['password'])) { // what SessionGuard::login and AuthenticateSession store
        $guard = new \Illuminate\Auth\SessionGuard('web', new \Illuminate\Auth\EloquentUserProvider(new \Illuminate\Hashing\BcryptHasher, 'x'),
            $store, hashKey: $cmd['app_key']);
        $store->put('password_hash_web', $guard->hashPasswordForCookie($cmd['password']));
    }
    if (isset($cmd['errors'])) { // as redirect()->withErrors() does
        $bag = new \Illuminate\Support\ViewErrorBag;
        $bag->put('default', new \Illuminate\Support\MessageBag($cmd['errors']));
        $store->flash('errors', $bag);
    }
    $store->save();
    $id = $store->getId();
    $out = [
        'session_id' => $id,
        'cookie' => rawurlencode($enc->encrypt(CookieValuePrefix::create($cmd['cookie'], $key) . $id, false)),
        'xsrf' => rawurlencode($enc->encrypt(CookieValuePrefix::create('XSRF-TOKEN', $key) . $cmd['token'], false)),
        'old_key_cookie' => null,
    ];
    break;

case 'read_errors': // what the next PHP request sees in $errors
    $store = new Store($cmd['cookie'], new CacheBasedSessionHandler(cacheRepo($cmd, $container), 120), $cmd['session_id'], $cmd['serialization']);
    $store->start();
    $bags = $store->get('errors')?->getBags() ?? [];
    $out = ['bags' => array_map(fn ($b) => ['format' => $b->getFormat(), 'messages' => $b->getMessages()], $bags)];
    break;

case 'remember': // SessionGuard's "remember me"
    require __DIR__ . '/../../tests/Fixtures/remember.php';
    $out = remember_guard($cmd);
    break;

case 'encrypt_cookie': // encrypt with arbitrary key/cipher
    $key = keyOf($cmd['app_key']);
    $enc = new Encrypter($key, $cmd['cipher']);
    $out = ['cookie' => rawurlencode($enc->encrypt(CookieValuePrefix::create($cmd['name'], $key) . $cmd['value'], false))];
    break;

case 'decrypt': // verify Go-produced ciphertext
    $key = keyOf($cmd['app_key']);
    $enc = new Encrypter($key, 'AES-256-CBC');
    $out = ['plain' => $enc->decrypt(urldecode($cmd['payload']), false)];
    break;

case 'cache_put':
    cacheRepo($cmd, $container)->put($cmd['key'], $cmd['value'], $cmd['ttl']);
    break;
case 'cache_get':
    $out = ['value' => cacheRepo($cmd, $container)->get($cmd['key'])];
    break;
case 'lock_try': // can PHP take the lock Go holds?
    $lock = cacheRepo($cmd, $container)->lock($cmd['name'], 30);
    $out = ['acquired' => $lock->get()];
    if ($out['acquired']) { $lock->release(); }
    break;
case 'lock_hold':
    $lock = cacheRepo($cmd, $container)->lock($cmd['name'], 60);
    $out = ['acquired' => $lock->get(), 'owner' => $lock->owner()];
    break;
case 'lock_release_owner': // restore a lock held by Go and release it
    $lock = cacheRepo($cmd, $container)->restoreLock($cmd['name'], $cmd['owner']);
    $out = ['released' => $lock->release()];
    break;

case 'queue_push': // PHP dispatches a lane job via the real RedisQueue
    $q = new RedisQueue(redisManager($cmd, $container), 'default');
    $q->setContainer($container);
    $job = new \Laneshift\Bridge\RunLaneJob();
    $job->lane = $cmd['lane']; $job->handler = $cmd['handler']; $job->payload = $cmd['payload'];
    $q->push($job, '', $cmd['queue']);
    break;
case 'queue_inspect': // decode a payload the Go side pushed, as Laravel would
    $payload = json_decode($cmd['raw'], true);
    $obj = unserialize($payload['data']['command'], ['allowed_classes' => [\Laneshift\Bridge\RunLaneJob::class]]);
    $out = ['job' => $payload['job'], 'uuid' => $payload['uuid'], 'attempts' => $payload['attempts'],
        'commandName' => $payload['data']['commandName'],
        'class' => get_class($obj), 'lane' => $obj->lane, 'handler' => $obj->handler, 'payload' => $obj->payload];
    break;
// ---- round 2: rate limiting ----
case 'rl_hit':
case 'rl_state':
case 'rl_clear':
    $rl = new \Illuminate\Cache\RateLimiter(cacheRepo($cmd, $container));
    if ($cmd['op'] === 'rl_hit') { $out['hits'] = $rl->hit($cmd['key'], $cmd['decay']); }
    if ($cmd['op'] === 'rl_clear') { $rl->clear($cmd['key']); }
    $out += [
        'attempts' => (int) $rl->attempts($cmd['key']),
        'available_in' => $rl->availableIn($cmd['key']),
        'too_many' => $rl->tooManyAttempts($cmd['key'], $cmd['max'] ?? 3),
        'remaining' => $rl->remaining($cmd['key'], $cmd['max'] ?? 3),
    ];
    break;
case 'rl_clean':
    $rl = new \Illuminate\Cache\RateLimiter(cacheRepo($cmd, $container));
    $out = ['cleaned' => array_map(fn ($k) => $rl->cleanRateLimiterKey($k), $cmd['keys'])];
    break;
case 'rl_throttle': // the real ThrottleRequests middleware with a named limiter
    $rl = new \Illuminate\Cache\RateLimiter(cacheRepo($cmd, $container));
    $rl->for($cmd['name'], fn ($r) => \Illuminate\Cache\RateLimiting\Limit::perMinute($cmd['max'])->by($cmd['by']));
    $mw = new \Illuminate\Routing\Middleware\ThrottleRequests($rl);
    $req = \Illuminate\Http\Request::create('/x', 'GET');
    try {
        $res = $mw->handle($req, fn () => new \Illuminate\Http\Response('ok'), $cmd['name']);
        $out = ['status' => $res->getStatusCode(), 'headers' => $res->headers->all()];
    } catch (\Illuminate\Http\Exceptions\ThrottleRequestsException $e) {
        $out = ['status' => $e->getStatusCode(), 'headers' => $e->getHeaders()];
    }
    break;
case 'rl_signature': // ThrottleRequests::resolveRequestSignature for a user / a guest
    $rl = new \Illuminate\Cache\RateLimiter(cacheRepo($cmd, $container));
    $mw = new \Illuminate\Routing\Middleware\ThrottleRequests($rl);
    $m = new ReflectionMethod($mw, 'resolveRequestSignature');
    $req = \Illuminate\Http\Request::create('/x', 'GET', [], [], [], ['REMOTE_ADDR' => $cmd['ip']]);
    if (isset($cmd['user_id'])) {
        $req->setUserResolver(fn () => new class($cmd['user_id']) { function __construct(private $id) {} function getAuthIdentifier() { return $this->id; } });
    } else {
        $route = new \Illuminate\Routing\Route('GET', '/x', ['domain' => $cmd['domain'] ?? '']);
        $req->setRouteResolver(fn () => $route);
    }
    $out = ['signature' => $m->invoke($mw, $req)];
    break;
// ---- round 2: tracing ----
case 'trace_make': // a traceparent minted by PHP (what an upstream Laravel app would send)
    $tid = bin2hex(random_bytes(16)); $sid = bin2hex(random_bytes(8));
    $out = ['traceparent' => "00-$tid-$sid-" . ($cmd['flags'] ?? '01'), 'trace_id' => $tid, 'span_id' => $sid];
    break;
case 'trace_check': // validate Go-produced headers with the W3C grammar, as a PHP consumer would
    $ok = (bool) preg_match('/^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$/', $cmd['traceparent'], $m)
        && $m[1] !== str_repeat('0', 32) && $m[2] !== str_repeat('0', 16);
    $out = ['valid' => $ok, 'trace_id' => $m[1] ?? null, 'span_id' => $m[2] ?? null, 'flags' => $m[3] ?? null];
    break;
// ---- round 2: maintenance mode + feature flags ----
case 'maint_down': // the real maintenance drivers write the payload Go must read
    $payload = $cmd['payload'];
    if (($cmd['driver'] ?? 'file') === 'cache') {
        $repo = cacheRepo($cmd, $container);
        $factory = new class($repo) implements \Illuminate\Contracts\Cache\Factory { function __construct(public $r) {} function store($name = null) { return $this->r; } };
        (new \Illuminate\Foundation\CacheBasedMaintenanceMode($factory, 'redis', 'illuminate:foundation:down'))->activate($payload);
    } else {
        $m = new class($cmd['file']) extends \Illuminate\Foundation\FileBasedMaintenanceMode { function __construct(public $f) {} protected function path(): string { return $this->f; } };
        $m->activate($payload);
    }
    break;
case 'maint_cookie': // mint / validate the bypass cookie with the real class
    $container->instance('config', new \Illuminate\Config\Repository(['session' => ['path' => '/', 'domain' => null]]));
    $container->instance('date', new \Illuminate\Support\DateFactory);
    \Illuminate\Support\Facades\Facade::setFacadeApplication($container);
    if (isset($cmd['validate'])) {
        $out = ['valid' => \Illuminate\Foundation\Http\MaintenanceModeBypassCookie::isValid($cmd['validate'], $cmd['secret'])];
    } else {
        $c = \Illuminate\Foundation\Http\MaintenanceModeBypassCookie::create($cmd['secret']);
        $out = ['value' => $c->getValue(), 'expires' => $c->getExpiresTime()];
    }
    break;
case 'maint_middleware': // run the real PreventRequestsDuringMaintenance against the down file
    $base = $cmd['base'];
    @mkdir($base . '/storage/framework', 0777, true);
    copy($cmd['file'], $base . '/storage/framework/down');
    $app = new \Illuminate\Foundation\Application($base);
    $app->instance('config', new \Illuminate\Config\Repository(['session' => ['path' => '/', 'domain' => null], 'app' => ['maintenance' => ['driver' => 'file']]]));
    $app->instance('date', new \Illuminate\Support\DateFactory);
    $app->singleton(\Illuminate\Contracts\Foundation\MaintenanceMode::class, fn () => new \Illuminate\Foundation\FileBasedMaintenanceMode);
    \Illuminate\Support\Facades\Facade::setFacadeApplication($app);
    $mw = new \Illuminate\Foundation\Http\Middleware\PreventRequestsDuringMaintenance($app);
    $server = ['HTTP_ACCEPT' => $cmd['json'] ?? false ? 'application/json' : 'text/html'];
    $req = \Illuminate\Http\Request::create($cmd['uri'], 'GET', [], isset($cmd['cookie']) ? ['laravel_maintenance' => $cmd['cookie']] : [], [], $server);
    $app->instance('request', $req); $app->instance(\Illuminate\Http\Request::class, $req);
    $app->instance('url', new \Illuminate\Routing\UrlGenerator(new \Illuminate\Routing\RouteCollection, $req));
    $app->make('redirect')->setSession(new Store('s', new \Illuminate\Session\ArraySessionHandler(120)));
    try {
        $res = $mw->handle($req, fn () => new \Illuminate\Http\Response('passed', 200));
        $out = ['status' => $res->getStatusCode(), 'body' => $res instanceof \Illuminate\Http\RedirectResponse ? '' : $res->getContent(),
            'location' => $res->headers->get('Location'), 'cookies' => array_map(fn ($c) => $c->getName(), $res->headers->getCookies()), 'headers' => $res->headers->allPreserveCase()];
    } catch (\Symfony\Component\HttpKernel\Exception\HttpException $e) {
        $out = ['status' => $e->getStatusCode(), 'body' => 'exception', 'headers' => $e->getHeaders(), 'cookies' => []];
    }
    break;
case 'feature_set': // a Laravel app writing a flag
    cacheRepo($cmd, $container)->forever('laneshift:feature:' . $cmd['name'], $cmd['flag']);
    break;
case 'feature_get':
    $out = ['flag' => cacheRepo($cmd, $container)->get('laneshift:feature:' . $cmd['name'])];
    break;
case 'feature_bucket': // reference bucket: crc32("<name>:<user>") % 100
    $out = ['buckets' => array_map(fn ($u) => crc32($cmd['name'] . ':' . $u) % 100, $cmd['users'])];
    break;
// ---- round 2: Sanctum ----
case 'sanctum_issue':
case 'sanctum_find':
    sanctumBoot($cmd, $container);
    if ($cmd['op'] === 'sanctum_issue') {
        $user = SanctumUser::first();
        $exp = isset($cmd['expires_in']) ? \Illuminate\Support\Carbon::now()->addSeconds($cmd['expires_in']) : null;
        $nt = $user->createToken($cmd['name'], $cmd['abilities'] ?? ['*'], $exp);
        $out = ['token' => $nt->plainTextToken, 'id' => $nt->accessToken->getKey()];
    } else {
        $t = \Laravel\Sanctum\PersonalAccessToken::findToken($cmd['token']);
        $out = ['found' => $t !== null];
        if ($t) {
            $out += ['id' => $t->getKey(), 'name' => $t->name, 'tokenable_id' => $t->tokenable_id,
                'tokenable_type' => $t->tokenable_type, 'abilities' => $t->abilities,
                'can' => array_map(fn ($a) => $t->can($a), $cmd['check'] ?? []),
                'last_used_at' => $t->last_used_at?->toDateTimeString(), 'expires_at' => $t->expires_at?->toDateTimeString()];
        }
    }
    break;
}
echo json_encode($out ?: new \stdClass, JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION);
}
