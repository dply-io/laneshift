<?php

namespace App\Http\Controllers;

use App\Jobs\RecordLaneEvent;
use App\Models\Product;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** PHP implementation of the lane API every lane serves, so pages can compare lanes. */
class LaneController extends Controller
{
    public function session(Request $request)
    {
        return response()->json([
            'lane' => 'php',
            'session_id' => $request->session()->getId(),
            'user_id' => $request->user()?->id,
            'authenticated' => $request->user() !== null,
            'csrf_token' => $request->session()->token(),
            'cart' => $request->session()->get('cart', (object) []),
        ]);
    }

    /** CSRF is enforced by Laravel's own middleware before this runs. */
    public function csrf()
    {
        return response()->json(['lane' => 'php', 'csrf' => 'valid']);
    }

    public function cacheGet(Request $request)
    {
        $key = 'demo:'.$request->query('key', 'greeting');
        $v = Cache::get($key);

        return response()->json(['lane' => 'php', 'key' => $key, 'found' => $v !== null, 'value' => $v]);
    }

    public function cachePut(Request $request)
    {
        $key = 'demo:'.$request->input('key', 'greeting');
        Cache::put($key, (string) $request->input('value', ''), 300);

        return response()->json(['lane' => 'php', 'key' => $key, 'stored' => true]);
    }

    public function cacheForget(Request $request)
    {
        Cache::forget('demo:'.$request->input('key', 'remember'));

        return response()->json(['lane' => 'php', 'forgotten' => true]);
    }

    /** Whoever misses first computes (slowly) and stores; the other lanes then hit. */
    public function cacheRemember()
    {
        $computed = false;
        $v = Cache::remember('demo:remember', 20, function () use (&$computed) {
            $computed = true;
            usleep(400_000);

            return json_encode(['computed_by' => 'php', 'at' => now()->toIso8601String()]);
        });

        return response()->json(['lane' => 'php', 'hit' => ! $computed, 'value' => json_decode($v, true), 'ttl_s' => 20]);
    }

    public function lock(Request $request)
    {
        $hold = min((int) $request->input('hold_ms', 0), 8000);
        $lock = Cache::lock('demo-lock', 10);
        if (! $lock->get()) {
            return response()->json(['lane' => 'php', 'acquired' => false]);
        }
        usleep($hold * 1000);
        $lock->release();

        return response()->json(['lane' => 'php', 'acquired' => true, 'held_ms' => $hold]);
    }

    public function queue(Request $request)
    {
        $target = $request->input('target', 'php');
        abort_unless(in_array($target, ['php', ...array_keys(config('laneshift.lanes'))], true), 422, 'unknown lane');
        $payload = ['note' => $request->input('note', 'hello from the demo page')];
        if ($target === 'php') {
            RecordLaneEvent::dispatch('php', 'ping', $payload);
        } else {
            \Laneshift\Bridge\RunLaneJob::dispatch($target, 'record_event', ['origin' => 'php', 'kind' => 'ping'] + $payload)->onQueue($target);
        }

        return response()->json(['lane' => 'php', 'pushed' => true, 'target' => $target]);
    }

    public function products(Request $request)
    {
        $t = hrtime(true);
        $rows = Product::orderBy('id')->limit(min((int) $request->query('limit', 5), 50))->get();

        return response()->json(['lane' => 'php', 'source' => 'Eloquent App\\Models\\Product', 'ms' => (hrtime(true) - $t) / 1e6, 'products' => $rows->map->toApi()]);
    }

    public function search(Request $request)
    {
        $t = hrtime(true);
        $rows = $this->searchRows((string) $request->query('q', ''), (int) $request->query('limit', 20));

        return response()->json(['lane' => 'php', 'q' => (string) $request->query('q', ''), 'ms' => (hrtime(true) - $t) / 1e6, 'count' => count($rows), 'results' => $rows]);
    }

    public function apiProducts(Request $request)
    {
        $rows = $this->searchRows((string) $request->query('q', ''), 10);

        return response()->json(['count' => count($rows), 'data' => $rows]);
    }

    private function searchRows(string $q, int $limit): array
    {
        $like = '%'.str_replace(['%', '_'], ['\\%', '\\_'], $q).'%';

        return Product::query()
            ->whereRaw("name like ? escape '\\' or description like ? escape '\\'", [$like, $like])
            ->orderBy('name')->limit(max(1, min($limit, 100)))->get()
            ->map->toApi()->all();
    }

    /** Echoes the ids the proxy attached, like the Rust and Go lanes do. */
    public function ping(Request $request)
    {
        return response()->json(['lane' => 'php', 'pong' => true, 'request_id' => $request->header('X-Laneshift-Request-Id'),
            'traceparent' => $request->header('Traceparent'), 'forwarded_for' => $request->header('X-Forwarded-For')]);
    }

    /** Server-Sent Events: `count` ticks, one every `interval` ms, flushed one by one. */
    public function sse(Request $request)
    {
        $count = max(1, min(60, (int) $request->query('count', 8)));
        $every = max(50, min(5000, (int) $request->query('interval', 500)));
        $count = min($count, intdiv(10_000, $every)); // a stream holds a PHP worker: 10 s at most
        $rid = $request->header('X-Laneshift-Request-Id');
        set_time_limit(0);

        return response()->stream(function () use ($count, $every, $rid) {
            for ($i = 1; $i <= $count; $i++) {
                usleep($every * 1000);
                echo "id: $i\nevent: tick\ndata: ".json_encode(['lane' => 'php', 'n' => $i, 'of' => $count, 'at' => (int) (microtime(true) * 1000), 'request_id' => $rid])."\n\n";
                while (ob_get_level() > 0) {
                    ob_end_flush();
                }
                flush();
                if (connection_aborted()) {
                    return;
                }
            }
            echo "event: done\ndata: {}\n\n";
            flush();
        }, 200, ['Content-Type' => 'text/event-stream', 'Cache-Control' => 'no-cache', 'X-Accel-Buffering' => 'no']);
    }
}
