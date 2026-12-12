<?php

namespace App\Support;

/** Which lane is rendering this request, and the lane-prefix helpers the shared views use (see demo/render-pages.md). */
class Lane
{
    /** @return array{0: string, 1: string}  [lane, path without the /lane/<lane> prefix] */
    private static function split(): array
    {
        $p = '/'.ltrim(request()->path(), '/');

        return preg_match('#^/lane/(php|rust|go|rails)(/.*)$#', $p, $m) ? [$m[1], $m[2]] : ['php', $p];
    }

    /** php plus every configured lane (an optional one is left out when its toolchain is missing). */
    public static function all(): array
    {
        return ['php', ...array_keys(config('laneshift.lanes'))];
    }

    public static function current(): string
    {
        return self::split()[0];
    }

    /** '' on the plain routes, '/lane/<lane>' on the lane-prefixed ones. */
    public static function prefix(): string
    {
        return str_starts_with(request()->path(), 'lane/') ? '/lane/'.self::current() : '';
    }

    /** Prefix a switchable page path (/shop, /cart); everything else stays as is. */
    public static function url(string $path): string
    {
        return self::prefix().$path;
    }

    /** Fixed order tag, q, page; empty values and page 1 are dropped; urlencode (space = +). */
    public static function query(array $params): string
    {
        $out = [];
        foreach (['tag', 'q', 'page'] as $k) {
            $v = (string) ($params[$k] ?? '');
            if ($v !== '' && ! ($k === 'page' && $v === '1')) {
                $out[] = $k.'='.urlencode($v);
            }
        }

        return $out ? '?'.implode('&', $out) : '';
    }

    /** Path + canonical query when this page can be rendered by any lane, else null. */
    public static function switchPath(): ?string
    {
        $path = self::split()[1];
        if (! preg_match('#^/(shop(/[^/]+)?|cart|checkout|order/\d+)$#', $path)) {
            return null;
        }
        $q = request()->query();

        return $path.self::query(['tag' => $q['tag'] ?? '', 'q' => $q['q'] ?? '', 'page' => $q['page'] ?? '']);
    }

    public static function cartCount(): int
    {
        return (int) array_sum((array) session('cart', []));
    }
}
