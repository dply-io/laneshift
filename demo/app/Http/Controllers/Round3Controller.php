<?php

namespace App\Http\Controllers;

use App\Models\Product;
use Illuminate\Http\Request;
use Laneshift\Canary;
use Laneshift\RouteMap;

/** PHP side of the round-3 demo pages: canary, response cache invalidation, console. */
class Round3Controller extends Controller
{
    /** The php-stable canary route whose canary lane is `?lane=go|rust` (the page's lane switcher; go by default). */
    private function canaryRoute(Canary $c, Request $request): ?array
    {
        $want = in_array($request->input('lane'), ['rust', 'node'], true) ? $request->input('lane') : 'go';

        return collect($c->routes())->first(fn ($r) => str_starts_with($r['path'], '/demo/canary-live/') && ($r['canary']['lane'] ?? null) === $want);
    }

    public function canary(RouteMap $map, Request $request)
    {
        // exported shell: both canary routes go in, the page's script picks one from ?lane=
        $routes = collect((new Canary($map))->routes())->filter(fn ($r) => str_starts_with($r['path'], '/demo/canary-live/'))->keyBy(fn ($r) => $r['canary']['lane']);

        return view('demo.canary', ['route' => $routes['go'] ?? null, 'routes' => $routes->map(fn ($r) => ['path' => $r['path'], 'percent' => $r['canary']['percent']])]);
    }

    public function canaryAct(Request $request, RouteMap $map, string $action)
    {
        abort_unless(in_array($action, ['set', 'promote', 'rollback'], true), 404);
        $c = new Canary($map);
        $route = $this->canaryRoute($c, $request) ?? abort(404);
        $action === 'set' ? $c->set($route, (int) $request->input('percent')) : $c->{$action}($route);

        return response()->json($this->state($c, $route));
    }

    private function state(Canary $c, array $route): array
    {
        return ['path' => $route['path'], 'config' => $route['canary'], 'live' => $c->state($route), 'effective' => $c->effective($route)];
    }

    public function rcache()
    {
        return view('demo.rcache');
    }

    /** The cached route: the proxy stores this response (config `cache`) and serves repeats without calling PHP. */
    public function catalog()
    {
        return response()->json([
            'lane' => 'php', 'generated_at' => now()->format('H:i:s.v'),
            'products' => Product::orderBy('id')->limit(4)->get()->map(fn ($p) => ['id' => $p->id, 'name' => $p->name, 'price' => (string) $p->price]),
        ])->header('X-Laneshift-Cache-Tags', 'products')->header('Cache-Control', 'public, max-age=60'); // Laravel's default is `no-cache, private`, which the proxy never stores
    }

    /** The "tiny product-update action": change a price, then drop every cached response tagged `products`. */
    public function updateProduct(Request $request)
    {
        $p = Product::findOrFail($request->input('id') ?: Product::min('id'));
        $p->update(['price' => $p->price + 1]);
        $removed = \Laneshift\Cache::forgetTag('products');

        return response()->json(['lane' => 'php', 'product' => $p->name, 'price' => (string) $p->price, 'cached_responses_removed' => $removed]);
    }

    public function console()
    {
        return view('demo.console');
    }

    /** `laneshift:top --once`, run as the artisan command would. */
    public function top(Request $request)
    {
        $url = 'http://'.config('laneshift.proxy.listen').'/__laneshift/stats';
        $out = \Illuminate\Support\Facades\Process::path(base_path())->timeout(15)->run([PHP_BINARY, 'artisan', 'laneshift:top', '--once', '--no-ansi', "--url=$url"]);

        return response()->json(['lane' => 'php', 'ok' => $out->successful(), 'output' => trim($out->output().$out->errorOutput())]);
    }
}
