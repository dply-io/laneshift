<?php

namespace Tests\Feature;

use GuzzleHttp\Cookie\CookieJar;
use GuzzleHttp\Cookie\SetCookie;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * /demo/contracts, /demo/inertia and /demo/livewire under each fallback lane, against a running stack (demo/run.sh).
 * The lane is picked per visitor with the laneshift_lane cookie, so it touches nobody else:
 *   LANESHIFT_TEST_BASE=http://127.0.0.1:8080 vendor/bin/phpunit --filter=FrameworkPages
 */
class FrameworkPagesParityTest extends TestCase
{
    private string $base;

    private CookieJar $jar;

    protected function setUp(): void
    {
        parent::setUp();
        if (! getenv('LANESHIFT_TEST_BASE')) {
            $this->markTestSkipped('needs a running stack (demo/run.sh): set LANESHIFT_TEST_BASE');
        }
        $this->base = rtrim(getenv('LANESHIFT_TEST_BASE'), '/');
        $this->jar = new CookieJar;
    }

    private function http()
    {
        return Http::withOptions(['cookies' => $this->jar])->timeout(30);
    }

    private function csrf(): string
    {
        preg_match('#name="csrf-token" content="([^"]+)"#', $this->http()->get($this->base.'/demo/home')->body(), $m);

        return $m[1];
    }

    /** A new visitor whose lane switch (the laneshift_lane cookie) is set to $lane. */
    private function switchTo(string $lane): void
    {
        $this->jar = new CookieJar;
        $this->jar->setCookie(new SetCookie(['Name' => 'laneshift_lane', 'Value' => $lane, 'Domain' => parse_url($this->base, PHP_URL_HOST), 'Path' => '/']));
    }

    /** @return array the Inertia page object embedded in the HTML */
    private function inertiaPage(string $html): array
    {
        $this->assertSame(1, preg_match('#<script data-page="app" type="application/json">(.*?)</script>|data-page="([^"]*)"#s', $html, $m), 'no Inertia page object');

        return json_decode(isset($m[2]) ? html_entity_decode($m[2], ENT_QUOTES) : $m[1], true);
    }

    public function test_pages_under_each_fallback_lane(): void
    {
        $data = [];
        $rails = in_array('rails', (array) \Illuminate\Support\Facades\Http::get($this->base.'/__laneshift/fallback')->json('lanes'), true);
        foreach (['php', 'rust', 'go', ...($rails ? ['rails'] : [])] as $lane) {
                $this->switchTo($lane);

                // contracts: shell and code panels from the lane, matrix and break from PHP
                $r = $this->http()->get($this->base.'/demo/contracts');
                $this->assertSame([200, $lane], [$r->status(), $r->header('X-Laneshift-Lane')], "$lane contracts");
                foreach (['find', 'list', 'create'] as $op) {
                    $r = $this->http()->get($this->base."/demo/contracts/data?op=billing.invoice.$op");
                    $this->assertSame($lane, $r->header('X-Laneshift-Lane'), "$lane data $op");
                    $data[$op] ??= $r->json();
                    $this->assertNotEmpty($r->json('rust'));
                    $this->assertSame($data[$op], $r->json(), "$lane data $op differs from php");
                }
                $this->assertSame(404, $this->http()->get($this->base.'/demo/contracts/data?op=../x')->status());
                $r = $this->http()->withHeaders(['X-CSRF-TOKEN' => $this->csrf(), 'Accept' => 'application/json'])->post($this->base.'/demo/contracts/break', ['change' => 'rename']);
                $this->assertSame([200, 'php', 1], [$r->status(), $r->header('X-Laneshift-Lane'), $r->json('exit')], "$lane break");

                // inertia: page object from the lane, assets load, its POST goes to the same lane
                $r = $this->http()->get($this->base.'/demo/inertia');
                $this->assertSame([200, $lane], [$r->status(), $r->header('X-Laneshift-Lane')], "$lane inertia");
                foreach (['<header id="lsh"', 'href="/demo/ui/ui.css"', 'class="ph-dio"', 'id="sb-lane">'.$lane.'<'] as $part) {
                    $this->assertStringContainsString($part, $r->body(), "$lane inertia shell");
                }
                $page = $this->inertiaPage($r->body());
                $this->assertSame('Demo/Items', $page['component']);
                $this->assertSame($lane, $page['props']['lane']);
                $base = $lane === 'php' ? '/demo/inertia' : "/lane/$lane/inertia";
                $this->assertSame($base, $page['props']['base']);
                preg_match('#src="([^"]*/build/assets/[^"]+\.js)"#', $r->body(), $m);
                $this->assertSame(200, $this->http()->get(str_starts_with($m[1], 'http') ? $m[1] : $this->base.$m[1])->status(), "$lane /build asset");
                $xsrf = urldecode($this->jar->getCookieByName('XSRF-TOKEN')->getValue());
                $name = "parity $lane ".bin2hex(random_bytes(2));
                $r = $this->http()->withHeaders(['X-XSRF-TOKEN' => $xsrf, 'X-Inertia' => 'true', 'X-Inertia-Version' => $page['version'], 'Referer' => $this->base.'/demo/inertia'])
                    ->post($this->base.$base.'/items', ['name' => $name, 'qty' => 2]);
                $this->assertSame(200, $r->status(), "$lane add item");
                $this->assertSame($lane, $r->header('X-Laneshift-Lane'), "$lane add item lane");
                $this->assertContains($name, array_column($r->json('props.items'), 'name'), "$lane item saved");

                if ($lane !== 'php') { // a POST without a session goes back to the page, never to the POST URL (405)
                    $r = Http::withHeaders(['X-Inertia' => 'true', 'X-Inertia-Version' => $page['version']])->post($this->base.$base.'/items', ['name' => 'no session', 'qty' => 1]);
                    $this->assertStringEndsWith('/demo/inertia/start?to='.$base, urldecode($r->header('X-Inertia-Location')), "$lane add without session");
                }

                // livewire: shell from the lane, the component's update answered by PHP
                $r = $this->http()->get($this->base.'/demo/livewire');
                $this->assertSame([200, $lane], [$r->status(), $r->header('X-Laneshift-Lane')], "$lane livewire");
                $f = $this->http()->get($this->base.'/demo/livewire/counter');
                $this->assertSame([200, 'php'], [$f->status(), $f->header('X-Laneshift-Lane')], "$lane counter fragment");
                preg_match('#wire:snapshot="([^"]*)"#', $f->body(), $snap);
                preg_match('#data-csrf="([^"]+)"#', $r->body(), $token);
                preg_match('#data-update-uri="([^"]+)"#', $r->body(), $uri);
                $u = $this->http()->withHeaders(['X-Livewire' => '1'])->post($this->base.parse_url($uri[1], PHP_URL_PATH), ['_token' => $token[1],
                    'components' => [['snapshot' => html_entity_decode($snap[1], ENT_QUOTES), 'updates' => (object) [], 'calls' => [['path' => '', 'method' => 'increment', 'params' => []]]]]]);
                $this->assertSame([200, 'php'], [$u->status(), $u->header('X-Laneshift-Lane')], "$lane livewire update");
                $this->assertSame(1, json_decode($u->json('components.0.snapshot'), true)['data']['count'], "$lane count");
            }
    }
}
