<?php

namespace Laneshift\Commands;

use Closure;
use Illuminate\Console\Command;
use Illuminate\Http\Request;
use Illuminate\Routing\Route;
use Laneshift\Attributes\Routes;
use Laneshift\AuthPins;
use Laneshift\Canary;
use Laneshift\Fallback;
use Laneshift\Livewire;
use Laneshift\Maintenance;
use Laneshift\RouteMap;
use Laneshift\Shadow\Report;
use Laneshift\Top;
use PhpToken;
use ReflectionClass;
use ReflectionFunction;
use ReflectionMethod;
use Symfony\Component\Finder\Finder;

/**
 * Which PHP code is dead because its route moved to a lane, and which is not safe to delete yet. Read-only.
 * Every doubt is KEEP or UNKNOWN: a wrong SAFE is the one answer that hurts.
 */
class RetireCommand extends Command
{
    protected $signature = 'laneshift:retire
        {--lane= : Only routes that lane serves}
        {--only= : safe, keep or unknown}
        {--no-live : Do not ask the proxy for its stats (the shadow report file is still read)}
        {--url= : Stats URL (default http://<laneshift.proxy.listen>/__laneshift/stats)}
        {--min-requests=100 : Clean shadow comparisons needed before a route is SAFE}
        {--accept-failover : You accept that fallback_failover will have no PHP code to retry a failed request on}
        {--json : Machine-readable output}';

    protected $description = 'List the PHP code that routes moved to a lane no longer need, and what is not safe to delete (read-only)';

    private const WARNING = 'Read-only: nothing was changed or deleted. The reference scan is best-effort (it cannot see dynamic calls, JavaScript or other apps): read the code and run your tests before you delete anything.';

    /** @var array<string,string> PHP files of the app, comments blanked out, keyed by absolute path */
    private array $sources = [];

    private array $report = [];

    private ?array $stats = null;

    private array $pins = [];

    private RouteMap $map;

    private string $fallback;

    public function handle(RouteMap $map): int
    {
        $map->assertValid();
        $only = strtolower((string) $this->option('only'));
        $lane = (string) $this->option('lane');
        if ($only !== '' && ! in_array($only, ['safe', 'keep', 'unknown'], true)) {
            return $this->bad('--only must be safe, keep or unknown');
        }
        if ($lane !== '' && ! isset($map->lanes()[$lane])) {
            return $this->bad("--lane: '$lane' is not a configured lane");
        }
        if (! ctype_digit((string) $this->option('min-requests')) || (int) $this->option('min-requests') < 1) {
            return $this->bad('--min-requests must be 1 or more');
        }

        $router = MiddlewareCommand::router();
        $this->stats = null; // the instance is reused by Artisan::call
        $this->map = $map;
        $this->fallback = (new Fallback)->effective($map);
        $this->pins = [...AuthPins::pins(), ...Livewire::pins(), ...Routes::pins()];
        $this->report = Report::entries((string) config('laneshift.shadow.report'));
        $note = $this->loadStats();
        $this->sources = self::read([app_path(), base_path('routes'), resource_path('views'), database_path(), config_path(), base_path('bootstrap/app.php')]);

        $all = [];
        $met = [];
        foreach ($router->getRoutes()->getRoutes() as $route) {
            if (ltrim($route->uri(), '/') === ltrim(Maintenance::HEALTH, '/')) {
                continue;
            }
            $all[] = $this->inspect($route, $met);
        }
        $rows = $this->shared($all);
        $rows = array_values(array_filter($rows, fn ($r) => $r['candidate'] && ($lane === '' || in_array($lane, $r['lanes'], true))));
        foreach ($rows as &$r) {
            $r['verdict'] = $r['keep'] ? 'KEEP' : ($r['unknown'] ? 'UNKNOWN' : 'SAFE');
        }
        unset($r);

        $totals = array_merge(['safe' => 0, 'keep' => 0, 'unknown' => 0], array_count_values(array_map(fn ($r) => strtolower($r['verdict']), $rows)));
        $dead = $this->dead($rows);
        $rows = array_values(array_filter($rows, fn ($r) => $only === '' || strtolower($r['verdict']) === $only));
        $unrouted = [];
        foreach ($map->routes() as $i => $r) {
            if (! isset($met[$i]) && ($r['lane'] !== 'php' || isset($r['canary'])) && ($lane === '' || in_array($lane, [$r['lane'], $r['canary']['lane'] ?? null], true))) {
                $unrouted[] = $r['path'];
            }
        }

        $this->option('json')
            ? $this->line(json_encode([
                'read_only' => true,
                'warning' => self::WARNING,
                'live' => $note,
                'totals' => $totals,
                'routes' => array_map(fn ($r) => $this->json($r), $rows),
                'dead' => $only === '' || $only === 'safe' ? $dead : [],
                'rules_without_php_route' => $unrouted,
            ], JSON_UNESCAPED_SLASHES | JSON_PRETTY_PRINT))
            : $this->text($rows, $totals, $only === '' || $only === 'safe' ? $dead : [], $unrouted, $note);

        return self::SUCCESS;
    }

    private function bad(string $message): int
    {
        $this->error($message);

        return self::FAILURE;
    }

    private function loadStats(): string
    {
        if ($this->option('no-live')) {
            return 'proxy stats skipped (--no-live)';
        }
        $listen = config('laneshift.proxy.listen', '127.0.0.1:8080');
        $url = $this->option('url') ?: 'http://'.(str_starts_with($listen, ':') ? '127.0.0.1' : '').$listen.'/__laneshift/stats';
        try {
            $this->stats = Top::fetch($url, config('laneshift.console.token'));

            return "proxy stats read from $url";
        } catch (\Throwable $e) {
            return "no proxy stats from $url (".strtok($e->getMessage(), "\n").')';
        }
    }

    /** One Laravel route: who serves it, what code it is, and every reason not to delete that code. */
    private function inspect(Route $route, array &$met): array
    {
        $methods = array_values(array_diff($route->methods(), ['HEAD']));
        $row = ['route' => $route, 'methods' => $methods, 'uri' => '/'.ltrim($route->uri(), '/'), 'name' => $route->getName(),
            'lanes' => [], 'candidate' => false, 'keep' => [], 'unknown' => [], 'evidence' => null, ...$this->code($route)];
        $php = [];
        $rules = $this->map->routes();

        foreach ($methods as $method) {
            foreach (Routes::globs($route->uri()) as $glob) {
                $sample = str_replace('*', '1', $glob);
                if (MiddlewareCommand::pinned($sample, $method, $this->pins) || $this->pinOverlaps($glob, $method)) {
                    $row['keep']['pin'] = ['pinned to PHP (auth, Livewire, #[PinnedToPhp] or laneshift.pins)', 'Keep it: PHP serves it whatever the map says.'];
                }
                $covered = false;
                foreach ($rules as $i => $r) {
                    if (! empty($r['methods']) && ! in_array($method, RouteMap::withHead($r['methods']), true)) {
                        continue;
                    }
                    $covered = (bool) preg_match(RouteMap::regex($r['path']), str_replace('*', "\0", $glob));
                    if (! $covered && ! self::meet($r['path'], $glob)) {
                        continue;
                    }
                    $met[$i] = true;
                    $this->rule($row, $php, $method, $r);
                    if ($covered) {
                        break;
                    }
                }
                if (! $covered) {
                    if ($this->fallback === 'php') {
                        $php[$method] = 'no rule';
                    } else {
                        $this->viaFallback($row, $method);
                    }
                }
            }
        }

        $row['lanes'] = array_keys($row['lanes']);
        $row['candidate'] = $row['lanes'] !== [];
        if ($php) {
            $why = implode(', ', array_map(fn ($m, $by) => "$m ($by)", array_keys($php), $php));
            $row['keep']['php'] = ["PHP still serves some of it: $why", 'Move the rest to a lane (a rule covering every method and URL of this route).'];
        }
        if ($row['candidate']) {
            $this->references($row);
            $row['file'] && $this->evidence($row);
        }

        return $row;
    }

    private function rule(array &$row, array &$php, string $method, array $r): void
    {
        $canary = $r['canary'] ?? null;
        foreach ([$r['lane'], $canary['lane'] ?? 'php'] as $l) {
            $l !== 'php' && $row['lanes'][$l] = true;
        }
        if (($r['source']['kind'] ?? '') === 'attribute') {
            $row['keep']['attribute'] = ["its lane rule is a #[Lane] attribute in this code ({$r['source']['file']}:{$r['source']['line']})", 'Copy the rule into config/laneshift.php first; deleting the code would delete the rule.'];
        }
        if ($canary) {
            try {
                $percent = (new Canary($this->map))->effective($r).'% live';
            } catch (\Throwable) {
                $percent = $canary['percent'].'% in config, live state unreadable';
            }
            $row['keep']['canary'] = ["canary on {$r['path']}: {$canary['lane']} at $percent, PHP still takes part", 'Finish the rollout: make the lane permanent in config (`lane`) and remove `canary`.'];
        } elseif ($r['lane'] === 'php') {
            $php[$method] = "rule {$r['path']}";
        }
        if (! empty($r['shadow'])) {
            $row['keep']['shadow'] = ["shadowed against PHP ({$r['path']})", 'Once laneshift:shadow:report is clean, remove `shadow` from the rule and run laneshift:retire again.'];
        }
        $this->liveVeto($row, $r);
    }

    private function viaFallback(array &$row, string $method): void
    {
        $lane = $this->fallback;
        $row['lanes'][$lane] = true;
        if ($lane !== $this->map->fallbackLane()) {
            $row['keep']['override'] = ["served by a live fallback override ($lane); config says {$this->map->fallbackLane()}", 'Set fallback_lane in config, or add a rule for this route.'];
        }
        if (($this->map->config['fallback_failover'] ?? null) === 'php' && $method === 'GET' && ! $this->option('accept-failover')) {
            $row['keep']['failover'] = ['fallback_failover: php retries failed requests of this route on PHP', 'Add a rule for this route, or pass --accept-failover if you give the retry up.'];
        }
    }

    private function liveVeto(array &$row, array $rule): void
    {
        if ($this->stats === null) {
            return;
        }
        // the proxy lists every rule it loaded, with the methods as configured (sorted, no implied HEAD)
        $set = function (array $methods): array {
            $m = array_unique(array_map('strtoupper', $methods));
            sort($m);

            return $m;
        };
        $found = false;
        foreach ($this->stats['routes'] ?? [] as $s) {
            if (($s['route'] ?? null) !== $rule['path'] || $set($s['methods'] ?? []) !== $set($rule['methods'] ?? [])) {
                continue;
            }
            $found = ($s['lane'] ?? null) === $rule['lane'] && (empty($s['canary']) || ! empty($rule['canary']));
            if (($s['shadow_diff_rate'] ?? 0) > 0) {
                $row['keep']['live-diff'] = ["the proxy reports shadow diffs on {$rule['path']}", 'Read laneshift:shadow:report and fix the lane.'];
            }
            break; // first match wins in the proxy too
        }
        if (! $found) {
            $row['keep']['stale'] = ["the running proxy routes {$rule['path']} differently from this config, or has not loaded it", 'Run laneshift:export-config and check the proxy reloaded it.'];
        }
    }

    /** Shadow lines for exactly this route: PHP compared with the lane that serves it now. */
    private function evidence(array &$row): void
    {
        if (array_diff($row['methods'], ['GET', 'OPTIONS'])) {
            $row['unknown']['write'] = ['writes cannot be shadowed, so nothing compared them with PHP', 'Check by hand or with laneshift:contracts:test; delete only if you accept that.'];

            return;
        }
        $router = app('router');
        $clean = $dirty = 0;
        foreach ($this->report as $e) {
            if ($e['baseline'] !== 'php' || ! in_array($e['lane'], $row['lanes'], true) || $e['path'] === null) {
                continue;
            }
            try {
                if ($router->getRoutes()->match(Request::create($e['path'], $e['method'])) !== $row['route']) {
                    continue;
                }
            } catch (\Throwable) {
                continue;
            }
            if ($e['error'] !== null || ! $e['status_match'] || ! $e['body_match']) {
                $dirty++;
            } elseif ($e['compared']) {
                $clean++;
            }
        }
        $min = (int) $this->option('min-requests');
        $row['evidence'] = ['clean' => $clean, 'diffs' => $dirty, 'needed' => $min];
        if ($dirty) {
            $row['keep']['diff'] = ["$dirty of ".($clean + $dirty).' shadow comparisons differ', 'Fix the lane, delete the old shadow report file and shadow again.'];
        } elseif ($clean < $min) {
            $row['unknown']['evidence'] = ["no live evidence: run shadow first ($clean of $min clean comparisons)", "Set 'shadow' => true on its rule, send traffic, check laneshift:shadow:report, then remove `shadow`."];
        }
    }

    /** Where the route's PHP is. */
    private function code(Route $route): array
    {
        $row = ['action' => 'Closure', 'class' => null, 'method' => null, 'file' => null, 'start' => null, 'end' => null, 'middleware' => []];
        $uses = $route->getAction('uses');
        try {
            foreach (app('router')->gatherRouteMiddleware($route) as $m) {
                $class = is_string($m) ? explode(':', $m)[0] : null;
                if ($class && class_exists($class) && self::inApp($file = (new ReflectionClass($class))->getFileName())) {
                    $row['middleware'][$class] = Routes::rel($file);
                }
            }
        } catch (\Throwable) {
            // an alias with no class behind it
        }
        $ref = null;
        if ($uses instanceof Closure) {
            $ref = new ReflectionFunction($uses);
        } else {
            [$class, $method] = Routes::action($route);
            $row['action'] = $class === null ? 'unresolvable' : "$class@$method";
            if ($class !== null && class_exists($class) && method_exists($class, $method)) {
                $ref = new ReflectionMethod($class, $method);
                [$row['class'], $row['method']] = [$class, $method];
            }
        }
        $file = $ref?->getFileName() ? realpath($ref->getFileName()) : false;
        // vendor actions (Route::view, redirects, packages) and cached closures are not code this app can delete
        if (! $file || ! str_starts_with($file, self::real(base_path()).'/') || str_starts_with($file, self::real(base_path()).'/vendor/')) {
            $row['unknown']['code'] = ["its action is not code in this app (vendor or package code, or a cached route): {$row['action']}", 'Look at the route definition yourself.'];

            return $row;
        }

        return ['file' => $file, 'start' => $ref->getStartLine(), 'end' => $ref->getEndLine()] + $row;
    }

    /** Callers that would break: the method called from elsewhere, or the route's URL generated by name. */
    private function references(array &$row): void
    {
        $routesDir = self::real(base_path('routes')).'/';
        if ($row['class']) {
            if ($row['file'] && $row['file'] !== realpath((new ReflectionClass($row['class']))->getFileName())) {
                $row['keep']['inherited'] = [class_basename($row['class'])."::{$row['method']} is inherited or from a trait, so other classes may use it", 'Check every class that shares it before you delete it.'];
            }
            $short = preg_quote(class_basename($row['class']), '/');
            $m = preg_quote($row['method'], '/');
            foreach ($this->sources as $file => $src) {
                if ($file === $row['file']) {
                    $src = self::without($src, [[$row['start'], $row['end']]]);
                    $found = preg_match('/(\$this->|self::|static::)'.$m.'\s*\(/', $src);
                } else {
                    $found = ! str_starts_with($file, $routesDir) && preg_match('/\b'.$short.'\b/', $src)
                        && ($row['method'] === '__invoke' || preg_match('/(->|::)\s*'.$m.'\s*\(|'.$short.'::class\s*,\s*[\'"]'.$m.'[\'"]|'.$short.'@'.$m.'\b/', $src));
                }
                if ($found) {
                    $row['keep']['called'] = [class_basename($row['class'])."::{$row['method']} is also used in ".Routes::rel($file), 'Remove or change that caller first.'];
                    break;
                }
            }
        }
        if ($row['name'] !== null) {
            $re = '/(\bto_route|\broute|signedRoute)\s*\(\s*([\'"])'.preg_quote($row['name'], '/').'\2/i';
            foreach ($this->sources as $file => $src) {
                if (preg_match($re, $src)) {
                    $row['keep']['name'] = ["route('{$row['name']}') builds its URL in ".Routes::rel($file), 'Keep the route definition (and so its action), or replace that URL first.'];
                    break;
                }
            }
        }
    }

    /** A controller with routes still on PHP, or one method behind several routes, is not removable yet. */
    private function shared(array $rows): array
    {
        $onPhp = $blocked = [];
        foreach ($rows as $r) {
            if ($r['class'] && (! $r['candidate'] || isset($r['keep']['php']) || isset($r['keep']['pin']) || isset($r['keep']['canary']))) {
                $onPhp[$r['class']][] = implode('|', $r['methods']).' '.$r['uri'];
            }
        }
        foreach ($rows as &$r) {
            $others = array_diff($onPhp[$r['class'] ?? ''] ?? [], [implode('|', $r['methods']).' '.$r['uri']]);
            if ($others) {
                $r['keep']['shared'] = ['its controller also serves '.reset($others).' on PHP', 'Move that route too, or delete only this method after checking it uses nothing the other needs.'];
            }
        }
        unset($r);
        // by source location, not Class@method: inherited and trait methods, and one closure behind several URIs, are the same lines
        $at = fn (array $r) => $r['file'].':'.$r['start'];
        foreach ($rows as $r) {
            if ($r['file'] && (! $r['candidate'] || $r['keep'] || $r['unknown'])) {
                $blocked[$at($r)] = implode('|', $r['methods']).' '.$r['uri'];
            }
        }
        foreach ($rows as &$r) {
            if ($r['file'] && isset($blocked[$at($r)]) && ! $r['keep'] && ! $r['unknown']) {
                $r['keep']['method'] = ['the same code also serves '.$blocked[$at($r)], 'Clear that route first.'];
            }
        }

        return $rows;
    }

    /**
     * What nothing else would use once every SAFE method is gone.
     *
     * @return list<array{kind:string,name:string,file:string,tests:list<string>}>
     */
    private function dead(array $rows): array
    {
        $safe = array_filter($rows, fn ($r) => $r['verdict'] === 'SAFE');
        $cut = [];
        foreach ($safe as $r) {
            $cut[$r['file']][] = [$r['start'], $r['end']];
        }
        $tests = self::read([base_path('tests')]);
        $out = [];
        $unused = function (string $name, string $re, string $file, array $skip = []) use (&$cut, $tests) {
            foreach ($this->sources as $f => $src) {
                if ($f === $file || in_array($f, $skip, true)) {
                    continue;
                }
                $src = preg_replace('/^use [^;(]+;/m', '', self::without($src, $cut[$f] ?? []));
                if (preg_match($re, $src)) {
                    return null;
                }
            }

            return ['name' => $name, 'file' => Routes::rel($file), 'tests' => array_values(array_map(Routes::rel(...), array_keys(array_filter($tests, fn ($s) => preg_match($re, $s)))))];
        };
        $word = fn (string $class) => '/\b'.preg_quote(class_basename($class), '/').'\b/';

        // whole controllers first: what only they import dies with them
        $routeFiles = array_values(array_filter(array_keys($this->sources), fn ($f) => str_starts_with($f, self::real(base_path('routes')).'/')));
        foreach (array_unique(array_filter(array_column($safe, 'class'))) as $class) {
            $rc = new ReflectionClass($class);
            $own = array_filter($rc->getMethods(ReflectionMethod::IS_PUBLIC), fn ($m) => $m->getDeclaringClass()->getName() === $class && $m->getName() !== '__construct');
            $gone = array_column(array_filter($safe, fn ($r) => $r['class'] === $class), 'method');
            $file = realpath($rc->getFileName());
            if (! array_diff(array_column($own, 'name'), $gone) && $rc->getAttributes() === [] && $hit = $unused($class, $word($class), $file, $routeFiles)) {
                $out[] = ['kind' => 'controller'] + $hit;
                $cut[$file][] = [1, PHP_INT_MAX];
            }
        }

        $seen = [];
        foreach ($safe as $r) {
            $src = implode("\n", array_slice(file($r['file'], FILE_IGNORE_NEW_LINES), $r['start'] - 1, $r['end'] - $r['start'] + 1));
            foreach ([...$this->classes($src, $r['file']), ...array_keys($r['middleware'])] as $class) {
                $rc = new ReflectionClass($class);
                $file = $rc->getFileName() ? realpath($rc->getFileName()) : false;
                // a #[Contract] class is the source of routes and generated code, never dead
                if (isset($seen[$class]) || $class === $r['class'] || $rc->getAttributes() !== [] || ! self::inApp($file)) {
                    continue;
                }
                $seen[$class] = true;
                if ($hit = $unused($class, $word($class), $file)) {
                    $kind = is_subclass_of($class, \Illuminate\Foundation\Http\FormRequest::class) ? 'form request' : (isset($r['middleware'][$class]) ? 'middleware' : 'class');
                    $out[] = ['kind' => $kind] + $hit;
                }
            }
            preg_match_all('/\bview\(\s*[\'"]([\w.\-]+)[\'"]/', $src, $views);
            foreach ($views[1] as $view) {
                $file = realpath(resource_path('views/'.str_replace('.', '/', $view).'.blade.php'));
                if (! isset($seen[$view]) && $file && $hit =$unused($view, '/[\'"]'.preg_quote($view, '/').'[\'"]/', $file)) {
                    $out[] = ['kind' => 'view'] + $hit;
                }
                $seen[$view] = true;
            }
        }

        return $out;
    }

    /** @return list<class-string> app classes named in a piece of $file */
    private function classes(string $src, string $file): array
    {
        $code = (string) file_get_contents($file);
        preg_match('/\bnamespace\s+([\w\\\\]+)\s*[;{]/', $code, $ns);
        preg_match_all('/^use\s+([\w\\\\]+)(?:\s+as\s+(\w+))?;/m', $code, $uses, PREG_SET_ORDER);
        $alias = [];
        foreach ($uses as $u) {
            $alias[$u[2] ?? class_basename($u[1])] = $u[1];
        }
        $out = [];
        foreach (PhpToken::tokenize('<?php '.$src) as $t) {
            if (! $t->is([T_STRING, T_NAME_QUALIFIED, T_NAME_FULLY_QUALIFIED])) {
                continue;
            }
            $name = $t->is(T_NAME_FULLY_QUALIFIED) ? ltrim($t->text, '\\') : ($alias[$t->text] ?? (isset($ns[1]) ? $ns[1].'\\'.$t->text : $t->text));
            if (class_exists($name)) {
                $out[$name] = true;
            }
        }

        return array_keys($out);
    }

    private function json(array $r): array
    {
        return [
            'methods' => $r['methods'], 'uri' => $r['uri'], 'name' => $r['name'], 'lanes' => $r['lanes'], 'action' => $r['action'],
            'file' => $r['file'] ? Routes::rel($r['file']) : null, 'lines' => $r['file'] ? [$r['start'], $r['end']] : null,
            'middleware' => $r['middleware'], 'verdict' => $r['verdict'],
            'reasons' => array_column($this->why($r), 0), 'next' => array_column($this->why($r), 1), 'evidence' => $r['evidence'],
        ];
    }

    /** @return list<array{0:string,1:string}> reason and next step */
    private function why(array $r): array
    {
        if ($r['verdict'] !== 'SAFE') {
            return array_values($r[strtolower($r['verdict'])]);
        }

        return [[
            "only a lane serves it; {$r['evidence']['clean']} clean shadow comparisons",
            'Delete '.Routes::rel($r['file'])." lines {$r['start']}-{$r['end']} and the route's definition in routes/; keep the lane rule.",
        ]];
    }

    private function text(array $rows, array $totals, array $dead, array $unrouted, string $note): void
    {
        $this->line(ucfirst($note).'.');
        if (! $rows) {
            $this->line('No Laravel route to report: no route'.($this->option('only') || $this->option('lane') ? ' matching these filters' : ' is served by a lane').'.');
        } else {
            $this->table(['route', 'lane', 'PHP code', 'verdict', 'reason'], array_map(function ($r) {
                $why = $this->why($r);

                return [implode('|', $r['methods']).' '.$r['uri'], implode(',', $r['lanes']),
                    $r['file'] ? Routes::rel($r['file']).":{$r['start']}-{$r['end']}" : $r['action'],
                    $r['verdict'], $why[0][0].(count($why) > 1 ? ' (+'.(count($why) - 1).' more)' : '')];
            }, $rows));
        }
        $this->line("SAFE {$totals['safe']}, KEEP {$totals['keep']}, UNKNOWN {$totals['unknown']}");

        foreach (['SAFE', 'KEEP', 'UNKNOWN'] as $verdict) {
            $of = array_filter($rows, fn ($r) => $r['verdict'] === $verdict);
            if (! $of) {
                continue;
            }
            $this->line("\n<info>$verdict: next steps</info>");
            foreach ($of as $r) {
                $this->line('  '.implode('|', $r['methods']).' '.$r['uri']);
                foreach ($this->why($r) as [$reason, $next]) {
                    $this->line("    - $reason");
                    $this->line("      $next");
                }
            }
        }
        if ($dead) {
            $this->line("\n<info>Would be unused after the SAFE deletions</info> (best-effort scan)");
            foreach ($dead as $d) {
                $this->line("  {$d['kind']}: {$d['file']}".($d['tests'] ? ' (tests still use it: '.implode(', ', $d['tests']).')' : ''));
            }
        }
        if ($unrouted) {
            $this->line("\nLane rules with no PHP route behind them: ".implode(', ', $unrouted));
        }
        $this->line("\n".self::WARNING);
    }

    /** Can some path match both globs? */
    private static function meet(string $a, string $b): bool
    {
        // ponytail: backtracking, fine for a handful of `*` in a route glob
        if ($a === '' || $b === '') {
            return trim($a.$b, '*') === '';
        }
        if ($a[0] === '*') {
            return self::meet(substr($a, 1), $b) || self::meet($a, substr($b, 1));
        }
        if ($b[0] === '*') {
            return self::meet($b, $a);
        }

        return $a[0] === $b[0] && self::meet(substr($a, 1), substr($b, 1));
    }

    private function pinOverlaps(string $glob, string $method): bool
    {
        foreach ($this->pins as $pin) {
            $pin = is_array($pin) ? $pin : ['path' => $pin];
            if ((empty($pin['methods']) || in_array($method, array_map('strtoupper', $pin['methods']), true)) && self::meet($pin['path'], $glob)) {
                return true;
            }
        }

        return false;
    }

    private static function inApp(string|false $file): bool
    {
        return $file !== false && str_starts_with($file, self::real(app_path()).'/');
    }

    /** Releases are often symlinked: compare real paths only. */
    private static function real(string $path): string
    {
        return realpath($path) ?: $path;
    }

    /** @return array<string,string> */
    private static function read(array $paths): array
    {
        $paths = array_map(self::real(...), $paths);
        $files = array_values(array_filter($paths, is_file(...)));
        if ($dirs = array_values(array_filter($paths, is_dir(...)))) {
            foreach (Finder::create()->files()->in($dirs)->name('*.php')->sortByName() as $f) {
                $files[] = $f->getPathname();
            }
        }
        $out = [];
        foreach ($files as $file) {
            $src = '';
            foreach (PhpToken::tokenize((string) file_get_contents($file)) as $t) {
                $src .= $t->is([T_COMMENT, T_DOC_COMMENT]) ? str_repeat("\n", substr_count($t->text, "\n")) : $t->text;
            }
            $out[$file] = $src;
        }

        return $out;
    }

    /** $src with the given 1-based line ranges blanked. */
    private static function without(string $src, array $ranges): string
    {
        if (! $ranges) {
            return $src;
        }
        $lines = explode("\n", $src);
        foreach ($ranges as [$from, $to]) {
            for ($i = $from; $i <= min($to, count($lines)); $i++) {
                $lines[$i - 1] = '';
            }
        }

        return implode("\n", $lines);
    }
}
