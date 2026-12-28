<?php

namespace Laneshift\Commands;

use Illuminate\Console\Command;
use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Contracts\Routing\UrlRoutable;
use Illuminate\Routing\Route;
use Illuminate\Routing\Router;
use Laneshift\Attributes\Routes;
use Laneshift\AuthPins;
use Laneshift\Livewire;
use Laneshift\Maintenance;
use Laneshift\RouteMap;

/**
 * Middleware does not follow a route to a lane. This lists what each moved route runs in Laravel and what can stand in
 * for it. It cannot read lane code: "helper" means a helper exists, not that the lane applies it.
 */
class MiddlewareCommand extends Command
{
    protected $signature = 'laneshift:middleware {--fail-on-uncovered : Exit 1 when a moved route has middleware nothing covers}';

    protected $description = 'List the middleware of every route moved to a lane, and what covers it there';

    private const WEB = 'web group: Web() / .web(&app)';

    public function handle(RouteMap $map): int
    {
        $map->assertValid();
        $report = self::report($map);
        $uncovered = 0;

        foreach ($report['rules'] as $rule) {
            $this->line("\n<info>{$rule['label']}</info>");
            $rule['routes'] || $this->line('  no Laravel route here (the lane serves it alone)');
            foreach ($rule['routes'] as $route) {
                $this->line("  {$route['route']}".($route['middleware'] ? '' : '  (no route middleware)'));
                foreach ($route['middleware'] as $m) {
                    $uncovered += $m['status'] === 'NOT COVERED' ? 1 : 0;
                    $this->row($m);
                }
            }
        }
        $this->line("\n<info>Global middleware</info> (runs on every PHP request; not counted by --fail-on-uncovered)");
        foreach ($report['global'] as $m) {
            $this->row($m);
        }
        $this->line("\n\"helper\" means a lane helper exists; this command cannot tell whether your lane code uses it.");
        $uncovered
            ? $this->warn("$uncovered route middleware not covered on lanes")
            : $this->info('All route middleware has a helper or is handled');

        return $uncovered && $this->option('fail-on-uncovered') ? self::FAILURE : self::SUCCESS;
    }

    private function row(array $m): void
    {
        $status = $m['status'] === 'NOT COVERED' ? '<comment>! NOT COVERED</comment>' : $m['status'];
        $this->line("    {$m['name']} — $status".($m['how'] ? ": {$m['how']}" : ''));
    }

    public static function uncovered(RouteMap $map): int
    {
        $all = array_merge([], ...array_column(self::report($map)['rules'], 'routes'));

        return count(array_filter(array_merge([], ...array_column($all, 'middleware')), fn ($m) => $m['status'] === 'NOT COVERED'));
    }

    /** The router with its middleware aliases and groups in place. */
    public static function router(): Router
    {
        $router = app('router');
        // Aliases and groups reach the router only once the HTTP kernel is built, which artisan does not do by
        // itself. Building it replaces the groups, so put back what providers added first.
        if (! app()->resolved(HttpKernel::class)) {
            $added = $router->getMiddlewareGroups();
            app(HttpKernel::class);
            foreach ($added as $group => $list) {
                foreach ($list as $class) {
                    $router->pushMiddlewareToGroup($group, $class);
                }
            }
        }

        return $router;
    }

    /** @return array{rules:list<array{label:string,routes:list<array>}>,global:list<array>} */
    public static function report(RouteMap $map): array
    {
        $router = self::router();
        $kernel = app(HttpKernel::class);

        $rules = [];
        foreach ($map->routes() as $i => $r) {
            $lanes = array_diff([$r['lane'], $r['canary']['lane'] ?? 'php'], ['php']);
            if ($lanes) {
                $rules[$i] = ['label' => $r['path'].' '.implode(',', $r['methods'] ?? []).' → '.implode(',', $lanes), 'routes' => []];
            }
        }
        $fallback = $map->fallbackLane();
        $pins = [...AuthPins::pins(), ...Livewire::pins(), ...Routes::pins()]; // once: each call walks every route

        foreach ($router->getRoutes()->getRoutes() as $route) {
            $byRule = [];
            foreach (array_diff($route->methods(), ['HEAD']) as $method) {
                // ponytail: one sample URI per route, so a literal map path inside a {param} route (/users/5) is missed
                foreach (Routes::globs($route->uri()) as $glob) {
                    $path = str_replace('*', '1', $glob);
                    if ($path === Maintenance::HEALTH || self::pinned($path, $method, $pins)) {
                        continue;
                    }
                    $hit = $map->match($path, $method);
                    $key = $hit === null ? 'fallback' : array_search($hit, $map->routes(), true);
                    if (isset($rules[$key]) || ($hit === null && $fallback !== 'php')) {
                        $byRule[$key][$method] = true;
                    }
                }
            }
            if (! $byRule) {
                continue;
            }
            $middleware = $router->gatherRouteMiddleware($route);
            foreach ($byRule as $key => $methods) {
                $rules[$key] ??= ['label' => "unmatched requests → $fallback (fallback_lane)", 'routes' => []];
                $limit = $key === 'fallback' ? null : ($map->routes()[$key]['rate_limit'] ?? null);
                $limit ??= $map->config['rate_limit']['default'] ?? null;
                $rules[$key]['routes'][] = [
                    'route' => implode('|', array_keys($methods)).' /'.ltrim($route->uri(), '/'),
                    'middleware' => array_values(array_map(fn ($m) => self::classify($m, $route, $limit), $middleware)),
                ];
            }
        }

        return [
            'rules' => array_values($rules),
            'global' => array_map(fn ($m) => self::classify($m), method_exists($kernel, 'getGlobalMiddleware') ? $kernel->getGlobalMiddleware() : []),
        ];
    }

    /** Auth and Livewire paths stay on PHP whatever the map says, so their middleware still runs. */
    public static function pinned(string $path, string $method, array $pins): bool
    {
        if (preg_match('#^(?:'.AuthPins::PATTERN.')$#i', $path)) {
            return true;
        }
        foreach ($pins as $pin) {
            $pin = is_array($pin) ? $pin : ['path' => $pin];
            if (preg_match(RouteMap::regex($pin['path']), $path)
                && (empty($pin['methods']) || in_array($method, array_map('strtoupper', $pin['methods']), true))) {
                return true;
            }
        }

        return false;
    }

    /** @return array{name:string,status:string,how:string} */
    private static function classify(mixed $middleware, ?Route $route = null, ?array $limit = null): array
    {
        if (! is_string($middleware)) {
            return ['name' => get_debug_type($middleware), 'status' => 'NOT COVERED', 'how' => ''];
        }
        [$class, $params] = explode(':', $middleware, 2) + [1 => ''];
        $params = $params === '' ? [] : explode(',', $params);
        $is = function (string ...$bases) use ($class) {
            foreach ($bases as $base) {
                if ($class === $base || is_a($class, $base, true)) {
                    return true;
                }
            }

            return false;
        };
        $f = 'Illuminate\\Foundation\\Http\\Middleware\\';
        $s = 'Laravel\\Sanctum\\Http\\Middleware\\';
        $handled = (array) config('laneshift.middleware_handled', []);

        [$status, $how] = match (true) {
            in_array($middleware, $handled, true), in_array($class, $handled, true) => ['handled', 'listed in laneshift.middleware_handled'],
            $is('Illuminate\\Cookie\\Middleware\\EncryptCookies') => ['helper', self::WEB],
            $is('Illuminate\\Session\\Middleware\\StartSession') => ['helper', self::WEB.' (reads the session, does not write it)'],
            $is('Illuminate\\Contracts\\Session\\Middleware\\AuthenticatesSessions') => ['helper', self::WEB.' (password hash check)'],
            $is($f.'VerifyCsrfToken', $f.'ValidateCsrfToken', $f.'PreventRequestForgery') => ['helper', self::WEB.' (CSRF; Api() and .web_api() skip it)'],
            $is($f.'PreventRequestsDuringMaintenance') => ['helper', 'Web()/Api() or .web()/.web_api() (maintenance mode)'],
            $is('Illuminate\\View\\Middleware\\ShareErrorsFromSession', 'Illuminate\\Cookie\\Middleware\\AddQueuedCookiesToResponse', $f.'InvokeDeferredCallbacks') => ['not needed', 'only serves PHP code'],
            $is('Illuminate\\Routing\\Middleware\\SubstituteBindings') => self::bindsModels($route)
                ? ['NOT COVERED', 'route model binding: look the model up (and 404) in the lane']
                : ['not needed', 'no model is bound'],
            $is('Illuminate\\Auth\\Middleware\\Authenticate') && in_array('sanctum', $params, true),
            $is($s.'CheckAbilities'), $is($s.'EnsureFrontendRequestsAreStateful') => ['helper', 'Sanctum() / .sanctum()'],
            $is('Illuminate\\Auth\\Middleware\\Authenticate') && ! array_diff($params, ['web']) => ['helper', 'app.Auth() / Auth extractor'],
            // ThrottleRequestsWithRedis keeps its counters in another key layout
            $is('Illuminate\\Routing\\Middleware\\ThrottleRequestsWithRedis') => ['NOT COVERED', 'lanes and proxy cannot share its counter'],
            $is('Illuminate\\Routing\\Middleware\\ThrottleRequests') => self::proxyLimits($limit, $params)
                ? ['proxy', 'laneshift-proxy applies the route map rate_limit']
                : ['helper', 'app.Throttle() / .throttle(), or add a matching rate_limit to the map'],
            $is('Illuminate\\Routing\\Middleware\\ValidateSignature') => ['helper', 'raw library: Signed.Middleware (Go), Signed::verify (Rust)'],
            $is('Illuminate\\Http\\Middleware\\TrustProxies') => ['proxy', 'laneshift-proxy sets the forwarded headers'],
            default => ['NOT COVERED', ''],
        };

        return ['name' => $middleware, 'status' => $status, 'how' => $how];
    }

    /** The proxy shares Laravel's counter only when name, or max and window, match the throttle. */
    private static function proxyLimits(?array $limit, array $params): bool
    {
        if (! $limit) {
            return false;
        }
        if ($params && ! is_numeric($params[0])) {
            return ($limit['name'] ?? '') === $params[0];
        }

        return empty($limit['name']) && $limit['max'] === (int) ($params[0] ?? 60) && $limit['window'] === 60 * (int) ($params[1] ?? 1);
    }

    private static function bindsModels(?Route $route): bool
    {
        if (! $route) {
            return false;
        }
        try {
            // type-hinted models and enums, plus Route::model() / Route::bind() by name
            return $route->signatureParameters(['subClass' => UrlRoutable::class]) !== []
                || $route->signatureParameters(['backedEnum' => true]) !== []
                || array_filter($route->parameterNames(), fn ($name) => app('router')->getBindingCallback($name) !== null) !== [];
        } catch (\Throwable) {
            return true; // cannot tell
        }
    }
}
