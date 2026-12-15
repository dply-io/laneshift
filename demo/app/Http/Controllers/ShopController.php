<?php

namespace App\Http\Controllers;

use App\Models\Product;
use App\Support\ShopFlow;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Laneshift\Bridge\RunLaneJob;

class ShopController extends Controller
{
    public function index(Request $request)
    {
        $tag = (string) $request->query('tag', '');
        $term = (string) $request->query('q', '');
        $q = Product::query()->orderBy('name');
        if ($tag !== '') {
            $q->where('tags', 'like', '%"'.$tag.'"%');
        }
        if ($term !== '') {
            $like = '%'.addcslashes($term, '\\%_').'%';
            $q->whereRaw("(name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\')", [$like, $like]);
        }

        return view('shop.index', ['products' => $q->paginate(12), 'tag' => $tag, 'q' => $term]);
    }

    /** The path -> lane table and the config behind it. */
    public function routes()
    {
        $rules = array_column(ShopFlow::all(), 'rule');
        $mine = array_filter(config('laneshift.routes'), fn ($r) => in_array($r['path'], $rules, true));
        $snippet = "'routes' => [\n".collect($mine)->map(fn ($r) => "    ['path' => '{$r['path']}', 'lane' => '{$r['lane']}', 'methods' => ['".implode("', '", $r['methods'])."']],")->implode("\n")."\n],";

        return view('shop.routes', ['snippet' => $snippet, 'pipeline' => json_decode(file_get_contents(base_path('config/order-pipeline.json')), true)]);
    }

    public function show(string $slug)
    {
        return view('shop.show', ['product' => Product::where('slug', $slug)->firstOrFail()]);
    }

    public function cart(Request $request)
    {
        return view('shop.cart', ['lines' => $this->lines($request->session()->get('cart', []))]);
    }

    public function add(Request $request)
    {
        $data = $request->validate(['product_id' => 'required|exists:products,id']);
        $cart = $request->session()->get('cart', []);
        $cart[(int) $data['product_id']] = ($cart[(int) $data['product_id']] ?? 0) + 1;
        $request->session()->put('cart', $cart);

        return back()->with('status', 'Added to cart. Open the cart: the Rust lane renders it from this same session.');
    }

    public function clear(Request $request)
    {
        $request->session()->forget('cart');

        return back();
    }

    public function review(Request $request)
    {
        return view('shop.checkout', ['lines' => $this->lines($request->session()->get('cart', []))]);
    }

    /** Place the order. Every step recorded here is measured around the real call; the order page reads them back. */
    public function checkout(Request $request)
    {
        $entered = microtime(true);
        $start = defined('LARAVEL_START') ? LARAVEL_START : (float) $request->server('REQUEST_TIME_FLOAT');
        $steps = [];
        $step = function (string $title, float $since, array $data = []) use (&$steps) {
            $steps[] = ['runtime' => 'php', 'title' => $title, 'at' => $since * 1000, 'ms' => (microtime(true) - $since) * 1000, 'data' => $data];
        };
        $steps[] = ['runtime' => 'php', 'title' => 'Laravel started the request: session loaded and CSRF token checked',
            'at' => $start * 1000, 'ms' => ($entered - $start) * 1000, 'data' => []];

        // The pipeline starts on the Rust queue: Rust packs, Go sends the receipt, PHP completes (see config/order-pipeline.json).
        $lane = 'rust';
        $queue = 'rust';

        $t = microtime(true);
        $key = 'checkout:'.substr(sha1($request->session()->getId()), 0, 12);
        $lock = Cache::lock($key, 10);
        abort_unless($lock->get(), 409, 'This cart is already being checked out');
        $step('Cache lock taken, so a double click cannot order twice', $t, ['key' => $key, 'store' => config('cache.default')]);

        try {
            $t = microtime(true);
            $lines = $this->lines($request->session()->get('cart', []));
            abort_if($lines->isEmpty(), 422, 'Cart is empty');
            $items = $lines->map(fn ($l) => ['id' => $l[0]->id, 'name' => $l[0]->name, 'qty' => $l[1], 'cents' => (int) round($l[0]->price * 100)])->all();
            $total = array_sum(array_map(fn ($i) => $i['qty'] * $i['cents'], $items));
            $step('Cart read from the shared session and priced from the database', $t, ['items' => array_sum(array_column($items, 'qty')), 'total' => number_format($total / 100, 2, '.', '')]);

            $t = microtime(true);
            $id = DB::table('orders')->insertGetId(['lane' => $lane, 'items' => json_encode($items), 'total_cents' => $total,
                'request_id' => $request->header('X-Laneshift-Request-Id')]);
            $step('Order saved', $t, ['order_id' => $id]);
            $steps[array_key_last($steps)]['key'] = 'saved';

            $job = new RunLaneJob($lane, 'fulfil_order', ['order_id' => $id, 'origin' => 'php', 'kind' => 'checkout']);
            $t = microtime(true);
            $jobId = Queue::pushOn($queue, $job);
            $pushed = microtime(true) * 1000;
            $step('Job fulfil_order pushed to the Rust queue', $t, ['queue' => $queue, 'job_id' => $jobId,
                'job' => $job::class, 'lane' => $job->lane, 'handler' => $job->handler, 'payload' => $job->payload]);

            DB::table('orders')->where('id', $id)->update(['steps' => json_encode($steps), 'pushed_at_ms' => $pushed]);
            $request->session()->push('orders', $id);
            $request->session()->forget('cart');
        } finally {
            $lock->release();
        }

        return redirect("/order/$id");
    }

    public function order(int $id)
    {
        return view('shop.order', ['id' => $id]);
    }

    /** What happened to one of this session's orders, from the order row and the proxy's access log. */
    public function timeline(Request $request, int $id)
    {
        abort_unless(in_array($id, $request->session()->get('orders', []), true), 404);
        $o = DB::table('orders')->find($id);
        abort_unless($o, 404);
        $steps = json_decode($o->steps ?? '[]', true);

        if ($proxy = $this->proxyEntry($o->request_id)) {
            $steps[] = ['runtime' => 'proxy', 'title' => 'laneshift-proxy (written in Go) received the request and sent it to '.$proxy['lane'],
                'at' => (float) (new \DateTimeImmutable($proxy['ts']))->format('U.u') * 1000, 'ms' => $proxy['duration_ms'],
                'data' => ['request' => $proxy['method'].' '.$proxy['path'], 'lane' => $proxy['lane'], 'request_id' => $proxy['request_id'], 'status' => $proxy['status']]];
        }
        if ($o->picked_at_ms) {
            $steps[] = ['runtime' => $o->lane, 'title' => 'Queue worker picked up the job', 'at' => $o->picked_at_ms, 'ms' => null,
                'data' => ['worker' => $o->worker] + ($o->pushed_at_ms ? ['waited_in_queue_ms' => round(max(0, $o->picked_at_ms - $o->pushed_at_ms), 1)] : [])];
        }
        foreach (DB::table('order_steps')->where('order_id', $id)->get() as $r) {
            $steps[] = ['key' => $r->key, 'runtime' => $r->lane, 'title' => $r->title, 'status' => $r->status, 'at' => $r->at_ms, 'ms' => $r->ms, 'data' => json_decode($r->data ?? '{}', true)];
        }
        usort($steps, fn ($a, $b) => $a['at'] <=> $b['at']);

        // done = the last step ran, or a step failed (nothing more will happen); the page stops polling then
        $done = (bool) $o->finished_at_ms || collect($steps)->contains(fn ($s) => ($s['status'] ?? 'ok') === 'failed');

        return response()->json(['id' => $o->id, 'lane' => $o->lane, 'done' => $done, 'steps' => $steps])
            ->header('Cache-Control', 'no-store');
    }

    private function lines(array $cart)
    {
        return Product::whereIn('id', array_keys($cart))->orderBy('id')->get()->map(fn ($p) => [$p, $cart[$p->id]]);
    }

    /** The proxy writes one line per request once it has answered; null when there is no proxy in front. */
    private function proxyEntry(?string $requestId): ?array
    {
        $log = storage_path('laneshift/access.jsonl');
        if (! $requestId || ! is_file($log)) {
            return null;
        }
        // ponytail: only the last 512 KB; an older order on a busy stack loses its proxy step
        $tail = file_get_contents($log, false, null, max(0, filesize($log) - 524288));
        foreach (explode("\n", $tail) as $line) {
            if (str_contains($line, $requestId) && ($e = json_decode($line, true)) && $e['method'] === 'POST' && $e['path'] === '/checkout') {
                return $e;
            }
        }

        return null;
    }
}
