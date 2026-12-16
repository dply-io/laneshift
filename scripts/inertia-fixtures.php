<?php
/**
 * Generates tests/Fixtures/inertia/<case>.json by running scripts/inertia-fixtures/cases.json
 * through the REAL inertia-laravel installed in demo/vendor. Usage: php scripts/inertia-fixtures.php
 */
$root = dirname(__DIR__);
foreach (['APP_ENV' => 'testing', 'APP_KEY' => 'base64:'.base64_encode(str_repeat('k', 32)), 'SESSION_DRIVER' => 'array',
    'CACHE_STORE' => 'array', 'DB_CONNECTION' => 'sqlite', 'DB_DATABASE' => ':memory:', 'QUEUE_CONNECTION' => 'sync'] as $k => $v) {
    $_ENV[$k] = $_SERVER[$k] = $v;
    putenv("$k=$v");
}
require $root.'/demo/vendor/autoload.php';

use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Route;
use Illuminate\Support\Facades\View;
use Illuminate\Support\MessageBag;
use Illuminate\Support\ViewErrorBag;
use Inertia\Inertia;

$app = require $root.'/demo/bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();
config(['inertia.ssr.enabled' => false, 'app.url' => 'http://localhost']);
View::addLocation(__DIR__.'/inertia-fixtures');

/** Spec -> real Inertia prop (see cases.json). */
function prop(mixed $s): mixed
{
    if (! is_array($s) || ! isset($s['$'])) {
        return $s;
    }
    $v = $s['value'] ?? null;
    $p = match ($s['$']) {
        'lazy' => fn () => $v,
        'optional' => Inertia::optional(fn () => $v),
        'defer' => Inertia::defer(fn () => $v, $s['group'] ?? 'default'),
        'always' => Inertia::always($v),
        'once' => Inertia::once(fn () => $v),
        'merge' => Inertia::merge($v),
        'object' => array_map('prop', $s['props']),
        'scroll' => Inertia::scroll(fn () => $v, $s['wrapper'] ?? 'data', new \Inertia\ScrollMetadata(
            $s['scroll']['page'], $s['scroll']['prev'] ?? null, $s['scroll']['next'] ?? null, $s['scroll']['current'] ?? null)),
        'live' => Inertia::live(fn () => $v),
        // `throws` makes the closure fail; `rescue` turns that into `rescuedProps`
        'rescue' => Inertia::defer(fn () => ($s['throws'] ?? false) ? throw new RuntimeException('boom') : $v, $s['group'] ?? 'default', true),
    };
    foreach ($s['live'] ?? [] as $l) {
        $channel = match ($l['type'] ?? 'public') {
            'private' => new \Illuminate\Broadcasting\PrivateChannel($l['channel']),
            'presence' => new \Illuminate\Broadcasting\PresenceChannel($l['channel']),
            'encrypted-private' => new \Illuminate\Broadcasting\EncryptedPrivateChannel($l['channel']),
            default => new \Illuminate\Broadcasting\Channel($l['channel']),
        };
        $p->live($l['on'], $channel, $l['throttle'] ?? null);
    }
    if ($s['$'] === 'scroll' && isset($s['defer'])) {
        $p->defer($s['defer']);
    }
    if ($s['$'] === 'once' && isset($s['as'])) {
        $p->as($s['as']);
    }
    if ($s['$'] === 'merge') {
        if ($s['deep'] ?? false) { $p->deepMerge(); }
        if ($s['prepend'] ?? false) { $p->prepend(); }
        foreach ($s['append'] ?? [] as $a) { is_array($a) ? $p->append($a[0], $a[1]) : $p->append($a); }
        foreach ($s['prepend_paths'] ?? [] as $a) { $p->prepend($a); }
        if (isset($s['match_on'])) { $p->matchOn($s['match_on']); }
    }
    if ($s['$'] !== 'merge' && isset($s['merge'])) {
        $p->merge();
    }
    // merge specs may also carry "prepend": ["meta"] as a path list
    if ($s['$'] === 'merge' && is_array($s['prepend'] ?? null)) {
        foreach ($s['prepend'] as $a) { $p->prepend($a); }
    }
    return $p;
}

final class Fx extends \Inertia\Middleware
{
    public static array $case = [];

    public function version(Request $request)
    {
        return self::$case['version'] ?? null;
    }

    public function share(Request $request)
    {
        $shared = array_map('prop', self::$case['shared'] ?? []);

        return array_merge(parent::share($request), $shared);
    }
}

final class Preload
{
    public static array $session = [];

    public function handle(Request $request, Closure $next)
    {
        $s = self::$session;
        if (isset($s['errors'])) {
            $bag = new ViewErrorBag;
            foreach ($s['errors'] as $name => $msgs) {
                $bag->put($name, new MessageBag($msgs));
            }
            $request->session()->put('errors', $bag);
        }
        if (isset($s['old'])) {
            $request->session()->put('_old_input', $s['old']);
        }
        if (isset($s['flash'])) {
            Inertia::flash($s['flash']);
        }
        if ($s['clear_history'] ?? false) {
            Inertia::clearHistory();
        }

        return $next($request);
    }
}

Route::middleware(['web', Preload::class, Fx::class])->any('{any?}', function (Request $request) {
    $c = Fx::$case;
    if ($r = $c['respond'] ?? null) {
        if (isset($r['redirect'])) { return redirect($r['redirect']); }
        if (isset($r['location'])) { return Inertia::location($r['location']); }
        return response('', 200);
    }
    Inertia::encryptHistory($c['encrypt_history'] ?? false);

    return Inertia::render($c['component'], array_map('prop', $c['props']));
})->where('any', '.*')->name('fx');

$out = $root.'/tests/Fixtures/inertia';
@mkdir($out, 0777, true);
$keep = ['content-type', 'x-inertia', 'vary', 'x-inertia-location', 'x-inertia-version', 'x-inertia-redirect', 'location'];
foreach (json_decode(file_get_contents(__DIR__.'/inertia-fixtures/cases.json'), true) as $case) {
    $app["session"]->forgetDrivers();
    $app->forgetScopedInstances();
    $app->forgetInstance(\Inertia\Ssr\SsrState::class);
    $app->forgetInstance(\Illuminate\Http\Client\Factory::class);
    Facade::clearResolvedInstance(\Illuminate\Http\Client\Factory::class);
    $cfg = $case['config'] ?? [];
    config([
        'inertia.preserve_big_integers' => $cfg['preserve_big_integers'] ?? false,
        'inertia.store_previous_url' => $cfg['store_previous_url'] ?? false,
        'inertia.ssr.enabled' => isset($case['ssr']),
        'inertia.ssr.ensure_bundle_exists' => false,
    ]);
    if ($ssr = $case['ssr'] ?? null) {
        Http::fake(['*' => Http::response($ssr['reply'] ?? '', $ssr['status'] ?? 200)]);
    }
    Inertia::flushShared();
    Fx::$case = $case;
    Preload::$session = $case['request']['session'] ?? [];
    $rq = $case['request'];
    $req = Request::create($rq['uri'], $rq['method']);
    foreach ($rq['headers'] ?? [] as $k => $v) { $req->headers->set($k, $v); }
    $res = $app->make(Kernel::class)->handle($req);
    $headers = [];
    foreach ($res->headers->allPreserveCase() as $k => $v) {
        if (in_array(strtolower($k), $keep, true)) { $headers[strtolower($k)] = implode(', ', $v); }
    }
    ksort($headers);
    if ($cfg['store_previous_url'] ?? false) {
        $case['previous'] = $app['session']->driver()->get('_previous');
    }
    if (isset($case['ssr'])) {
        $sent = Http::recorded()[0][0];
        $case['ssr']['url'] = $sent->url();
        $case['ssr']['sent'] = $sent->body();
    }
    $case['response'] = ['status' => $res->getStatusCode(), 'headers' => $headers, 'body' => $res->getContent()];
    file_put_contents("$out/{$case['name']}.json", json_encode($case, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
    echo str_pad($case['name'], 34), $res->getStatusCode(), "\n";
    $app->make(Kernel::class)->terminate($req, $res);
}
