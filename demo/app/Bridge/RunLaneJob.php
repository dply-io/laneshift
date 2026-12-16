<?php

namespace Laneshift\Bridge;

use App\Models\LaneEvent;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/**
 * Demo copy of the bridge job (the Go/Rust libs serialize this exact class name, with
 * lane, handler and payload properties). Laravel runs it when lane === 'php'; Rust and Go
 * workers pick up the ones addressed to them from their own queue instead.
 */
class RunLaneJob implements ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable;

    /** `args` mirrors `payload`: the Go lib reads one name, the Rust crate the other. */
    public mixed $args; // mixed: a lane's job data may be a scalar or null

    public function __construct(public string $lane, public string $handler, public mixed $payload = [])
    {
        $this->args = $payload;
    }

    public function handle(): void
    {
        if ($this->lane !== 'php') {
            // Not ours: put it back for the lane that owns it.
            $this->release(5);

            return;
        }
        if ($this->handler === 'fulfil_order') {
            $this->fulfilOrder((int) $this->payload['order_id']);
        }
        if ($this->handler === 'order_completed') {
            $this->orderCompleted((int) ($this->payload['order_id'] ?? $this->args['order_id']));
        }
        LaneEvent::create([
            'origin' => (string) ($this->payload['origin'] ?? 'unknown'),
            'ran_in' => 'php',
            'kind' => (string) ($this->payload['kind'] ?? $this->handler),
            'payload' => $this->payload,
            'created_at' => now(),
        ]);
    }

    /** Same work as the Rust and Go handlers: add the order's lines up again and mark it fulfilled. */
    private function fulfilOrder(int $id): void
    {
        $orders = DB::table('orders')->where('id', $id);
        $orders->update(['picked_at_ms' => microtime(true) * 1000, 'worker' => 'php pid '.getmypid()]);
        $o = DB::table('orders')->find($id);
        $lines = json_decode($o->items, true);
        $sum = array_sum(array_map(fn ($l) => $l['qty'] * $l['cents'], $lines));
        $orders->update(['finished_at_ms' => microtime(true) * 1000, 'result' => json_encode(
            ['order_id' => $id, 'lines_added_up' => count($lines), 'total_matches' => $sum === (int) $o->total_cents, 'status' => 'fulfilled'])]);
    }

    /** Last hop of the pipeline (PHP -> Rust -> Go -> PHP): read the key Rust wrote back from the shared cache and close the order. */
    private function orderCompleted(int $id): void
    {
        $t = microtime(true);
        $key = "order:$id:summary";
        $summary = json_decode((string) Cache::get($key), true);
        $steps = DB::table('order_steps');
        $steps->upsert([['order_id' => $id, 'key' => 'completed', 'lane' => 'php', 'title' => 'Order completed: PHP took the job Go pushed back to the default queue',
            'status' => 'ok', 'at_ms' => $t * 1000, 'ms' => (microtime(true) - $t) * 1000,
            'data' => json_encode(['cache_key' => $key, 'cache_hit' => $summary !== null, 'packed_by' => $summary['packed_by'] ?? null, 'origin' => $this->payload['origin'] ?? null])]],
            ['order_id', 'key'], ['lane', 'title', 'status', 'at_ms', 'ms', 'data']);
        DB::table('orders')->where('id', $id)->update(['finished_at_ms' => microtime(true) * 1000, 'result' => json_encode(['order_id' => $id, 'status' => 'completed'])]);
    }
}
