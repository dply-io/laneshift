<?php

namespace Tests\Feature;

use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * The calls behind /demo/{signed,crypt,validation,resources,storage,broadcast}, made through the running stack: each lane
 * must read what the others write. Needs `./run.sh`; skipped when LANESHIFT_URL (default http://localhost:8080) does not answer.
 */
class SecurityLaneParityTest extends TestCase
{
    /** php, rust, go, plus node and rails when run.sh started those lanes. */
    private array $lanes = ['php', 'rust', 'go'];

    private string $base;

    private CookieJar $jar;

    private string $token;

    protected function setUp(): void
    {
        parent::setUp();
        $this->base = rtrim(getenv('LANESHIFT_URL') ?: 'http://localhost:8080', '/');
        if (! @fopen($this->base.'/__laneshift/health', 'r')) {
            $this->markTestSkipped("no stack at {$this->base} (run ./run.sh)");
        }
        foreach (['node', 'rails'] as $extra) {
            if (in_array($extra, (array) Http::get($this->base.'/__laneshift/fallback')->json('lanes'), true)) {
                $this->lanes[] = $extra;
            }
        }
        $this->jar = new CookieJar;
        $form = $this->http()->get($this->base.'/login');
        preg_match('#name="_token" value="([^"]+)"#', $form->body(), $m);
        $this->http()->asForm()->post($this->base.'/login', ['_token' => $m[1], 'email' => 'demo@example.com', 'password' => 'password']);
        preg_match('#name="csrf-token" content="([^"]+)"#', $this->http()->get($this->base.'/demo/signed')->body(), $m);
        $this->token = $m[1];
    }

    private function http()
    {
        return Http::withOptions(['cookies' => $this->jar])->timeout(30);
    }

    private function get_(string $path)
    {
        return $this->served($path, $this->http()->acceptJson()->get($this->base.$path));
    }

    private function post_(string $path, array $body = [])
    {
        return $this->served($path, $this->http()->acceptJson()->withHeaders(['X-CSRF-TOKEN' => $this->token])->post($this->base.$path, $body ?: (object) []));
    }

    /** The proxy, not the lane's own body, says who answered. */
    private function served(string $path, $r)
    {
        preg_match('#/lane/(php|rust|go|node|rails)/#', $path, $m);
        $this->assertSame($m[1], $r->header('X-Laneshift-Lane'), "$path served by");

        return $r;
    }

    public function test_signed_urls_verify_in_every_lane(): void
    {
        foreach ($this->lanes as $s) {
            $url = $this->get_("/lane/$s/signed/link?name=report.txt&ttl=60")->json('url');
            $this->assertNotEmpty($url, "$s signs");
            foreach ($this->lanes as $v) {
                $this->assertTrue($this->post_("/lane/$v/signed/verify", ['url' => $url])->json('valid'), "$s -> $v");
                $this->assertFalse($this->post_("/lane/$v/signed/verify", ['url' => str_replace('report.txt', 'stolen.txt', $url)])->json('valid'), "$s -> $v tampered");
            }
        }
    }

    public function test_crypt_cookie_and_hash_cross_lanes(): void
    {
        foreach ($this->lanes as $a) {
            $payload = $this->post_("/lane/$a/crypt/encrypt", ['text' => 'loading dock'])->json('payload');
            $set = $this->post_("/lane/$a/crypt/cookie", ['value' => 'note from '.$a]);
            $this->assertSame(200, $set->status(), "$a sets cookie");
            $hash = $this->post_("/lane/$a/hash/make", ['plain' => 'correct horse'])->json('hash');
            foreach ($this->lanes as $b) {
                $this->assertSame('loading dock', $this->post_("/lane/$b/crypt/decrypt", ['payload' => $payload])->json('text'), "$a -> $b");
                $this->assertSame('note from '.$a, $this->get_("/lane/$b/crypt/cookie")->json('value'), "cookie $a -> $b");
                $this->assertTrue($this->post_("/lane/$b/hash/check", ['plain' => 'correct horse', 'hashed' => $hash])->json('check'), "hash $a -> $b");
                $this->assertFalse($this->post_("/lane/$b/hash/check", ['plain' => 'nope', 'hashed' => $hash])->json('check'), "hash $a -> $b wrong");
            }
        }
    }

    public function test_validation_and_pagination_bodies_match_php(): void
    {
        $bad = ['name' => 'Al', 'email' => 'demo@example.com', 'age' => '12', 'password' => 'short', 'password_confirmation' => 'different', 'role' => 'admin', 'tos' => null, 'tags' => ['ok', 'not ok!', 'this-one-is-far-too-long']];
        $strip = fn (array $j) => array_diff_key($j, ['lane' => 1]);
        $php = $this->post_('/lane/php/validate', $bad);
        $this->assertSame(422, $php->status());
        foreach (array_slice($this->lanes, 1) as $l) {
            $r = $this->post_("/lane/$l/validate", $bad);
            $this->assertSame(422, $r->status(), $l);
            $this->assertEquals($strip($php->json()), $strip($r->json()), "$l 422 body");
        }
        $norm = fn (string $b) => json_decode(preg_replace('#\\\\?/lane\\\\?/(php|rust|go|node|rails)\\\\?/#', '/lane/L/', $b), true);
        foreach (['length', 'simple', 'cursor'] as $kind) {
            $next = "/lane/php/products/page?kind=$kind&per_page=4";
            for ($page = 1; $page <= 2; $page++) {
                $bodies = array_map(fn ($l) => $norm($this->get_(str_replace('/lane/php/', "/lane/$l/", $next))->body()), array_combine($this->lanes, $this->lanes));
                foreach (array_slice($this->lanes, 1) as $l) {
                    $this->assertEquals($bodies['php'], $bodies[$l], "$l $kind page $page");
                }
                $link = $this->get_($next)->json('links.next');
                $next = parse_url($link, PHP_URL_PATH).'?'.parse_url($link, PHP_URL_QUERY);
            }
        }
    }

    public function test_every_lane_shares_one_disk(): void
    {
        $png = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhWpu3wAAAABJRU5ErkJggg==');
        $rel = fn (string $u) => parse_url($u, PHP_URL_PATH).'?'.parse_url($u, PHP_URL_QUERY);
        foreach ($this->lanes as $up) {
            $r = $this->served("/lane/$up/upload", $this->http()->acceptJson()->withHeaders(['X-CSRF-TOKEN' => $this->token])->attach('file', $png, 'a.png')->post($this->base."/lane/$up/upload"));
            $this->assertSame(200, $r->status(), "$up upload: ".$r->body());
            $path = $r->json('stored_as');
            foreach ($this->lanes as $l) {
                $f = collect($this->get_("/lane/$l/uploads?ttl=60")->json('files'))->firstWhere('path', $path);
                $this->assertNotNull($f, "$l lists what $up stored");
                $url = $rel($f['signed_url']);
                $this->assertSame($png, $this->get_($url)->body(), "$l serves it");
                $this->assertSame(403, $this->http()->get($this->base.preg_replace('/signature=./', 'signature=z', $url))->status(), "$l refuses a changed signature");
                $short = $rel(collect($this->get_("/lane/$l/uploads?ttl=1")->json('files'))->firstWhere('path', $path)['signed_url']);
                sleep(2);
                $this->assertSame(410, $this->http()->get($this->base.$short)->status(), "$l expired link");
                $this->assertStringContainsString('X-Amz-Signature=', $this->get_("/lane/$l/s3/presign?path=photos/a+b.jpg")->json('url'), "$l presign");
            }
            $this->assertSame(200, $this->post_("/lane/$up/uploads/delete?path=".urlencode($path))->status(), "$up delete");
        }
    }

    public function test_broadcast_from_every_lane_is_verified_by_the_receiver(): void
    {
        foreach ($this->lanes as $from) {
            // php signs to a lane's receiver; rails only receives what it sends itself
            foreach ($from === 'php' ? array_values(array_diff($this->lanes, ['php', 'rails'])) : [$from] as $to) {
                $send = $from === 'php' ? '/lane/php/broadcast/signed' : "/lane/$from/broadcast";
                $r = $this->post_($send, ['receiver' => $to, 'channel' => 'demo.public', 'event' => 'OrderShipped', 'message' => 'hi', 'socket_id' => null]);
                $this->assertSame(200, $r->status(), "$from -> $to: ".$r->body());
                $this->assertTrue($r->json('delivery.signature_ok'), "$from -> $to signature");
                $auth = $this->http()->asForm()->acceptJson()->withHeaders(['X-CSRF-TOKEN' => $this->token])
                    ->post($this->base.$send.'/auth', ['socket_id' => '1.2', 'channel_name' => 'private-demo.orders', 'receiver' => $to]);
                $this->assertStringStartsWith('laneshift-key:', (string) $auth->json('auth'), "$from auth for $to");
            }
        }
    }

    /** The two Go-only names the docs widgets call. */
    public function test_go_names_the_docs_widgets_call(): void
    {
        $url = $this->http()->get($this->base.'/lane/go/signed/make?ttl=30')->json('url');
        $path = parse_url($url, PHP_URL_PATH).'?'.parse_url($url, PHP_URL_QUERY);
        $this->assertSame(200, $this->http()->get($this->base.$path)->status());
        $this->assertSame(403, $this->http()->get($this->base.str_replace('/dl/7', '/dl/8', $path))->status());
        $this->assertSame('go', $this->http()->get($this->base.'/lane/go/resources?kind=simple')->json('lane'));
    }
}
