<?php

namespace App\Http\Controllers;

use App\Models\LaneEvent;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\RateLimiter;

class DemoController extends Controller
{
    /** The built marketing site (site/dist), same origin, at /site/. */
    public function site(?string $path = '')
    {
        $root = realpath(base_path('../site/dist'));
        if (! $root) {
            return response('The site is not built yet. Run demo/run.sh (it builds it), or: cd site && npm ci && npm run build', 404);
        }
        $path = trim((string) $path, '/') ?: 'index.html';
        $full = realpath($root.'/'.$path);
        if (! $full || ! is_file($full) || ! str_starts_with($full, $root.DIRECTORY_SEPARATOR)) {
            abort(404);
        }
        return $this->file($full);
    }

    /** Same content types and cache policy as the Rust and Go lanes (lanes/go/pages.go). */
    private function file(string $full)
    {
        $types = ['css' => 'text/css', 'js' => 'text/javascript', 'mjs' => 'text/javascript', 'json' => 'application/json', 'svg' => 'image/svg+xml', 'html' => 'text/html; charset=UTF-8', 'woff2' => 'font/woff2', 'png' => 'image/png', 'jpg' => 'image/jpeg', 'webp' => 'image/webp', 'ico' => 'image/x-icon', 'txt' => 'text/plain; charset=UTF-8','md' => 'text/plain; charset=UTF-8', 'xml' => 'application/xml', 'map' => 'application/json'];

        return response()->file($full, [
            'Content-Type' => $types[pathinfo($full, PATHINFO_EXTENSION)] ?? 'application/octet-stream',
            'Cache-Control' => request()->is('assets/*', 'docs/assets/*') ? 'public, max-age=31536000, immutable' : 'no-cache, public',
        ]);
    }

    public function docs(?string $path = '')
    {
        $root = realpath(base_path('../docs/.vitepress/dist'));
        if (! $root) {
            return response('Docs are not built yet. Run demo/run.sh (it builds them), or: cd docs && npm ci && npm run build', 404);
        }
        $path = trim((string) $path, '/');
        foreach ([$path, $path.'.html', $path.'/index.html'] as $c) {
            $full = realpath($root.'/'.$c);
            if ($full && is_file($full) && str_starts_with($full, $root.DIRECTORY_SEPARATOR)) {
                return $this->file($full);
            }
        }

        return response('Not found in docs', 404);
    }

    public function home()
    {
        return view('demo.home');
    }

    public function routes()
    {
        return view('demo.routes', ['routes' => config('laneshift.routes')]);
    }

    /** PHP-pinned fragment of the route map page: artisan output and the file the lanes read. */
    public function routesData()
    {
        $exported = storage_path('laneshift/config.json');

        // the file also holds disk, broadcast and console secrets: show the route map only
        $routes = File::exists($exported) ? (json_decode(File::get($exported), true)['routes'] ?? null) : null;

        return view('demo.partials.routes-data', [
            'snippets' => $this->artisan('laneshift:proxy'),
            'exported' => $routes === null ? null : json_encode(['routes' => $routes], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES),
        ]);
    }

    public function search()
    {
        return view('demo.search');
    }

    public function export()
    {
        return view('demo.export');
    }

    public function session()
    {
        return view('demo.session');
    }

    public function cache()
    {
        return view('demo.cache');
    }

    public function queue()
    {
        return view('demo.queue');
    }

    public function models()
    {
        $files = [
            'Rust (lanes/rust/src/models.rs)' => base_path('lanes/rust/src/models.rs'),
            'Go (lanes/go/models/models.go)' => base_path('lanes/go/models/models.go'),
        ];
        $generated = collect($files)->map(fn ($p) => File::exists($p) ? File::get($p) : null);

        return view('demo.models', ['generated' => $generated]);
    }

    /** The report and the CLI output come from shadowData. */
    public function shadow()
    {
        return view('demo.shadow', ['path' => config('laneshift.shadow.report')]);
    }

    public function shadowData()
    {
        $path = config('laneshift.shadow.report');
        $lines = File::exists($path) ? array_slice(file($path, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES), -200) : [];
        $rows = array_values(array_filter(array_map(fn ($l) => json_decode($l, true), $lines)));
        $rows = array_reverse($rows);

        return view('demo.shadow-data', [
            'rows' => array_slice($rows, 0, 40),
            'total' => count($rows),
            'status_ok' => count(array_filter($rows, fn ($r) => $r['status_match'] ?? false)),
            'body_ok' => count(array_filter($rows, fn ($r) => ($r['body_match'] ?? null) === true)),
            'cli' => $this->artisan('laneshift:shadow:report'),
            'path' => $path,
        ]);
    }

    public function ops()
    {
        return view('demo.ops');
    }

    /** PHP-pinned fragment of the ops page: the two sections only artisan can produce. */
    public function opsData()
    {
        $suggest = $this->artisan('laneshift:suggest --json');

        return view('demo.partials.ops-data', [
            'suggest' => $suggest['available'] ? array_values(array_filter(json_decode($suggest['output'], true) ?? [], fn ($r) => isset($r['score']))) : [], // pinned routes (Livewire) have no score
            'suggest_raw' => $suggest,
            'compose' => $this->artisan('laneshift:compose --stdout'),
        ]);
    }

    public function maintenance(Request $request)
    {
        $up = ! $request->boolean('down');
        abort_unless($up || app()->isLocal() || $request->user(), 403, 'sign in to take the site down');
        $up ? Artisan::call('up') : Artisan::call('down', ['--retry' => 30]);

        return response()->json(['down' => ! $up, 'payload' => \Laneshift\Maintenance::payload()]);
    }

    public function flags(Request $request, \Laneshift\Flags $flags)
    {
        $name = $request->validate(['name' => 'required|regex:/^[a-z0-9._-]{1,40}$/'])['name'];
        $v = $request->input('value');
        if (! $request->has('value')) {
            $flags->forget($name);
        } else {
            $flags->set($name, is_numeric($v) ? ['percentage' => (int) $v] : filter_var($v, FILTER_VALIDATE_BOOL));
        }

        return response()->json($flags->all());
    }

    public function doctor()
    {
        return view('demo.doctor');
    }

    public function doctorData()
    {
        return view('demo.partials.doctor-data', ['cli' => $this->artisan('laneshift:doctor')]);
    }

    public function events(Request $request)
    {
        return response()->json(
            LaneEvent::orderByDesc('id')->limit(15)->get()->map(fn ($e) => [
                'id' => $e->id, 'origin' => $e->origin, 'ran_in' => $e->ran_in, 'kind' => $e->kind,
                'payload' => $e->payload, 'at' => $e->created_at->toDateTimeString(),
            ])
        );
    }

    /** Runs a real artisan command; reports honestly when it is missing or fails. */
    /** Runs a real `php artisan` subprocess: the package registers its commands for the console only. */
    private function artisan(string $command): array
    {
        $result = \Illuminate\Support\Facades\Process::path(base_path())->timeout(30)
            ->run([PHP_BINARY, 'artisan', ...explode(' ', $command), '--no-ansi']);
        $output = trim($result->output()."\n".$result->errorOutput());
        $missing = str_contains($output, 'Command "'.explode(' ', $command)[0].'" is not defined');

        return [
            'available' => ! $missing,
            'code' => $missing ? null : $result->exitCode(),
            'output' => $missing ? "`php artisan $command` is not registered. Is the dply-io/laneshift package installed?" : $output,
        ];
    }

    // ---- Edge: streaming, tracing, rate limit -------------------------------------------------

    public function edge()
    {
        $route = collect(config('laneshift.routes'))->first(fn ($r) => isset($r['rate_limit']));

        return view('demo.edge', [
            'limit' => $route['rate_limit'] ?? null,
            'limitPath' => $route['path'] ?? null,
            'accessLog' => $this->accessLogPath(),
        ]);
    }

    private function accessLogPath(): string
    {
        return storage_path('laneshift/access.jsonl');
    }

    /** Last access-log lines written by laneshift-proxy, newest first; ?trace=<id> filters. */
    public function edgeLog(Request $request)
    {
        $path = $this->accessLogPath();
        if (! File::exists($path)) {
            return response()->json(['available' => false, 'path' => $path, 'rows' => []]);
        }
        $lines = array_slice(file($path, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES), -400);
        $rows = array_values(array_filter(array_map(fn ($l) => json_decode($l, true), $lines)));
        if ($t = $request->query('trace')) {
            $rows = array_values(array_filter($rows, fn ($r) => ($r['trace_id'] ?? null) === $t));
        }
        // the page's own polling is noise
        $rows = array_values(array_filter($rows, fn ($r) => ! str_starts_with($r['path'] ?? '', '/demo/edge')));

        // the log is every visitor's: only the fields the pages show, never remote, user_agent or query
        $shown = array_flip(['ts', 'request_id', 'trace_id', 'span_id', 'parent_span_id', 'method', 'path', 'status', 'duration_ms', 'lane', 'kind']);
        $rows = array_map(fn ($r) => array_intersect_key($r, $shown), array_slice(array_reverse($rows), 0, 25));

        return response()->json(['available' => true, 'path' => $path, 'rows' => $rows]);
    }

    /** Laravel's throttle key for a guest: sha1(domain|ip). The proxy computes the same key. */
    private function limiterKey(Request $request): array
    {
        $ip = trim(explode(',', (string) $request->header('X-Forwarded-For'))[0]) ?: $request->server('REMOTE_ADDR');

        return [sha1('|'.$ip), $ip];
    }

    /** What PHP's own RateLimiter sees in the counter the proxy increments. */
    public function edgeLimiter(Request $request)
    {
        [$key, $ip] = $this->limiterKey($request);

        return response()->json(['ip' => $ip, 'key' => config('cache.prefix').$key, 'attempts' => RateLimiter::attempts($key),
            'available_in' => RateLimiter::attempts($key) > 0 ? RateLimiter::availableIn($key) : 0]);
    }

    public function edgeLimiterHit(Request $request)
    {
        [$key] = $this->limiterKey($request);
        RateLimiter::hit($key, (int) (collect(config('laneshift.routes'))->first(fn ($r) => isset($r['rate_limit']))['rate_limit']['window'] ?? 20));

        return $this->edgeLimiter($request);
    }

    public function edgeLimiterClear(Request $request)
    {
        [$key] = $this->limiterKey($request);
        RateLimiter::clear($key);

        return $this->edgeLimiter($request);
    }

    // ---- Bench ---------------------------------------------------------------------------------

    public function bench()
    {
        return view('demo.bench');
    }

    /** The harness output, read per request. */
    public function benchResults()
    {
        $path = base_path('../docs/bench/results.json');
        abort_unless(File::exists($path), 404);

        return response()->file($path, ['Content-Type' => 'application/json']);
    }
}
