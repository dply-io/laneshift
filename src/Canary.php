<?php

namespace Laneshift;

use InvalidArgumentException;

/** Live canary state (ARCHITECTURE §21): Redis hash <prefix>laneshift:canary:<md5(methods|path)>, which wins over config. */
class Canary
{
    public function __construct(private RouteMap $map) {}

    /** md5 of "METHODS|path" as the proxy builds it: methods upper-cased, unique, sorted and joined by ",". */
    public static function routeKey(array $route): string
    {
        $methods = array_unique(array_map('strtoupper', $route['methods'] ?? []));
        sort($methods, SORT_STRING);

        return md5(implode(',', $methods).'|'.$route['path']);
    }

    public static function redisKey(array $route): string
    {
        return Redis::prefix().'laneshift:canary:'.self::routeKey($route);
    }

    /** @return array<int, array> routes that carry a canary option */
    public function routes(): array
    {
        return array_values(array_filter($this->map->routes(), fn ($r) => isset($r['canary'])));
    }

    /** Route by path, route key or unique key prefix. */
    public function find(string $needle): array
    {
        foreach ($this->routes() as $r) {
            if ($r['path'] === $needle || self::routeKey($r) === $needle) {
                return $r;
            }
        }
        $hits = strlen($needle) < 4 ? [] : array_values(array_filter($this->routes(), fn ($r) => str_starts_with(self::routeKey($r), $needle)));
        if (count($hits) === 1) {
            return $hits[0];
        }
        throw new InvalidArgumentException("No canary route '$needle' (see laneshift:canary list).");
    }

    /** @return array{percent:?int, rolled_back_at:?int, reason:?string, updated_at:?int} */
    public function state(array $route): array
    {
        $h = (array) Redis::connection()->hgetall(self::redisKey($route));

        return [
            'percent' => isset($h['percent']) ? (int) $h['percent'] : null,
            'rolled_back_at' => self::stamp($h['rolled_back_at'] ?? ''),
            'reason' => ($h['reason'] ?? '') !== '' ? $h['reason'] : null,
            'updated_at' => self::stamp($h['updated_at'] ?? ''),
        ];
    }

    /** A hash timestamp as unix seconds: PHP writes seconds, the proxy's rollback writes RFC 3339. */
    private static function stamp(string $v): ?int
    {
        return $v === '' ? null : (ctype_digit($v) ? (int) $v : (strtotime($v) ?: null));
    }

    /** Percent in effect: live state wins over config. */
    public function effective(array $route): int
    {
        return $this->state($route)['percent'] ?? (int) $route['canary']['percent'];
    }

    public function set(array $route, int $percent): void
    {
        if ($percent < 0 || $percent > 100) {
            throw new InvalidArgumentException('percent must be 0-100');
        }
        $c = Redis::connection();
        $k = self::redisKey($route);
        $c->hmset($k, ['percent' => $percent, 'updated_at' => time()]);
        $c->hdel($k, 'rolled_back_at', 'reason'); // a manual set re-arms a rolled-back canary
    }

    /** The canary lane takes everything; edit the route's `lane` in config to make it permanent. */
    public function promote(array $route): void
    {
        $this->set($route, 100);
    }

    public function rollback(array $route, string $reason = 'manual'): void
    {
        Redis::connection()->hmset(self::redisKey($route), ['percent' => 0, 'rolled_back_at' => time(), 'reason' => $reason, 'updated_at' => time()]);
    }
}
