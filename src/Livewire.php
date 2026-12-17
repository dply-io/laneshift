<?php

namespace Laneshift;

use Illuminate\Routing\Route;
use Illuminate\Support\Facades\Route as Router;

/**
 * Livewire coexistence (ARCHITECTURE §30): Livewire routes are pinned to PHP, lanes cannot run components.
 * Everything here reads the live router, so it follows `Livewire::setUpdateRoute()`, prefixes and new page components.
 */
class Livewire
{
    /**
     * Router URIs Livewire registers itself (update, upload-file, preview-file, assets; hashed prefixes included).
     * Livewire 4 adds `js/{component}.js` and `css/{component}.css` (+ `.global.css`), closures with no name.
     */
    private const SYSTEM = '#^livewire[^/]*/(update$|upload-file$|preview-file/|livewire[^/]*\.js|(js|css)/)#';

    /** @return list<array{path:string,methods?:list<string>,reason:string}> deterministic, deduplicated */
    public static function pins(): array
    {
        $out = [];
        foreach (Router::getRoutes()->getRoutes() as $route) {
            if (! self::isLivewire($route->uri(), $route->getName(), $route->getActionName())) {
                continue;
            }
            $methods = array_values(array_diff($route->methods(), ['OPTIONS']));
            foreach (self::globs($route->uri()) as $glob) {
                $out[$glob.'|'.implode(',', $methods)] = ['path' => $glob, 'methods' => $methods, 'reason' => 'livewire'];
            }
        }
        foreach ((array) config('laneshift.pins', []) as $extra) { // app-defined extra pins: '/path*' or ['path' => .., 'methods' => [..]]
            $e = is_string($extra) ? ['path' => $extra] : $extra;
            $out[$e['path'].'|'.implode(',', $e['methods'] ?? [])] = array_filter(['path' => $e['path'], 'methods' => $e['methods'] ?? null, 'reason' => $e['reason'] ?? 'livewire']);
        }
        ksort($out);

        return array_values($out);
    }

    /** Is a router row (uri, name, action string as in route:list) Livewire-backed? */
    public static function isLivewire(string $uri, ?string $name, ?string $action): bool
    {
        $uri = ltrim($uri, '/');
        if (preg_match(self::SYSTEM, $uri) || ($name !== null && preg_match('/(^|\.)livewire\.[a-z-]+$/', $name))) {
            return true;
        }
        $class = explode('@', (string) $action)[0];

        return $class !== '' && $class !== 'Closure' && (str_starts_with($class, 'Livewire\\') || (class_exists($class) && is_subclass_of($class, \Livewire\Component::class)));
    }

    /** `/posts/{post}/edit` -> `/posts/*\/edit`; a trailing optional `{x?}` also yields the shorter path. */
    private static function globs(string $uri): array
    {
        $uri = '/'.ltrim($uri, '/');
        $globs = [preg_replace('/\{[^}]+\}/', '*', $uri)];
        if (preg_match('#^(.*?)/\{[^}/]+\?\}$#', $uri, $m)) {
            $globs[] = preg_replace('/\{[^}]+\}/', '*', $m[1]) ?: '/';
        }

        return $globs;
    }

    /** @return list<string> doctor messages: one per non-php route rule that overlaps a pin */
    public static function conflicts(RouteMap $map, ?array $pins = null, string $what = 'Livewire route'): array
    {
        $out = [];
        foreach ($map->routes() as $rule) {
            if (($rule['lane'] ?? 'php') === 'php') {
                continue;
            }
            $rm = array_map('strtoupper', $rule['methods'] ?? []);
            foreach ($pins ?? self::pins() as $pin) {
                $pm = $pin['methods'] ?? [];
                $path = str_replace('*', 'x', $pin['path']);
                $hit = preg_match(RouteMap::regex($rule['path']), $path) || preg_match(RouteMap::regex($pin['path']), str_replace('*', 'x', $rule['path']));
                if ($hit && (! $rm || ! $pm || array_intersect($rm, $pm))) {
                    $out[] = "route '{$rule['path']}' → {$rule['lane']} matches $what {$pin['path']}; the proxy pins it to php anyway, so narrow the rule "
                        ."(e.g. '".rtrim(preg_replace('#/?\*$#', '', $rule['path']), '/')."/api/*') or remove it";
                    break;
                }
            }
        }

        return $out;
    }
}
