<?php

namespace Tests\Feature;

use App\Models\Product;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Laneshift\Bridge\RunLaneJob;
use Tests\TestCase;

class CheckoutTest extends TestCase
{
    use RefreshDatabase;

    public function test_checkout_saves_the_order_and_queues_its_job(): void
    {
        Queue::fake();
        $p = Product::create(['name' => 'Mug', 'slug' => 'mug', 'description' => 'A mug', 'price' => '12.50', 'stock' => 3, 'tags' => [], 'released_at' => now()]);

        $this->withSession(['cart' => [$p->id => 2]])
            ->post('/checkout')->assertRedirect('/order/1')->assertSessionMissing('cart');

        Queue::assertPushedOn('rust', RunLaneJob::class, fn ($j) => $j->lane === 'rust' && $j->handler === 'fulfil_order');
        $this->assertDatabaseHas('orders', ['id' => 1, 'lane' => 'rust', 'total_cents' => 2500]);
        $this->getJson('/lane/php/orders/1/timeline')->assertOk()->assertJsonPath('done', false);
        $this->flushSession()->getJson('/lane/php/orders/1/timeline')->assertNotFound();
    }

    public function test_order_completed_closes_the_order_and_reads_the_shared_cache(): void
    {
        \DB::table('orders')->insert(['id' => 5, 'lane' => 'rust', 'items' => '[]', 'total_cents' => 0]);
        \Cache::put('order:5:summary', json_encode(['packed_by' => 'rust pid 1']), 60);
        (new RunLaneJob('php', 'order_completed', ['order_id' => 5, 'origin' => 'go']))->handle();

        $this->assertDatabaseHas('order_steps', ['order_id' => 5, 'key' => 'completed', 'lane' => 'php', 'status' => 'ok']);
        $step = \DB::table('order_steps')->first();
        $this->assertSame(['cache_key' => 'order:5:summary', 'cache_hit' => true, 'packed_by' => 'rust pid 1', 'origin' => 'go'], json_decode($step->data, true));
        $this->withSession(['orders' => [5]])->getJson('/lane/php/orders/5/timeline')->assertJsonPath('done', true);
    }

    public function test_a_failed_step_shows_and_ends_the_wait(): void
    {
        \DB::table('orders')->insert(['id' => 6, 'lane' => 'rust', 'items' => '[]', 'total_cents' => 0]);
        \DB::table('order_steps')->insert(['order_id' => 6, 'key' => 'packed', 'lane' => 'rust', 'title' => 'Rust could not pack the order', 'status' => 'failed', 'at_ms' => 1, 'data' => '{"error":"x"}']);
        $r = $this->withSession(['orders' => [6]])->getJson('/lane/php/orders/6/timeline')->assertJsonPath('done', true);
        $this->assertSame('failed', collect($r->json('steps'))->firstWhere('key', 'packed')['status']);
    }
}
