<?php

namespace Tests\Feature;

use App\Models\Product;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\TestCase;

/** demo/lanes/PARITY.md: the PHP lane answers every /lane/<lane>/... endpoint Rust and Go serve, in the same shape. */
class LanePhpEndpointsTest extends TestCase
{
    use RefreshDatabase;

    private const DEMO = ['X-Laneshift-Demo' => '1'];

    public function test_every_get_endpoint_answers_as_php(): void
    {
        Product::create(['name' => 'Lamp', 'slug' => 'lamp', 'description' => 'd', 'price' => 9.5, 'stock' => 3, 'featured' => true, 'tags' => ['home'], 'released_at' => now()]);
        $this->actingAs(User::factory()->create()); // s3/presign signs: LocalOrSignedIn
        $keys = ['info' => ['php', 'laravel', 'health'], 'round3' => ['disks', 'broadcast'], 'trace' => ['request_id', 'trace_id', 'span_id', 'traceparent_out'],
            'logs' => ['logs'], 'resources' => ['data', 'meta', 'links'], 'export/products.json' => ['count', 'products'], 'whoami' => ['who'], 'limited' => ['allowed', 'remaining', 'redis_key'],
            'rate-limit' => ['ok', 'attempts', 'client_ip'], 'features' => ['flags', 'user_id'], 'flags' => ['flags', 'banner'], 'maintenance' => ['down', 'file', 'probe'],
            'canary/failing' => ['failing'], 'tagged' => ['generated_at', 'tags'], 'uploads' => ['files', 'ttl'], 's3/presign' => ['temporary_url', 'params'],
            'broadcast/log' => ['requests', 'received']];
        foreach ($keys as $path => $k) {
            $r = $this->getJson("/lane/php/$path")->assertOk();
            foreach ($k as $key) {
                $r->assertJsonStructure([$key]);
            }
            $r->assertJsonPath('lane', 'php');
        }
        $this->get('/lane/php/export/products.csv')->assertOk()->assertStreamedContent("id,name,slug,price,stock,featured,tags,released\n1,Lamp,lamp,9.50,3,true,home,".now()->format('Y-m-d')."\n");
        $this->assertStringNotContainsString(substr(hash_hmac('sha256', 'laneshift-demo-pusher', (string) config('app.key')), 0, 20), $this->get('/lane/php/round3')->getContent());
        $this->getJson('/lane/php/ws')->assertStatus(426)->assertJsonPath('websocket', false);
    }

    public function test_sanctum_token_roundtrip_with_abilities(): void
    {
        $this->getJson('/lane/php/protected')->assertStatus(401);
        $u = User::factory()->create();
        $this->postJson('/lane/php/tokens', [], self::DEMO)->assertStatus(401);
        $token = $this->actingAs($u)->postJson('/lane/php/tokens', ['abilities' => ['read']], self::DEMO)->assertOk()->json('token');
        $this->app['auth']->forgetGuards();
        $h = ['Authorization' => "Bearer $token"];
        $this->getJson('/lane/php/protected?ability=read', $h)->assertOk()->assertJsonPath('who.auth', 'token')->assertJsonPath('who.user_id', $u->id);
        $this->getJson('/lane/php/protected?ability=write', $h)->assertStatus(403);
        $this->getJson('/lane/php/me', $h)->assertOk()->assertJsonPath('abilities', ['read']);
        $this->getJson('/lane/php/me/export', $h)->assertStatus(403)->assertJsonPath('message', 'Invalid ability provided.');
        $this->getJson('/lane/php/me', ['Authorization' => 'Bearer '.$token.'x'])->assertStatus(401);
    }

    public function test_rate_limit_flags_canary_and_broadcast(): void
    {
        for ($i = 0; $i < 5; $i++) {
            $this->getJson('/lane/php/limited')->assertOk();
        }
        $this->getJson('/lane/php/limited')->assertStatus(429)->assertHeader('Retry-After');
        $this->deleteJson('/lane/php/limited', [], self::DEMO)->assertOk();
        $this->getJson('/lane/php/limited')->assertOk();

        $this->postJson('/lane/php/features', ['name' => 'nope'], self::DEMO)->assertStatus(422);
        $this->postJson('/lane/php/features', ['name' => 'dark-banner', 'enabled' => true, 'percentage' => 50], self::DEMO)->assertOk();
        $this->getJson('/lane/php/features')->assertJsonFragment(['name' => 'dark-banner', 'enabled' => true, 'percentage' => 50]);

        $this->postJson('/lane/php/canary/failing?on=1')->assertStatus(400);
        $this->postJson('/lane/php/canary/failing?on=1', [], self::DEMO)->assertJsonPath('failing', true);
        $this->getJson('/demo/canary-live/hit')->assertStatus(500);
        $this->postJson('/lane/php/canary/failing?on=0', [], self::DEMO);
        $this->getJson('/demo/canary-live/hit')->assertOk();

        $this->postJson('/lane/php/broadcast/event', [], self::DEMO)->assertStatus(403);
        $this->actingAs(User::factory()->create());
        $this->postJson('/lane/php/broadcast/event', ['channel' => 'real-channel', 'event' => 'x', 'data' => 1], self::DEMO)->assertStatus(422);
        $this->postJson('/lane/php/broadcast/event', ['channel' => 'demo-room', 'event' => 'ping', 'data' => ['a' => 1]], self::DEMO)
            ->assertOk()->assertJsonPath('delivery.signature_verified', true);
        $this->getJson('/lane/php/broadcast/received')->assertJsonCount(1, 'received');
        $this->app['auth']->forgetGuards();
        $this->postJson('/lane/php/broadcast/auth', ['channel_name' => 'private-demo.x', 'socket_id' => '1.2'], self::DEMO)->assertStatus(401);
        $r = $this->actingAs(User::factory()->create())->postJson('/lane/php/broadcast/auth', ['channel_name' => 'private-demo.x', 'socket_id' => '1.2'], self::DEMO)->assertOk();
        $this->assertStringStartsWith('demo-key:', $r->json('auth'));
    }
}
