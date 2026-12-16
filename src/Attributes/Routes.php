<?php

namespace Laneshift\Attributes;

use Illuminate\Routing\Route;
use Illuminate\Routing\Router;
use ReflectionClass;
use ReflectionMethod;

/**
 * Reads #[Lane] / #[PinnedToPhp] from the controllers behind the router's routes and returns route-map rules
 * (same shape as config/laneshift.php routes) plus a `source` and a list of conflicts. Group prefixes and resource
 * controllers need no special handling: by the time they are routes, their action is Class@method.
 */
final class Routes
{
    /** @var list<string> */
    public array $conflicts = [];

    /** @var list<array> rules with 'source' => ['kind'=>'attribute','file','line','target'] */
    public array $rules = [];

    /** @var list<array{path:string,methods:array,reason:string}> */
    public array $pins = [];

    public static function collect(Router $router, array $lanes = []): self
    {
        $self = new self;
        foreach ($router->getRoutes()->getRoutes() as $route) {
            $self->route($route, $lanes);
        }

        return $self;
    }

    /**
     * The `pins` entries for every #[PinnedToPhp] action, config rules or not. The reason is fixed: the proxy sends
     * it to the client, so the attribute's own text stays in PHP.
     *
     * @return list<array{path:string,methods?:list<string>,reason:string}>
     */
    public static function pins(): array
    {
        if (! (config('laneshift.attributes') ?? true)) {
            return [];
        }
        $out = [];
        foreach (self::collect(app('router'), config('laneshift.lanes') ?? [])->pins as $p) {
            $methods = in_array('GET', $p['methods'], true) ? [...$p['methods'], 'HEAD'] : $p['methods'];
            $out[$p['path'].'|'.implode(',', $methods)] = array_filter(['path' => $p['path'], 'methods' => $methods, 'reason' => 'attribute']);
        }
        ksort($out);

        return array_values($out);
    }

    private function route(Route $route, array $lanes): void
    {
        [$class, $method] = self::action($route);
        if ($class === null || ! class_exists($class)) {
            return;
        }
        $rc = new ReflectionClass($class);
        $rm = $rc->hasMethod($method) ? $rc->getMethod($method) : null;
        // a method attribute replaces the class one; no merge
        foreach ([$rm, $rc] as $target) {
            if ($target === null) {
                continue;
            }
            $attrs = array_merge($target->getAttributes(Lane::class), $target->getAttributes(PinnedToPhp::class));
            if (! $attrs) {
                continue;
            }
            $where = $this->where($target, $rc, $attrs[0]->getName());
            $label = $class.($target instanceof ReflectionMethod ? "::$method" : '');
            if (count($attrs) > 1) {
                $this->conflicts[] = "$label has ".count($attrs)." lane attributes (".implode(', ', array_map(fn ($a) => '#['.class_basename($a->getName()).']', $attrs)).') at '.$where['file'].':'.$where['line'].'; the first one is used';
            }
            $this->emit($route, $attrs[0]->newInstance(), $where + ['kind' => 'attribute', 'target' => $label], $lanes);

            return;
        }
    }

    private function emit(Route $route, Lane|PinnedToPhp $attr, array $source, array $lanes): void
    {
        $methods = array_values(array_diff($route->methods(), ['HEAD']));
        $opts = $attr instanceof Lane ? $attr->options() : ['lane' => 'php'];
        $opts['methods'] ??= count($methods) >= 6 ? null : $methods; // Route::any = no method restriction
        $lane = $opts['lane'];
        $where = $source['target'].' ('.$source['file'].':'.$source['line'].')';
        if ($attr instanceof Lane) {
            if ($lane !== 'php' && ! isset($lanes[$lane])) {
                $this->conflicts[] = "$where: lane '$lane' is not a configured lane; rule ignored";

                return;
            }
            if ($attr->shadow && array_diff($opts['methods'] ?? ['POST'], ['GET', 'HEAD'])) {
                $this->conflicts[] = "$where: shadow is GET/HEAD only (§9) but the route accepts ".implode('|', $opts['methods'] ?? ['any']);
            }
            if (($attr->canary['lane'] ?? null) === $lane) {
                $this->conflicts[] = "$where: canary lane equals the route's lane '$lane'";
            }
        }
        foreach (self::globs($route->uri()) as $path) {
            foreach ($this->rules as $prev) {
                if ($prev['path'] === $path && self::overlap($prev['methods'] ?? [], $opts['methods'] ?? []) && $prev['lane'] !== $lane) {
                    $this->conflicts[] = "$where: path $path is claimed for '$lane' here and '{$prev['lane']}' at {$prev['source']['target']}";
                }
            }
            $this->rules[] = ['path' => $path] + $opts + ['source' => $source];
            if ($attr instanceof PinnedToPhp) {
                $this->pins[] = ['path' => $path, 'methods' => $opts['methods'] ?? [], 'reason' => $attr->reason ?: 'pinned'];
            }
        }
    }

    /** `/a/{id}` -> `/a/*`; a trailing `{id?}` also yields `/a`. */
    public static function globs(string $uri): array
    {
        $uri = '/'.ltrim($uri, '/');
        $glob = fn (string $u) => preg_replace('/\{[^}]+\}/', '*', $u);
        $out = [$glob(str_replace('?}', '}', $uri))];
        while (preg_match('#/\{[^}/]+\?\}$#', $uri)) {
            $uri = preg_replace('#/\{[^}/]+\?\}$#', '', $uri);
            $out[] = $glob($uri === '' ? '/' : $uri);
        }

        return array_values(array_unique($out));
    }

    public static function overlap(array $a, array $b): bool
    {
        return ! $a || ! $b || array_intersect(array_map('strtoupper', $a), array_map('strtoupper', $b)) !== [];
    }

    /** @return array{0:?string,1:string} */
    public static function action(Route $route): array
    {
        $uses = $route->getAction('uses');
        if (is_string($uses)) {
            return str_contains($uses, '@') ? explode('@', $uses, 2) : [$uses, '__invoke'];
        }
        if (is_array($uses) && isset($uses[0], $uses[1]) && is_string($uses[0])) {
            return [$uses[0], $uses[1]];
        }

        return [null, ''];
    }

    private function where(ReflectionClass|ReflectionMethod $t, ReflectionClass $rc, string $attr): array
    {
        $file = $t->getFileName() ?: $rc->getFileName();
        $start = $t->getStartLine() ?: 1;
        $short = class_basename($attr);
        $lines = is_file($file) ? file($file) : [];
        for ($i = min($start, count($lines)); $i >= max(1, $start - 25); $i--) {
            if (isset($lines[$i - 1]) && preg_match('/#\[[^\]]*\b'.$short.'\b/', $lines[$i - 1])) {
                return ['file' => self::rel($file), 'line' => $i];
            }
        }

        return ['file' => self::rel($file), 'line' => $start];
    }

    public static function rel(string $file): string
    {
        $base = function_exists('base_path') ? rtrim(base_path(), '/').'/' : '';

        return $base && str_starts_with($file, $base) ? substr($file, strlen($base)) : $file;
    }
}
