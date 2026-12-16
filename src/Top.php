<?php

namespace Laneshift;

use Illuminate\Support\Facades\Http;

/** Reads the proxy's /__laneshift/stats (ARCHITECTURE §23) and shapes it into table rows. */
class Top
{
    public static function fetch(string $url, ?string $token = null): array
    {
        $r = Http::timeout(3)->acceptJson()->withHeaders($token ? ['Authorization' => "Bearer $token"] : [])->get($url);
        if ($r->status() === 401 || $r->status() === 403) {
            throw new \RuntimeException('The proxy refused the console ('.$r->status().'): set laneshift.console.token, or run the proxy on this machine with --console-local (laneshift:dev does).');
        }
        if (! $r->ok() || ! is_array($r->json())) {
            throw new \RuntimeException("Unexpected answer from $url: HTTP ".$r->status());
        }

        return $r->json();
    }

    /** @return array{0: string[], 1: array[]} header and rows for the lanes table */
    public static function lanes(array $stats): array
    {
        $rows = [];
        foreach (self::named($stats['lanes'] ?? [], 'lane') as $name => $l) {
            $rows[] = [$name, self::n($l['rps'] ?? null, 1), self::ms($l['p50'] ?? null), self::ms($l['p95'] ?? null), self::ms($l['p99'] ?? null), self::n($l['errors'] ?? null, 0), self::n($l['inflight'] ?? null, 0)];
        }

        return [['lane', 'rps', 'p50', 'p95', 'p99', 'errors', 'inflight'], $rows];
    }

    /** @return array{0: string[], 1: array[]} */
    public static function routes(array $stats): array
    {
        $rows = [];
        foreach (self::named($stats['routes'] ?? [], 'route') as $name => $r) {
            $rows[] = [$r['path'] ?? $name, $r['lane'] ?? '-', self::n($r['hits'] ?? null, 0), self::canary($r['canary'] ?? null),
                self::pct($r['cache_hit_rate'] ?? $r['cache']['hit_rate'] ?? null), self::pct($r['shadow_diff_rate'] ?? $r['shadow']['diff_rate'] ?? null)];
        }

        return [['route', 'lane', 'hits', 'canary', 'cache hit', 'shadow diff'], $rows];
    }

    public static function uptime(array $stats): string
    {
        $s = (int) ($stats['uptime_seconds'] ?? $stats['uptime_s'] ?? $stats['uptime'] ?? 0);

        return sprintf('%dh %02dm %02ds', intdiv($s, 3600), intdiv($s % 3600, 60), $s % 60);
    }

    /** Accepts {name: {...}} or [{name|lane|route|path: .., ...}]. */
    private static function named(array $items, string $label): array
    {
        $out = [];
        foreach ($items as $k => $v) {
            $out[is_string($k) ? $k : ($v[$label] ?? $v['name'] ?? $v['path'] ?? $k)] = (array) $v;
        }

        return $out;
    }

    private static function canary(mixed $c): string
    {
        if (! is_array($c)) {
            return $c === null || $c === '' ? '-' : (string) $c;
        }
        $s = ($c['percent'] ?? '?').'%'.(isset($c['lane']) ? ' '.$c['lane'] : '');

        return ! empty($c['rolled_back_at']) || ! empty($c['rolled_back']) ? $s.' ROLLED BACK' : $s;
    }

    private static function n(mixed $v, int $d): string
    {
        return is_numeric($v) ? number_format((float) $v, $d, '.', '') : '-';
    }

    private static function ms(mixed $v): string
    {
        return is_numeric($v) ? number_format((float) $v, 1, '.', '').' ms' : '-';
    }

    private static function pct(mixed $v): string
    {
        return is_numeric($v) ? number_format((float) $v * 100, 1, '.', '').'%' : '-';
    }
}
