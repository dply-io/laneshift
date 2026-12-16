<?php

namespace Laneshift;

use Laneshift\Attributes\Routes;
use Laneshift\Contracts\Reader;

/** Config routes first, then #[Lane] attributes, then contract routes; the earlier source wins (§31). */
final class Merge
{
    public static function app(): RouteMap
    {
        $config = (array) config('laneshift');
        $lanes = is_array($config['lanes'] ?? null) ? $config['lanes'] : [];
        $warnings = [];
        $extra = [];
        if ($config['attributes'] ?? true) {
            $attr = Routes::collect(app('router'), $lanes);
            $warnings = $attr->conflicts;
            $extra = self::specificFirst($attr->rules);
        }
        if (($config['contracts']['paths'] ?? []) !== []) {
            $c = Reader::routes($config);
            $warnings = array_merge($warnings, $c['warnings']);
            $extra = array_merge($extra, self::specificFirst($c['rules']));
        }

        return self::merge($config, $extra, $warnings);
    }

    public static function merge(array $config, array $extra, array $warnings = []): RouteMap
    {
        if (RouteMap::shapeErrors($config)) {
            return new RouteMap($config, [], $warnings); // untouched, so validate() can say what is wrong
        }
        $kept = array_map(fn ($r) => $r + ['source' => ['kind' => 'config']], $config['routes'] ?? []);
        $over = [];
        foreach ($extra as $r) {
            $by = null;
            foreach ($kept as $k) {
                if (is_string($k['path'] ?? null) && Routes::overlap($k['methods'] ?? [], $r['methods'] ?? []) &&preg_match(RouteMap::regex($k['path']), str_replace('*', 'x', $r['path']))) {
                    $by = $k;
                    break;
                }
            }
            if ($by) {
                $over[] = $r + ['overridden_by' => $by['source']['kind'] === 'config' ? 'config '.$by['path'] : $by['source']['kind'].' '.$by['path']];
            } else {
                $kept[] = $r;
            }
        }

        return new RouteMap(['routes' => $kept] + $config, $over, $warnings);
    }

    /** More specific globs first (fewer `*`, then longer), stable otherwise. */
    private static function specificFirst(array $rules): array
    {
        $i = 0;
        $keyed = array_map(fn ($r) => [substr_count($r['path'], '*'), -strlen($r['path']), $i++, $r], $rules);
        usort($keyed, fn ($a, $b) => array_slice($a, 0, 3) <=> array_slice($b, 0, 3));

        return array_column($keyed, 3);
    }
}
