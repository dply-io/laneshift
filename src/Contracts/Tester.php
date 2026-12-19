<?php

namespace Laneshift\Contracts;

use Illuminate\Support\Facades\Http;
use Throwable;

/**
 * Runs every fixture case against every implementation of a contract over real HTTP through the proxy,
 * pinning the lane with X-Laneshift-Force-Lane (§31B). Compares status, normalized JSON and error shape.
 */
final class Tester
{
    /**
     * @param  list<string>  $lanes  the first is the reference when a case has no `expect`
     * @return array{lanes:list<string>,rows:list<array>,ok:bool}
     */
    public static function run(array $model, string $base, array $lanes, ?string $fixtures, ?string $only = null, bool $record = false): array
    {
        $rows = [];
        foreach ($model['operations'] as $op) {
            if ($only && $op['id'] !== $only) {
                continue;
            }
            $cases = Fixtures::for($model, $op, $fixtures);
            foreach ($cases as $i => $case) {
                $res = [];
                foreach ($lanes as $lane) {
                    $res[$lane] = self::call($op, $case, $base, $lane);
                }
                if ($record) {
                    $ref = $res[$lanes[0]];
                    $cases[$i]['expect'] = ['status' => $ref['status'], 'body' => $ref['body']];
                }
                $rows[] = ['op' => $op['id'], 'case' => $case['name'], 'cells' => self::compare($case, $res, $lanes[0])];
            }
            if ($record && $fixtures) {
                Fixtures::save($fixtures, $op['id'], array_map(fn ($c) => array_filter($c, fn ($v) => $v !== null), $cases));
            }
        }

        return ['lanes' => $lanes, 'rows' => $rows, 'ok' => ! array_filter($rows, fn ($r) => array_filter($r['cells'], fn ($c) => ! $c['ok']))];
    }

    private static function call(array $op, array $case, string $base, string $lane): array
    {
        $path = preg_replace_callback('/\{(\w+)\}/', fn ($m) => rawurlencode((string) ($case['request']['path'][$m[1]] ?? '')), $op['path']);
        $t0 = microtime(true);
        try {
            $q = $case['request']['query'] ?? [];
            $req = Http::withHeaders(['X-Laneshift-Force-Lane' => $lane, 'Accept' => 'application/json'])->timeout(max(2, ($op['timeoutMs'] ?? 5000) / 1000));
            $r = $req->send($op['method'], rtrim($base, '/').$path.($q ? '?'.http_build_query($q) : ''), ($case['request']['body'] ?? []) ? ['json' => $case['request']['body']] : []);
            $body = json_decode($r->body(), true, 512, JSON_PRESERVE_ZERO_FRACTION);

            return ['status' => $r->status(), 'body' => Normalize::body($body ?? $r->body(), $case['ignore'] ?? []), 'ms' => (int) round((microtime(true) - $t0) * 1000),
                'forced' => $r->header('X-Laneshift-Forced') ?: null, 'failover' => $r->header('X-Laneshift-Failover') ?: null, 'error' => null, 'json' => $body !== null];
        } catch (Throwable $e) {
            return ['status' => 0, 'body' => null, 'ms' => (int) round((microtime(true) - $t0) * 1000), 'forced' => null, 'failover' => null, 'error' => $e->getMessage(), 'json' => false];
        }
    }

    private static function compare(array $case, array $res, string $refLane): array
    {
        $ref = isset($case['expect'])
            ? ['status' => $case['expect']['status'], 'body' => Normalize::body($case['expect']['body'], $case['ignore'] ?? [])]
            : ['status' => $res[$refLane]['status'], 'body' => $res[$refLane]['body']];
        $cells = [];
        foreach ($res as $lane => $r) {
            $why = null;
            if ($r['error']) {
                $why = 'request failed: '.$r['error'];
            } elseif ($r['forced'] !== $lane) {
                $why = 'proxy did not honour X-Laneshift-Force-Lane (allow_force_lane off?)';
            } elseif ($r['failover'] !== null) { // with fallback_failover the proxy answered from PHP after the lane failed
                $why = "lane {$r['failover']} failed and PHP answered instead (X-Laneshift-Failover)";
            } elseif ($r['status'] !== $ref['status']) {
                $why = "status {$r['status']}, expected {$ref['status']}";
            } elseif (! $r['json']) {
                $why = 'body is not JSON';
            } elseif ($r['body'] !== $ref['body']) {
                $why = 'body differs: '.self::firstDiff($ref['body'], $r['body']);
            } elseif ($shape = self::badShape($r)) {
                $why = $shape;
            }
            $cells[$lane] = ['ok' => $why === null, 'status' => $r['status'], 'ms' => $r['ms'], 'reason' => $why];
        }

        return $cells;
    }

    /** Error responses must be {message, code} (mapped) or {message, errors} (422) or {message} (500). */
    private static function badShape(array $r): ?string
    {
        if ($r['status'] < 400 || ! is_array($r['body'])) {
            return null;
        }
        $keys = array_keys($r['body']);
        sort($keys);
        $ok = match (true) {
            $r['status'] === 422 => $keys === ['errors', 'message'],
            $r['status'] >= 500 => $keys === ['message'],
            default => $keys === ['code', 'message'],
        };

        return $ok ? null : 'error shape is {'.implode(',', $keys).'}';
    }

    public static function firstDiff(mixed $a, mixed $b, string $path = '$'): string
    {
        if (is_array($a) && is_array($b)) {
            foreach (array_unique(array_merge(array_keys($a), array_keys($b))) as $k) {
                if (! array_key_exists($k, $a) || ! array_key_exists($k, $b)) {
                    return "$path.$k ".(array_key_exists($k, $a) ? 'missing' : 'unexpected');
                }
                if ($a[$k] !== $b[$k]) {
                    return self::firstDiff($a[$k], $b[$k], "$path.$k");
                }
            }
        }

        return "$path expected ".json_encode($a).' got '.json_encode($b);
    }
}
