<?php

namespace Laneshift;

use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Contracts\Session\Middleware\AuthenticatesSessions;
use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Support\Arr;
use Illuminate\Support\ConfigurationUrlParser;

/** Config sections the lanes read besides the route map: disks, broadcast, console, session, redis, cache (ARCHITECTURE §3, §23, §28). */
class ExportExtras
{
    private const DISK_KEYS = ['driver', 'root', 'url', 'visibility', 'bucket', 'region', 'key', 'secret', 'endpoint', 'use_path_style_endpoint'];

    /** @return array<string, array> local and s3 disks from config/filesystems.php; contains secrets */
    public static function disks(?array $disks = null): array
    {
        $out = [];
        foreach ($disks ?? config('filesystems.disks', []) as $name => $d) {
            if (! in_array($d['driver'] ?? null, ['local', 's3'], true)) {
                continue;
            }
            $out[$name] = array_filter(array_intersect_key($d, array_flip(self::DISK_KEYS)), fn ($v) => $v !== null && $v !== '');
        }

        return $out;
    }

    /** @return array|null the reverb/pusher connection (the default one when it is one of them), else null */
    public static function broadcast(?array $cfg = null): ?array
    {
        $cfg ??= config('broadcasting', []);
        $conns = $cfg['connections'] ?? [];
        $default = $cfg['default'] ?? null;
        $name = in_array($default, ['reverb', 'pusher'], true) ? $default : collect(['reverb', 'pusher'])->first(fn ($n) => ! empty($conns[$n]['key']));
        if (! $name || empty($conns[$name])) {
            return null;
        }
        $c = $conns[$name];
        $o = $c['options'] ?? [];
        $host = $o['host'] ?? (isset($o['cluster']) ? "api-{$o['cluster']}.pusher.com" : null);
        $scheme = $o['scheme'] ?? (($o['useTLS'] ?? true) ? 'https' : 'http');

        return array_filter([
            'driver' => $name, 'app_id' => isset($c['app_id']) ? (string) $c['app_id'] : null, 'key' => $c['key'] ?? null, 'secret' => $c['secret'] ?? null,
            'host' => $host, 'port' => isset($o['port']) ? (int) $o['port'] : ($scheme === 'https' ? 443 : 80), 'scheme' => $scheme,
        ], fn ($v) => $v !== null && $v !== '');
    }

    /** @return array{token:string}|null */
    public static function console(?array $cfg = null): ?array
    {
        $t = ($cfg ?? config('laneshift.console', []))['token'] ?? null;

        return $t ? ['token' => (string) $t] : null;
    }

    /** The session settings a lane cannot guess: a fresh app names its cookie `<app>-session` and serializes as json. */
    public static function session(): array
    {
        return [
            'driver' => (string) config('session.driver'),
            'cookie' => (string) config('session.cookie'),
            'table' => (string) config('session.table', 'sessions'),
            'lifetime' => (int) config('session.lifetime', 120),
            'serialization' => (string) config('session.serialization', 'php'),
            'encrypt' => (bool) config('session.encrypt'),
        ] + self::store() + self::passwordCheck() + self::originCheck();
    }

    /** What only the file or the cookie session store needs. */
    private static function store(): array
    {
        return match (config('session.driver')) {
            'file' => [
                'files' => (string) config('session.files'),
                'lottery' => array_map('intval', array_values((array) config('session.lottery', [2, 100]))),
            ],
            // as CookieServiceProvider sets up the jar the cookie store writes through
            'cookie' => [
                'path' => (string) config('session.path', '/'),
                'domain' => config('session.domain'),
                'secure' => is_bool($secure = config('session.secure')) ? $secure : null,
                'same_site' => config('session.same_site'),
                'expire_on_close' => (bool) config('session.expire_on_close'),
            ],
            default => [],
        };
    }

    /**
     * Whether lanes must compare `password_hash_web` with the user's password, as AuthenticateSession does (that
     * is how "log out other devices" works), and where the users are: lanes also check the row is still there, as
     * SessionGuard does. No `users` with `authenticate_session` = lanes cannot check: guest.
     */
    private static function passwordCheck(): array
    {
        [$check, $stateful] = self::authenticatesSessions();
        $sanctum = ! empty($stateful) && config('sanctum.middleware.authenticate_session');
        $users = null;
        $provider = config('auth.providers.'.config('auth.guards.web.provider'), []);
        if (($provider['driver'] ?? null) === 'database') {
            $users = ['table' => (string) $provider['table'], 'id' => 'id', 'password' => 'password', 'remember_token' => 'remember_token'];
        } elseif (($provider['driver'] ?? null) === 'eloquent' && class_exists($provider['model'] ?? '')) {
            $m = new $provider['model'];
            // a lane has one database: users on another connection cannot be looked up for existence alone
            if ($check || $sanctum || in_array($m->getConnectionName(), [null, config('database.default')], true)) {
                $users = ['table' => $m->getConnection()->getTablePrefix().$m->getTable(), 'id' => $m->getAuthIdentifierName(), 'password' => $m->getAuthPasswordName()]
                    // empty: the model has no "remember me", so lanes honour none
                    + ($m->getRememberTokenName() ? ['remember_token' => $m->getRememberTokenName()] : [])
                    + (in_array(SoftDeletes::class, class_uses_recursive($m), true) ? ['deleted_at' => $m->getDeletedAtColumn()] : []);
            }
        }

        return ['authenticate_session' => $check] + ($stateful !== null ? ['sanctum_stateful' => $stateful] : [])
            + ($sanctum ? ['sanctum_authenticate_session' => true] : [])
            + ($users ? ['users' => $users] : []);
    }

    /**
     * Laravel 13's PreventRequestForgery accepts `Sec-Fetch-Site: same-origin` without a token. Exported only when
     * the `web` group runs it with that method unchanged, so lanes never accept more than the app does.
     */
    private static function originCheck(): array
    {
        $base = 'Illuminate\Foundation\Http\Middleware\PreventRequestForgery';
        if (! class_exists($base)) {
            return [];
        }
        app(HttpKernel::class);
        foreach (app('router')->resolveMiddleware(['web']) as $middleware) {
            $class = is_string($middleware) ? explode(':', $middleware)[0] : '';
            if (is_a($class, $base, true) && (new \ReflectionMethod($class, 'hasValidOrigin'))->class === $base) {
                return ['origin_check' => [
                    'allow_same_site' => (bool) (new \ReflectionProperty($class, 'allowSameSite'))->getValue(),
                    'origin_only' => (bool) (new \ReflectionProperty($class, 'originOnly'))->getValue(),
                ]];
            }
        }

        return [];
    }

    /**
     * Whether a route runs AuthenticateSession, and the frontends Sanctum treats as stateful: only for those does
     * EnsureFrontendRequestsAreStateful start a session on an API route (and run Sanctum's own password check,
     * out of the router's sight).
     *
     * @return array{bool, list<string>|null} [] = no cookie counts on an API request; null = no Sanctum
     */
    private static function authenticatesSessions(): array
    {
        $stateful = config('sanctum.stateful') === null ? null : (in_array('web', Arr::wrap(config('sanctum.guard', 'web')), true)
            ? array_values(array_filter((array) config('sanctum.stateful'))) : []);
        try {
            // Groups and aliases (`web`, `auth.session`) reach the router only once the HTTP kernel is built, which
            // artisan does not do by itself. Building it replaces the groups, so read what providers added first.
            $router = app('router');
            $added = array_merge([], ...array_values($router->getMiddlewareGroups()));
            app(HttpKernel::class);
            $used = $router->resolveMiddleware([...array_keys($router->getMiddlewareGroups()), ...$added]);
            foreach ($router->getRoutes() as $route) {
                array_push($used, ...array_values($router->gatherRouteMiddleware($route)));
            }
        } catch (\Throwable) {
            return [true, $stateful]; // cannot tell, so check
        }
        $check = $sanctum = false;
        foreach (array_unique(array_filter($used, 'is_string')) as $middleware) {
            $class = explode(':', $middleware)[0];
            $check = $check || is_a($class, AuthenticatesSessions::class, true);
            $sanctum = $sanctum || str_ends_with($class, '\\EnsureFrontendRequestsAreStateful');
        }

        return [$check, $stateful === null || $sanctum ? $stateful : []];
    }

    /** The cache prefix Laravel puts in front of session and cache keys (a store may name its own). */
    public static function cache(): array
    {
        $store = config('cache.stores.'.(config('laneshift.flags.store') ?: config('cache.default')), []);
        if (($store['driver'] ?? null) !== 'redis') {
            $store = config('cache.stores.'.(config('session.store') ?: 'redis'), []);
        }

        return ['prefix' => (string) ($store['prefix'] ?? config('cache.prefix'))];
    }

    /**
     * The client's key prefix and which Redis database holds what: a default app keeps the cache on 1 and
     * everything else on 0, while a lane has one REDIS_URL. The server address stays the lane's own.
     */
    public static function redis(): array
    {
        $db = function (string $connection): ?int {
            $c = config("database.redis.$connection");

            // as RedisManager reads it: a database in the url wins over `database`
            return $c ? (int) ((new ConfigurationUrlParser)->parseConfiguration($c)['database'] ?? 0) : null;
        };
        $store = config('cache.stores.'.(config('laneshift.flags.store') ?: config('cache.default')), []);

        return array_filter([
            // the client adds this in front of every key: a lane has to add it itself
            'prefix' => config('database.redis') ? (string) config('database.redis.options.prefix', '') : null,
            'default_db' => $db('default'),
            'session_db' => config('session.driver') === 'redis' ? $db(config('session.connection') ?: 'default') : null,
            'cache_db' => ($store['driver'] ?? null) === 'redis' ? $db($store['connection'] ?? 'default') : null,
            // as CacheManager picks it
            'lock_db' => ($store['driver'] ?? null) === 'redis' ? $db($store['lock_connection'] ?? $store['connection'] ?? 'default') : null,
        ], fn ($v) => $v !== null);
    }

    /**
     * REDIS_URL for a lane, built from the app's default Redis connection (REDIS_URL, or REDIS_HOST, PORT, PASSWORD,
     * USERNAME and DB) so `laneshift:dev` can hand it to lanes. Null with no TCP server to name. Contains the password:
     * only for a child process's environment, never the exported config.
     */
    public static function redisUrl(): ?string
    {
        $c = config('database.redis.default');
        if (! is_array($c)) {
            return null;
        }
        $c = (new ConfigurationUrlParser)->parseConfiguration($c);
        $host = (string) ($c['host'] ?? '');
        if ($host === '' || str_starts_with($host, '/')) {
            return null; // nothing set, or a unix socket: the lanes only speak TCP
        }
        $scheme = ($c['scheme'] ?? $c['driver'] ?? null) === 'tls' || str_starts_with($host, 'tls://') ? 'rediss' : 'redis';
        $host = preg_replace('#^(tls|tcp)://#', '', $host);
        $user = (string) ($c['username'] ?? '');
        $password = (string) ($c['password'] ?? '');
        $auth = $user.$password === '' ? '' : rawurlencode($user).':'.rawurlencode($password).'@';

        return sprintf('%s://%s%s:%d/%d', $scheme, $auth, str_contains($host, ':') ? "[$host]" : $host, $c['port'] ?? 6379, $c['database'] ?? 0);
    }

    /** The exact file laneshift:export-config writes (route map + extras); doctor compares against it. */
    public static function json(RouteMap $map): string
    {
        return json_encode($map->export() + self::all(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    }

    public static function all(): array
    {
        return array_filter(['disks' => self::disks() ?: null, 'broadcast' => self::broadcast(), 'console' => self::console(), 'pins' => [...AuthPins::pins(), ...Livewire::pins(), ...Attributes\Routes::pins()] ?: null,
            // the zone timestamps are stored in: lanes need it to read token expiry. The proxy's health check sends
            // the url's host, so lanes that check the host accept it.
            'app' => ['timezone' => (string) config('app.timezone', 'UTC'), 'url' => (string) config('app.url')],
            // what lanes encrypt with when they write (cookie store, session.encrypt)
            'cipher' => (string) config('app.cipher', 'AES-256-CBC'),
            'session' => self::session(), 'redis' => self::redis() ?: null, 'cache' => self::cache()]);
    }
}
