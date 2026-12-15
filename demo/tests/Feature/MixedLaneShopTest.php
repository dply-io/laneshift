<?php

namespace Tests\Feature;

use App\Models\Product;
use App\Support\ShopFlow;
use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * The mixed-lane shop: /shop is Go, /shop/{slug} PHP, /cart Rust, /checkout PHP, /search Rust, and every page's strip names its lane.
 * The live tests need the whole stack: they run against LANESHIFT_TEST_BASE (e.g. https://laneshift.test) and skip when it does not answer.
 */
class MixedLaneShopTest extends TestCase
{
    use RefreshDatabase;

    private string $base = '';

    private function live(): void
    {
        $this->base = rtrim((string) getenv('LANESHIFT_TEST_BASE'), '/');
        if ($this->base === '' || ! @fopen($this->base.'/__laneshift/health', 'r', false, stream_context_create(['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]]))) {
            $this->markTestSkipped('set LANESHIFT_TEST_BASE to a running stack (./run.sh)');
        }
    }

    private function http(?CookieJar $jar = null)
    {
        return Http::withOptions(['verify' => false, 'cookies' => $jar ?? new CookieJar])->withoutRedirecting();
    }

    /** The proxy's route table is built from the same file the strips render, so the two cannot drift. */
    public function test_proxy_routes_come_from_the_shop_flow(): void
    {
        $routes = collect(config('laneshift.routes'));
        foreach (ShopFlow::all() as $s) {
            $this->assertTrue($routes->contains(fn ($r) => $r['path'] === $s['rule'] && $r['lane'] === $s['lane'] && $r['methods'] === (in_array('GET', $s['methods']) ? [...$s['methods'], 'HEAD'] : $s['methods'])), $s['rule']);
        }
        // first match wins: the catalog and the cart are exact paths, the product pages the /shop/* rule
        $this->assertSame('go', ShopFlow::find('catalog')['lane']);
        $this->assertSame('rust', ShopFlow::find('cart')['lane']);
        $this->assertSame('php', ShopFlow::find('product')['lane']);
    }

    /** The real route map (the one the proxy and every lane's /info use), first match wins. */
    public function test_the_route_map_sends_each_shop_request_to_its_lane(): void
    {
        $map = \Laneshift\RouteMap::fromConfig();
        foreach ([
            ['GET', '/shop', 'go'], ['HEAD', '/shop', 'go'], ['GET', '/shop/mug', 'php'], ['GET', '/shop/routes', 'php'],
            ['POST', '/cart/add', 'php'], ['POST', '/cart/clear', 'php'], ['GET', '/cart', 'rust'], ['HEAD', '/cart', 'rust'],
            ['GET', '/checkout', 'php'], ['POST', '/checkout', 'php'], ['GET', '/order/1', 'php'],
            ['GET', '/search', 'rust'], ['GET', '/export/products.csv', 'go'], ['GET', '/login', 'php'],
        ] as [$method, $path, $lane]) {
            $this->assertSame($lane, $map->laneFor($path, $method), "$method $path");
        }
    }

    public function test_php_pages_show_the_strip_and_the_routes_table(): void
    {
        $p = Product::create(['name' => 'Mug', 'slug' => 'mug', 'description' => 'A mug', 'price' => '12.50', 'stock' => 3, 'tags' => [], 'released_at' => now()]);
        $this->get("/shop/{$p->slug}")->assertOk()->assertSee('class="shop-strip" data-lane="php"', false)
            ->assertSee('<code>GET /shop/*</code>', false)->assertSee('<li class="chip go"><span>catalog</span>', false)
            ->assertSee('<li class="chip php" aria-current="step"><span>product</span>', false);
        $this->get('/shop/routes')->assertOk()->assertSee('reads the PHP session cart')->assertSee("'path' => '/cart', 'lane' => 'rust'")
            ->assertSee('The order pipeline')->assertSee('<td>Packed (fulfil_order)</td><td><span class="badge rust">rust</span></td>', false)
            ->assertSee('<td>Receipt sent (send_receipt)</td><td><span class="badge go">go</span></td>', false);
    }

    public function test_each_path_is_answered_by_its_lane(): void
    {
        $this->live();
        $slug = $this->http()->get($this->base.'/search?q=a')->json('results.0.slug');
        foreach (['/shop' => 'go', "/shop/$slug" => 'php', '/cart' => 'rust', '/checkout' => 'php', '/shop/routes' => 'php', '/search?q=a' => 'rust'] as $path => $lane) {
            $r = $this->http()->get($this->base.$path);
            $this->assertSame($lane, $this->http()->head($this->base.$path)->header('X-Laneshift-Lane'), "HEAD $path");
            $this->assertSame($lane, $r->header('X-Laneshift-Lane'), $path);
            if (str_starts_with($r->header('Content-Type'), 'text/html')) {
                $this->assertStringContainsString('class="shop-strip" data-lane="'.$lane.'"', $r->body(), $path);
                $this->assertStringContainsString('<span class="badge '.$lane.'">'.$lane.'</span>', $r->body(), $path);
            }
        }
    }

    public function test_a_cart_item_added_in_php_shows_up_on_the_rust_cart(): void
    {
        $this->live();
        $jar = new CookieJar;
        $product = $this->http($jar)->get($this->base.'/search?q=a')->json('results.0');
        $page = $this->http($jar)->get($this->base.'/shop/'.$product['slug']);
        preg_match('/name="_token" value="([^"]+)"/', $page->body(), $m);
        $this->assertNotEmpty($m, 'the PHP product page carries a CSRF token');

        $add = $this->http($jar)->asForm()->post($this->base.'/cart/add', ['_token' => $m[1], 'product_id' => $product['id']]);
        $this->assertSame('php', $add->header('X-Laneshift-Lane'));
        $this->assertSame(302, $add->status());

        $cart = $this->http($jar)->get($this->base.'/cart');
        $this->assertSame('rust', $cart->header('X-Laneshift-Lane'));
        $this->assertStringContainsString('1 × '.e($product['name']), $cart->body());
        $this->assertStringContainsString('>Cart (1)</a>', $cart->body());
        $this->assertStringContainsString('<li class="chip rust" aria-current="step"><span>cart</span>', $cart->body());

        $catalog = $this->http($jar)->get($this->base.'/shop');
        $this->assertSame('go', $catalog->header('X-Laneshift-Lane'));
        $this->assertStringContainsString('>Cart (1)</a>', $catalog->body(), 'the Go lane reads the same session for the header');
    }
}
