<?php

namespace App\Http\Controllers;

use Illuminate\Http\Request;
use Illuminate\Support\Facades\Redis;

/**
 * Demo for the proxy's canary rollout (§21): PHP writes the same Redis hash the proxy reads.
 */
class ProxyDemoController extends Controller
{
    /** The canary lane under trial (go|rust) picks which route-map entry the page drives. */
    private const CANARY_PATHS = ['go' => '/demo/canary-live/hit', 'rust' => '/demo/canary-live/hit-rust', 'node' => '/demo/canary-live/hit-node'];

    private function canaryPath(): string
    {
        return self::CANARY_PATHS[request()->input('lane')] ?? self::CANARY_PATHS['go'];
    }

    /** `<prefix>laneshift:canary:<md5("METHODS|path")>` with sorted upper-case methods joined by ",". */
    private function canaryKey(): string
    {
        $route = collect(config('laneshift.routes'))->first(fn ($r) => ($r['path'] ?? null) === $this->canaryPath());
        $methods = array_map('strtoupper', $route['methods'] ?? ['GET']);
        sort($methods);

        return $this->prefix().'laneshift:canary:'.md5(implode(',', $methods).'|'.$this->canaryPath());
    }

    private function prefix(): string
    {
        return (string) config('laneshift.rate_limit.prefix', config('cache.prefix'));
    }

    private function redis()
    {
        return Redis::connection('cache');
    }

    public function canary()
    {
        $routes = collect(config('laneshift.routes'));
        $by = fn (string $l) => $routes->first(fn ($r) => ($r['path'] ?? null) === self::CANARY_PATHS[$l]);

        return view('demo.canary-live', [
            'canary' => $by('go')['canary'] ?? null, 'canaries' => ['go' => $by('go')['canary'] ?? null, 'rust' => $by('rust')['canary'] ?? null, 'node' => $by('node')['canary'] ?? null],
            'paths' => self::CANARY_PATHS, 'path' => self::CANARY_PATHS['go'],
        ]);
    }

    public function canaryState()
    {
        $h = $this->redis()->hgetall($this->canaryKey()) ?: [];

        return response()->json(['key' => $this->canaryKey(), 'state' => $h ?: null]);
    }

    /** Set the live percent and clear a previous rollback, exactly what an operator (or deploy script) would do. */
    public function canarySet(Request $request)
    {
        $percent = max(0, min(100, (int) $request->input('percent', 0)));
        $key = $this->canaryKey();
        $this->redis()->hmset($key, ['percent' => $percent, 'updated_at' => time()]);
        $this->redis()->hdel($key, 'rolled_back_at', 'reason');

        return $this->canaryState();
    }
}
