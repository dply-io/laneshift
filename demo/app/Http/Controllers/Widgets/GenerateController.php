<?php

namespace App\Http\Controllers\Widgets;

use Illuminate\Cache\ArrayStore;
use Illuminate\Cache\Repository;
use Illuminate\Foundation\Http\MaintenanceModeBypassCookie;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Process;
use Illuminate\Validation\Rule;
use Laneshift\Compose\Generator as Compose;
use Laneshift\Contracts\Differ;
use Laneshift\Contracts\Generator as Contracts;
use Laneshift\Contracts\Reader;
use Laneshift\Flags;
use Laneshift\Maintenance;
use Laneshift\Proxy\Generator as Proxy;
use Laneshift\RouteMap;

/**
 * The docs' generator widgets, answered by the package's own generators. Read-only: nothing is written into the app,
 * every input is validated or picked from a whitelist, and no submitted PHP is ever loaded.
 */
class GenerateController
{
    private const URLS = ['rust' => 'http://127.0.0.1:7001', 'go' => 'http://127.0.0.1:7002'];

    private const PATH = 'regex:#^[/*][A-Za-z0-9_\-./*{}:~%]*$#';

    private const METHODS = ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE', 'OPTIONS'];

    /** Edits to the demo's real FindInvoice contract: [search, replace]. */
    private const EDITS = [
        'pristine' => null,
        'remove' => ["    public string \$number;\n", ''],
        'rename' => ['public int $total_cents;', 'public int $total;'],
        'type' => ['public int $total_cents;', 'public string $total_cents;'],
        'req' => ["example: 1)]\n    public int \$id;\n", "example: 1)]\n    public int \$id;\n\n    public string \$tenant;\n"],
        'opt' => ["    public int \$total_cents;\n", "    public int \$total_cents;\n\n    public ?string \$currency;\n"],
        'status' => ["404, 'invoice.not_found'", "410, 'invoice.not_found'"],
    ];

    /** `laneshift:compose --stdout` for the chosen lanes. */
    public function compose(Request $r): JsonResponse
    {
        $v = $r->validate([
            'listen' => ['required', 'string', 'max:40', 'regex:/^[0-9a-z.\-]*:\d{1,5}$/D'],
            'local' => ['required', 'boolean'],
            'lanes' => ['present', 'array'],
            'lanes.*.port' => ['required', 'integer', 'between:1,65535'],
            'lanes.*.bin' => ['nullable', 'string', 'regex:/^[A-Za-z0-9_-]{1,40}$/D'],
        ]);
        $lanes = $urls = [];
        foreach (array_intersect_key($v['lanes'], self::URLS) as $kind => $l) {
            $lanes[$kind] = ['dir' => "lanes/$kind", 'bin' => $kind === 'rust' ? ($l['bin'] ?? 'reports') : null];
            $urls[$kind] = ['url' => 'http://127.0.0.1:'.(int) $l['port']];
        }

        return response()->json(['lane' => 'php', 'files' => Compose::generate(new RouteMap(['lanes' => $urls]), $lanes, (bool) $v['local'], $v['listen'])]);
    }

    /** `laneshift:proxy` for every target plus `laneshift:export-config`, for the posted rules; `test` also asks RouteMap::match(). */
    public function proxy(Request $r): JsonResponse
    {
        $v = $r->validate([
            'listen' => ['required', 'string', 'max:40', 'regex:/^[0-9a-z.\-]*:\d{1,5}$/D'],
            'routes' => ['present', 'array', 'max:20'],
            'routes.*.path' => ['required', 'string', 'max:80', self::PATH],
            'routes.*.lane' => ['required', Rule::in(array_keys(self::URLS))],
            'routes.*.methods' => ['nullable', 'array', 'max:7'],
            'routes.*.methods.*' => [Rule::in(self::METHODS)],
            'routes.*.shadow' => ['boolean'],
            'test' => ['nullable', 'array'],
            'test.path' => ['required_with:test', 'string', 'max:200'],
            'test.method' => ['required_with:test', Rule::in(self::METHODS)],
        ]);
        $routes = array_map(fn ($x) => array_filter(
            ['path' => $x['path'], 'lane' => $x['lane'], 'methods' => $x['methods'] ?? null, 'shadow' => $x['shadow'] ?? false],
        ), array_values($v['routes']));
        $map = new RouteMap([
            'lanes' => array_map(fn ($u) => ['url' => $u], array_intersect_key(self::URLS, array_flip(array_column($routes, 'lane')))),
            'routes' => $routes,
            'shadow' => ['sample' => 0.1, 'report' => 'storage/laneshift/shadow.jsonl'],
            'php' => ['url' => 'http://127.0.0.1:8000'],
        ]);
        abort_if((bool) $map->validate(), 422, implode('; ', $map->validate()));

        $out = ['lane' => 'php', 'config' => $map->exportJson()];
        foreach (array_keys(Proxy::FILES) as $target) {
            $out[$target] = Proxy::generate($target, $map, $v['listen']);
        }
        if (isset($v['test'])) {
            $hit = $map->match($v['test']['path'], $v['test']['method']);
            $out['match'] = ['rule' => $hit ? array_search($hit, $map->routes(), true) : -1, 'lane' => $map->laneFor($v['test']['path'], $v['test']['method'])];
        }

        return response()->json($out);
    }

    /**
     * `laneshift:contracts:generate` and `:diff` over a copy of the demo's billing contracts with one whitelisted edit.
     * The copy gets its own namespace, because the originals are already loaded by the time a request arrives.
     */
    public function contracts(Request $r): JsonResponse
    {
        $edit = (string) $r->query('edit', 'pristine');
        abort_unless(array_key_exists($edit, self::EDITS), 422, 'unknown edit');

        $ns = 'LaneshiftPlayground\\'.ucfirst($edit);
        $dir = storage_path("framework/cache/laneshift-contracts/$edit");
        @mkdir($dir, 0775, true);
        $shown = '';
        foreach (glob(app_path('Contracts/Billing/*.php')) as $file) {
            $src = (string) file_get_contents($file);
            if (basename($file) === 'FindInvoice.php') {
                if (self::EDITS[$edit]) {
                    $src = str_replace(self::EDITS[$edit][0], self::EDITS[$edit][1], $src, $n);
                    abort_unless($n > 0, 500, 'the demo description no longer has the line this edit changes');
                }
                $shown = $src;
            }
            $copy = str_replace('App\\Contracts\\Billing', $ns, $src);
            $to = $dir.'/'.basename($file);
            if (! is_file($to) || file_get_contents($to) !== $copy) {
                file_put_contents("$to.tmp", $copy);
                rename("$to.tmp", $to);
            }
        }

        $config = (array) config('laneshift');
        $config['contracts']['paths'] = [$dir];
        $model = Reader::read($config);
        $files = Contracts::files($model, $config);
        $old = json_decode((string) file_get_contents($config['contracts']['out'].'/openapi.json'), true);
        $new = $files[rtrim($config['contracts']['out'], '/').'/openapi.json'];
        $findings = Differ::diff($old, json_decode($new, true));

        return response()->json([
            'lane' => 'php', 'php' => $shown, 'schema' => $new,
            'rust' => $files[$config['contracts']['rust']], 'go' => $files[$config['contracts']['go']],
            'findings' => $findings, 'breaking' => Differ::breaking($findings),
        ]);
    }

    /** Laneshift\Flags over a throwaway in-memory cache: the real evaluation, nothing stored. */
    public function flags(Request $r): JsonResponse
    {
        $v = $r->validate([
            'name' => ['required', 'string', 'max:60'], 'lane' => ['required', Rule::in(['php', 'rust', 'go'])],
            'flag.enabled' => ['required', 'boolean'], 'flag.percentage' => ['required', 'integer', 'between:0,100'],
            'flag.users' => ['present', 'array', 'max:50'], 'flag.users.*' => ['string', 'max:40'],
            'flag.lanes' => ['present', 'array', 'max:3'], 'flag.lanes.*' => [Rule::in(['php', 'rust', 'go'])],
            'ids' => ['required', 'array', 'max:200'], 'ids.*' => ['string', 'max:20'],
        ]);
        $flags = new Flags(new Repository(new ArrayStore));
        $flags->set($v['name'], $v['flag']);

        return response()->json([
            'lane' => 'php',
            'on' => array_map(fn ($id) => $flags->enabled($v['name'], $id, $v['lane']), $v['ids']),
            'guest' => $flags->enabled($v['name'], null, $v['lane']),
        ]);
    }

    /** `php artisan down` behaviour for a what-if payload: Laravel's bypass cookie, then Laneshift\Maintenance::decide(). */
    public function maintenance(Request $r): JsonResponse
    {
        $v = $r->validate([
            'path' => ['required', 'string', 'max:200'], 'cookie' => ['required', Rule::in(['none', 'valid', 'tampered'])],
            'unreadable' => ['boolean'], 'payload' => ['nullable', 'array'],
            'payload.except' => ['array', 'max:20'], 'payload.except.*' => ['string', 'max:80'],
            'payload.secret' => ['nullable', 'string', 'max:80'], 'payload.redirect' => ['nullable', 'string', 'max:200'],
            'payload.retry' => ['nullable', 'integer'], 'payload.refresh' => ['nullable', 'integer'],
            'payload.status' => ['nullable', 'integer', 'between:100,599'], 'payload.template' => ['nullable', 'string', 'max:80'],
        ]);
        $payload = $v['payload'] ?? null;
        $secret = (string) ($payload['secret'] ?? '');
        $cookie = $v['cookie'] !== 'none' && $secret !== ''
            ? MaintenanceModeBypassCookie::create($v['cookie'] === 'valid' ? $secret : $secret.'x')->getValue() : null;
        $path = strtok($v['path'], '?') ?: '/';
        $out = ['lane' => 'php', 'cookie' => $cookie ? substr($cookie, 0, 40).'…' : ''];
        $pass = fn (string $why) => response()->json($out + ['pass' => true, 'why' => $why]);

        if ($payload === null) {
            return $pass('not down (no down file)');
        }
        if ($path === Maintenance::HEALTH) {
            return $pass('health path always passes');
        }
        if ($v['unreadable'] ?? false) {
            return response()->json($out + ['pass' => false, 'status' => 503, 'headers' => (object) [], 'why' => 'payload unreadable: fails closed']);
        }
        if (! Maintenance::decide($path, ['except' => $payload['except'] ?? []])) {
            return $pass('an except pattern matches');
        }
        if ($secret !== '' && trim($path, '/') === $secret) {
            $c = MaintenanceModeBypassCookie::create($secret);

            return response()->json($out + ['pass' => false, 'status' => 302, 'headers' => ['Location' => '/'], 'setCookie' => $c->getName().'='.$c->getValue(), 'why' => 'secret path: set bypass cookie (12 h), redirect to /']);
        }
        if ($cookie && MaintenanceModeBypassCookie::isValid($cookie, $secret)) {
            return $pass('valid laravel_maintenance cookie');
        }
        $d = Maintenance::decide($path, $payload);
        if (! $d) {
            return $pass('the redirect target itself');
        }
        $why = $d['status'] === 302 ? 'redirect from payload' : (empty($payload['template']) ? 'down: '.$d['status'] : 'template rendered');

        return response()->json($out + ['pass' => false, 'status' => $d['status'], 'headers' => (object) $d['headers'], 'why' => $why]);
    }

    /** `laneshift:make:lane --dry-run`, the real command: it validates the arguments itself and writes nothing. */
    public function makeLane(Request $r): JsonResponse
    {
        $v = $r->validate(['kind' => ['required', 'string', 'max:10'], 'name' => ['required', 'string', 'max:30'], 'route' => ['required', 'string', 'max:60']]);
        $run = Process::path(base_path())->timeout(30)->run([
            PHP_BINARY, 'artisan', 'laneshift:make:lane', '--dry-run', '--no-ansi', "--route={$v['route']}", '--', $v['kind'], $v['name'],
        ]);

        return response()->json(['lane' => 'php', 'exit' => $run->exitCode(), 'output' => $run->output().$run->errorOutput()]);
    }
}
