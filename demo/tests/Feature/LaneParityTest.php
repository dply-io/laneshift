<?php

namespace Tests\Feature;

use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * The switchable pages (demo/render-pages.md) must be the same HTML from /lane/php, /lane/rust and /lane/go.
 * Needs the whole stack (`./run.sh`); skipped when LANESHIFT_URL (default http://localhost:8080) does not answer.
 */
class LaneParityTest extends TestCase
{
    private string $base;

    protected function setUp(): void
    {
        parent::setUp();
        $this->base = rtrim(getenv('LANESHIFT_URL') ?: 'http://localhost:8080', '/');
        if (! @fopen($this->base.'/__laneshift/health', 'r')) {
            $this->markTestSkipped("no stack at {$this->base} (run ./run.sh)");
        }
    }

    private function fetch(CookieJar $jar, string $url)
    {
        return Http::withOptions(['cookies' => $jar])->get($this->base.$url);
    }

    /** php plus every other lane the running proxy knows. */
    private function lanes(): array
    {
        return array_values(array_unique(['php', ...Http::get($this->base.'/__laneshift/fallback')->json('lanes')]));
    }

    public static function normalize(string $html): string
    {
        $html = preg_replace(['#\s+#', '#> <#', '# >#', '# />#'], [' ', '><', '>', '>'], $html);
        $html = preg_replace('#(name="csrf-token" content=|name="_token" value=)"[^"]*"#', '$1"X"', $html);
        $html = preg_replace('#/lane/(php|rust|go|node)/#', '/lane/L/', $html);
        $html = preg_replace('#class="(badge|pill) (php|rust|go|node)"#', 'class="$1 L"', $html);
        $html = preg_replace('#(<a class="pill L" data-lane="[a-z]+" href="[^"]*") aria-current="true"#', '$1', $html);
        $html = preg_replace('#<span class="badge L" id="sb-lane">(php|rust|go|node)</span>#', '<span class="badge L" id="sb-lane">L</span>', $html);
        $html = preg_replace('#class="badge L">(php|rust|go|node)</span>#', 'class="badge L">L</span>', $html);
        $html = preg_replace('#Rendered by (Laravel|Rust|Go|AdonisJS)#', 'Rendered by L', $html);
        $html = preg_replace('#data-lane="[a-z]+" href="/lane/L/#', 'href="/lane/L/', $html);
        $html = str_replace(['&#39;', '&#x27;'], '&#039;', $html);

        return trim($html);
    }

    public function test_pages_render_identically_in_every_lane(): void
    {
        $jar = new CookieJar;
        $shop = $this->fetch($jar, '/shop')->body();           // starts the shared session
        preg_match('#name="csrf-token" content="([^"]+)"#', $shop, $t);
        preg_match('#/shop/([a-z0-9-]+)"#', $shop, $slug);
        preg_match('#href="/shop\?tag=([^"]+)"#', $shop, $tag);
        $pages = ['/shop', '/shop?page=2', '/shop?q=lamp', '/shop?tag='.($tag[1] ?? 'x'), '/shop?tag='.($tag[1] ?? 'x').'&q=o', '/shop/'.$slug[1], '/cart', '/checkout', '/order/1'];

        $lanes = $this->lanes();
        $check = function (string $page) use ($jar, $lanes) {
            $out = [];
            foreach ($lanes as $l) {
                $r = $this->fetch($jar, "/lane/$l$page");
                $this->assertSame(200, $r->status(), "$l $page");
                $this->assertSame($l, $r->header('X-Served-By'), "$l $page served by");
                $this->assertMatchesRegularExpression('/^render;dur=\d+(\.\d+)?(, |$)/', $r->header('Server-Timing'), "$l $page Server-Timing");
                $this->assertStringContainsString('no-store', $r->header('Cache-Control'), "$l $page cache");
                $out[$l] = self::normalize($r->body());
            }
            foreach ($lanes as $l) {
                $this->assertSame($out['php'], $out[$l], "$l differs from php on $page");
            }
        };
        foreach ($pages as $p) {
            $check($p);
        }

        // a filled cart, same session
        Http::withOptions(['cookies' => $jar])->withHeaders(['Referer' => $this->base.'/lane/php/shop'])->asForm()->withoutRedirecting()->post($this->base.'/cart/add', ['_token' => $t[1], 'product_id' => 1]);
        Http::withOptions(['cookies' => $jar])->withHeaders(['Referer' => $this->base.'/lane/php/shop'])->asForm()->withoutRedirecting()->post($this->base.'/cart/add', ['_token' => $t[1], 'product_id' => 2]);
        $check('/cart');
        $check('/checkout');
        $check('/shop');
    }

    /** The canary pages' state endpoints: same answer from every lane, and a write in one is read by the others. */
    public function test_canary_state_is_the_same_in_every_lane(): void
    {
        $path = '/demo/canary-live/hit';
        $lanes = ['php', 'rust', 'go'];
        $state = function (string $l) use ($path) {
            $r = Http::get($this->base."/lane/$l/canary/state", ['path' => $path]);
            $this->assertSame(200, $r->status(), "$l state");
            $this->assertSame($l, $r->json('lane'));

            return \Illuminate\Support\Arr::except($r->json(), ['lane']);
        };
        $act = fn (string $l, string $action, array $body = []) => Http::withHeaders(['X-Laneshift-Demo' => '1'])->post($this->base."/lane/$l/canary/$action", ['path' => $path] + $body);
        $before = $state('php')['effective'];

        foreach ($lanes as $writer) {
            foreach ([['set', ['percent' => 37], 37], ['promote', [], 100], ['rollback', [], 0]] as [$action, $body, $want]) {
                $r = $act($writer, $action, $body);
                $this->assertSame(200, $r->status(), "$writer $action");
                $this->assertSame($want, $r->json('effective'), "$writer $action");
                [$php, $rust, $go] = array_map($state, $lanes);
                $this->assertEquals($php, $rust, "rust differs after $writer $action");
                $this->assertEquals($php, $go, "go differs after $writer $action");
                $this->assertSame($action === 'rollback' ? 'manual' : null, $php['live']['reason']);
            }
            $this->assertSame(422, $act($writer, 'set', ['percent' => 101])->status(), "$writer range");
            $this->assertSame(400, Http::post($this->base."/lane/$writer/canary/set", ['path' => $path, 'percent' => 5])->status(), "$writer needs the header");
            $this->assertSame(404, Http::get($this->base."/lane/$writer/canary/state", ['path' => '/nope'])->status());
        }
        $act('php', 'set', ['percent' => $before]);
    }

    /** A flag set off must read off from every lane (the ops page renders its table from the lane it is on). */
    public function test_a_disabled_flag_reads_off_in_every_lane(): void
    {
        $set = fn (bool $on) => Http::withHeaders(['X-Laneshift-Demo' => '1'])->post($this->base.'/lane/php/features', ['name' => 'dark-banner', 'enabled' => $on, 'percentage' => 100])->throw();
        foreach ([false, true] as $on) {
            $set($on);
            foreach (['php', 'rust', 'go'] as $l) {
                $flag = collect(Http::get($this->base."/lane/$l/features")->json('flags'))->firstWhere('name', 'dark-banner');
                $this->assertSame($on, $flag['enabled'], "$l enabled");
            }
            $row = collect(Http::get($this->base.'/lane/rust/flags')->json('flags'))->firstWhere('name', 'dark-banner');
            $this->assertSame($on, $row['active'], 'rust /flags active');
        }
    }
}
