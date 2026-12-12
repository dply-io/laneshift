<?php

namespace Laneshift;

use Illuminate\Support\ConfigurationUrlParser;

/** Config sections the lanes read besides the route map: disks, broadcast, console, session, redis (ARCHITECTURE §3, §23, §28). */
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
        ];
    }

    /**
     * Which Redis database holds what: a default app keeps the cache on 1 and everything else on 0,
     * while a lane has one REDIS_URL. Only numbers, the server address stays the lane's own.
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
            'default_db' => $db('default'),
            'session_db' => config('session.driver') === 'redis' ? $db(config('session.connection') ?: 'default') : null,
            'cache_db' => ($store['driver'] ?? null) === 'redis' ? $db($store['connection'] ?? 'default') : null,
            // as CacheManager picks it
            'lock_db' => ($store['driver'] ?? null) === 'redis' ? $db($store['lock_connection'] ?? $store['connection'] ?? 'default') : null,
        ], fn ($v) => $v !== null);
    }

    /** The exact file laneshift:export-config writes (route map + extras); doctor compares against it. */
    public static function json(RouteMap $map): string
    {
        return json_encode($map->export() + self::all(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    }

    public static function all(): array
    {
        return array_filter(['disks' => self::disks() ?: null, 'broadcast' => self::broadcast(), 'console' => self::console(), 'pins' => [...AuthPins::pins(), ...Livewire::pins()] ?: null,
            'session' => self::session(), 'redis' => self::redis() ?: null]);
    }
}
