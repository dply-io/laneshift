<?php

namespace App\Support;

use RuntimeException;

/**
 * The "Code used" panel's data: for a demo page, each example's real handlers (cut from the real files, see
 * config/demo-code.php) and the route-map rule that sends the request to that lane. Nothing is stored or copied.
 */
class DemoCode
{
    /** The only places a snippet may come from. */
    private const ALLOWED = ['app/', 'lanes/', 'routes/', 'config/laneshift.php', 'config/shop-flow.json'];

    public static function page(string $key): array
    {
        $out = [];
        foreach (config('demo-code.'.$key, []) as $ex) {
            $lanes = [];
            foreach (['php', 'rust', 'go'] as $lane) {
                if (! isset($ex[$lane])) {
                    continue;
                }
                $path = is_array($ex['path']) ? $ex['path'][$lane] : str_replace('{lane}', $lane, $ex['path']);
                try {
                    $lanes[$lane] = ['path' => $path, 'rule' => self::rule($ex['method'], $path), 'code' => self::cut(...$ex[$lane]), 'error' => null];
                } catch (RuntimeException $e) {
                    $lanes[$lane] = ['path' => $path, 'rule' => null, 'code' => null, 'error' => $e->getMessage()];
                }
            }
            $out[] = ['title' => $ex['title'], 'method' => $ex['method'], 'lanes' => $lanes];
        }

        return $out;
    }

    /** Cut one handler: ['file', 'start', 'end', 'code'] (code de-indented), from `$find`'s line to its closing brace (or $lines lines). */
    public static function cut(string $file, string $find, ?int $lines = null): array
    {
        $path = self::file($file);
        $all = file($path, FILE_IGNORE_NEW_LINES);
        $s = null;
        foreach ($all as $i => $l) {
            if (str_contains($l, $find)) {
                $s = $i;
                break;
            }
        }
        if ($s === null) {
            throw new RuntimeException("'$find' not found in $file");
        }
        $line = $all[$s];
        $indent = substr($line, 0, strlen($line) - strlen(ltrim($line)));
        if ($lines !== null) {
            $e = $s + $lines - 1;
        } elseif (substr_count($line, '{') > 0 && substr_count($line, '{') === substr_count($line, '}')) {
            $e = $s; // a one-line handler
        } else {
            $e = null;
            for ($j = $s + 1; $j < count($all); $j++) {
                if (preg_match('/^'.preg_quote($indent, '/').'\}[\)\];,]*$/', $all[$j])) {
                    $e = $j;
                    break;
                }
            }
            if ($e === null) {
                throw new RuntimeException("no closing brace for '$find' in $file");
            }
        }
        // the attributes and doc comments written right above the handler belong to it
        while ($s > 0 && preg_match('#^\s*(//|/\*|\*|\#\[)#', $all[$s - 1])) {
            $s--;
        }
        $slice = array_slice($all, $s, $e - $s + 1);
        $n = strlen($indent);
        $code = implode("\n", array_map(fn ($l) => str_starts_with($l, $indent) ? substr($l, $n) : ltrim($l), $slice));
        if (trim($code) === '') {
            throw new RuntimeException("empty snippet for '$find' in $file");
        }

        return ['file' => $file, 'start' => $s + 1, 'end' => $e + 1, 'code' => $code];
    }

    /** The first route-map rule matching method + path, as the PHP array line it is written as, plus where it is written. */
    public static function rule(string $method, string $path): array
    {
        foreach (config('laneshift.routes') as $r) {
            $m = $r['methods'] ?? null;
            if (fnmatch($r['path'], $path) && ($m === null || in_array(strtoupper($method), $m, true))) {
                return ['text' => self::line($r).',', 'at' => self::where($r['path'])];
            }
        }

        return ['text' => "// no rule matches: the request goes to 'fallback_lane' => '".config('laneshift.fallback_lane')."'", 'at' => 'config/laneshift.php'];
    }

    private static function where(string $rule): string
    {
        foreach (['config/laneshift.php' => "'path' => '$rule'", 'config/shop-flow.json' => '"rule": "'.$rule.'"'] as $f => $needle) {
            foreach (file(base_path($f), FILE_IGNORE_NEW_LINES) as $i => $l) {
                if (str_contains($l, $needle)) {
                    return $f.':'.($i + 1);
                }
            }
        }

        return 'config/laneshift.php';
    }

    private static function line(array $r): string
    {
        $parts = [];
        foreach ($r as $k => $v) {
            $parts[] = (is_int($k) ? '' : "'$k' => ").(is_array($v) ? self::line($v) : var_export($v, true));
        }

        return '['.implode(', ', $parts).']';
    }

    private static function file(string $file): string
    {
        $ok = ! str_contains($file, '..') && collect(self::ALLOWED)->contains(fn ($a) => str_starts_with($file, $a));
        $path = $ok ? realpath(base_path($file)) : false;
        if (! $path || ! str_starts_with($path, realpath(base_path()).DIRECTORY_SEPARATOR)) {
            throw new RuntimeException("$file is not a readable file in the allowed list");
        }

        return $path;
    }
}
