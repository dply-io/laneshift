<?php

namespace Tests\Feature;

use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * An order walks PHP -> Rust -> Go -> PHP over the shared queues. Needs the whole stack (run.sh): set LANESHIFT_TEST_BASE
 * (e.g. https://laneshift.test); it skips when nothing answers. Polls the order's trace for up to ~15 s.
 */
class OrderPipelineTest extends TestCase
{
    private string $base = '';

    private function live(): void
    {
        $this->base = rtrim((string) getenv('LANESHIFT_TEST_BASE'), '/');
        if ($this->base === '' || ! @fopen($this->base.'/__laneshift/health', 'r', false, stream_context_create(['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]]))) {
            $this->markTestSkipped('set LANESHIFT_TEST_BASE to a running stack (./run.sh)');
        }
    }

    private function http(CookieJar $jar)
    {
        return Http::withOptions(['verify' => false, 'cookies' => $jar])->withoutRedirecting();
    }

    private function token(CookieJar $jar, string $path): string
    {
        preg_match('/name="_token" value="([^"]+)"/', $this->http($jar)->get($this->base.$path)->body(), $m);
        $this->assertNotEmpty($m, "$path carries a CSRF token");

        return $m[1];
    }

    public function test_an_order_runs_php_rust_go_php_and_go_reads_the_key_rust_wrote(): void
    {
        $this->live();
        $jar = new CookieJar;
        $product = $this->http($jar)->get($this->base.'/search?q=a')->json('results.0');
        $this->http($jar)->asForm()->post($this->base.'/cart/add', ['_token' => $this->token($jar, '/shop/'.$product['slug']), 'product_id' => $product['id']]);

        $token = $this->token($jar, '/checkout');
        $co = $this->http($jar)->asForm()->post($this->base.'/checkout', ['_token' => $token]);
        $this->assertSame(302, $co->status());
        $this->assertSame('php', $co->header('X-Laneshift-Lane'));
        preg_match('#/order/(\d+)$#', $co->header('Location'), $m);
        $id = $m[1];

        // the same cart posted again (a double submit) is refused: the cart is gone and the lock guarded the first one
        $this->assertNotSame(302, $this->http($jar)->asForm()->post($this->base.'/checkout', ['_token' => $token])->status());

        $by = [];
        for ($i = 0; $i < 30; $i++) {
            $t = $this->http($jar)->get($this->base."/lane/php/orders/$id/timeline")->json();
            $by = collect($t['steps'])->filter(fn ($s) => isset($s['key']))->keyBy('key')->all();
            if ($t['done']) {
                break;
            }
            usleep(500_000);
        }

        $this->assertSame(['saved', 'packed', 'receipt', 'event', 'completed'], array_values(array_intersect(['saved', 'packed', 'receipt', 'event', 'completed'], array_keys($by))), 'every step ran: '.json_encode(array_map(fn ($s) => [$s['runtime'], $s['status'] ?? 'ok'], $by)));
        foreach (['saved' => 'php', 'packed' => 'rust', 'receipt' => 'go', 'event' => 'go', 'completed' => 'php'] as $key => $lane) {
            $this->assertSame($lane, $by[$key]['runtime'], $key);
            $this->assertSame('ok', $by[$key]['status'] ?? 'ok', $key.' '.json_encode($by[$key]['data']));
        }
        // shared cache: Rust wrote it, Go and PHP read it back
        $this->assertSame("order:$id:summary", $by['packed']['data']['cache_key']);
        $this->assertTrue($by['receipt']['data']['cache_hit']);
        $this->assertStringStartsWith('rust pid', $by['receipt']['data']['packed_by']);
        $this->assertTrue($by['completed']['data']['cache_hit']);
        $this->assertSame('go', $by['completed']['data']['origin']);
        $this->assertStringContainsString('Receipt for order #'.$id, $by['receipt']['data']['notification']['subject']);
    }
}
