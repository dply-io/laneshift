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

        Queue::assertPushedOn('default', RunLaneJob::class);
        $this->assertDatabaseHas('orders', ['id' => 1, 'lane' => 'php', 'total_cents' => 2500]);
        $this->getJson('/lane/php/orders/1/timeline')->assertOk()->assertJsonPath('done', false);
        $this->flushSession()->getJson('/lane/php/orders/1/timeline')->assertNotFound();
    }
}
