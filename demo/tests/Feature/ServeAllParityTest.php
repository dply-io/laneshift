<?php

namespace Tests\Feature;

use App\Support\ServeMatrix;
use GuzzleHttp\Cookie\CookieJar;
use GuzzleHttp\Cookie\SetCookie;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Tests\TestCase;

/**
 * Fetches EVERY page (demo menu, exported shells, shop, site, docs) and every file those pages load, once per lane, the way
 * one visitor would (lane cookie), and checks who answered, content type, cache policy and bytes against PHP.
 * Needs a stack from demo/run.sh; skipped otherwise:
 *   LANESHIFT_TEST_BASE=http://127.0.0.1:8080 php artisan test --filter=ServeAllParityTest
 */
class ServeAllParityTest extends TestCase
{
    private string $base;

    private const TYPES = ['css' => 'text/css', 'js' => 'text/javascript', 'svg' => 'image/svg+xml', 'json' => 'application/json', 'png' => 'image/png', 'woff2' => 'font/woff2', 'ico' => 'image/'];

    protected function setUp(): void
    {
        parent::setUp();
        $this->base = rtrim((string) getenv('LANESHIFT_TEST_BASE'), '/');
        if ($this->base === '') {
            $this->markTestSkipped('set LANESHIFT_TEST_BASE to a running stack (demo/run.sh)');
        }
    }

    /** @return list<string> */
    private function pages(): array
    {
        $menu = collect(config('demo-pages.pages'))->flatMap(fn ($p) => [$p['href'], ...array_values($p['variants'] ?? [])]);
        $dist = base_path('../docs/.vitepress/dist');
        $docs = collect(\Illuminate\Support\Facades\File::allFiles($dist))->filter(fn ($f) => $f->getExtension() === 'html' && $f->getFilename() !== '404.html')
            ->map(fn ($f) => '/docs/'.preg_replace('#(^|/)index$#', '$1', Str::beforeLast($f->getRelativePathname(), '.html')));
        $this->assertGreaterThan(10, $docs->count(), 'docs are not built');

        return $menu->merge(array_keys(ServeMatrix::PAGES))->merge(['/', '/site/', '/docs', '/login', '/shop', '/shop?q=a&page=2', '/cart', '/demo/bench/results.json'])
            ->merge($docs)->merge(['/shared/header.js', '/shared/lane-switch.js', '/shared/select.js', '/checkout', '/order/1'])->unique()->values()->all();
    }

    /** Every lane the proxy knows, php first. */
    private function lanes(): array
    {
        static $lanes;

        return $lanes ??= array_values(array_unique(['php', ...Http::get($this->base.'/__laneshift/fallback')->json('lanes')]));
    }

    /** null = this visitor's lane answers; else [lane, pinned] */
    private function fixedLane(string $path): ?array
    {
        if (preg_match('#^/lane/([a-z0-9_-]+)/#', $path, $m) && in_array($m[1], $this->lanes(), true) && $m[1] !== 'php') {
            return [$m[1], false];
        }
        foreach ([...ServeMatrix::PINNED, ['/livewire*', 'any', '']] as [$glob, $methods]) {
            if (in_array($methods, ['any', 'GET'], true) && Str::is($glob, $path)) {
                return ['php', true];
            }
        }

        return null;
    }

    private function norm(string $h): string
    {
        $h = LaneParityTest::normalize($h);
        $h = preg_replace('#data-csrf="[^"]*"#', 'data-csrf="X"', $h); // /demo/livewire: @livewireScripts carries the CSRF token

        return preg_replace(['#\s*aria-current="(true|page)"#', '#\s+>#'], ['', '>'], $h);
    }

    private function visitor(string $lane, bool $login = true): CookieJar
    {
        $jar = new CookieJar;
        $jar->setCookie(new SetCookie(['Name' => 'laneshift_lane', 'Value' => $lane, 'Domain' => parse_url($this->base, PHP_URL_HOST), 'Path' => '/']));
        if (! $login) {
            return $jar; // the first exported page sends them through /lane/boot and back
        }
        $form = Http::withOptions(['cookies' => $jar])->get($this->base.'/login');
        preg_match('#name="_token" value="([^"]+)"#', $form->body(), $m);
        Http::withOptions(['cookies' => $jar])->asForm()->post($this->base.'/login', ['_token' => $m[1] ?? '', 'email' => 'demo@example.com', 'password' => 'password'])->throw();

        return $jar;
    }

    private function fetch(CookieJar $jar, string $path)
    {
        return Http::timeout(120)->withOptions(['cookies' => $jar])->get($this->base.$path); // artisan-backed pages are slow
    }

    /** Same-origin files a page or stylesheet loads. */
    private function assets(string $from, string $body): array
    {
        $re = str_ends_with($from, '.css') ? '#url\(\s*["\']?([^"\')]+)#' : '#<(?:link|script|img)\b[^>]*?\s(?:href|src)="([^"]+)"#';
        preg_match_all($re, $body, $m);
        $out = [];
        foreach ($m[1] as $u) {
            $u = str_replace($this->base.'/', '/', preg_replace('/[#?].*$/', '', html_entity_decode($u))); // @vite writes absolute URLs
            if ($u === '' || preg_match('#^(data:|https?:|//)#', $u)) {
                continue;
            }
            $dir = str_ends_with($from, '/') ? $from : Str::beforeLast($from, '/').'/';
            $abs = str_starts_with($u, '/') ? $u : $dir.$u;
            do {
                $abs = preg_replace(['#/\./#', '#/[^/]+/\.\./#'], '/', $abs, 1, $n);
            } while ($n);
            if (preg_match('#\.[a-z0-9]+$#i', $abs)) {
                $out[] = $abs;
            }
        }

        return $out;
    }

    public function test_every_page_and_file_works_in_every_lane(): void
    {
        $baseline = [];
        $errors = [];
        $phpOwn = ['/demo/', '/favicon.ico', '/robots.txt', '/build/']; // under lane=php these come from public/ via php -S, not Laravel
        foreach (collect([false, true])->crossJoin($this->lanes()) as [$login, $lane]) {
            $who = $login ? 'user' : 'guest';
            $jar = $this->visitor($lane, $login);
            $queue = $this->pages();
            $seen = array_flip($queue);
            for ($i = 0; $i < count($queue); $i++) {
                $path = $queue[$i];
                $p = parse_url($path, PHP_URL_PATH);
                $r = $this->fetch($jar, $path);
                $fail = function (string $why) use (&$errors, $lane, $who, $path) {
                    $errors[] = "[$lane $who] $path: $why";
                };
                if ($r->status() !== 200) {
                    $fail('HTTP '.$r->status().' from '.$r->header('X-Laneshift-Lane'));

                    continue;
                }
                $fixed = $this->fixedLane($p);
                $want = $fixed[0] ?? $lane;
                $served = $r->header('X-Laneshift-Lane');
                $served === $want || $fail("answered by $served, want $want (pinned: ".$r->header('X-Laneshift-Pinned').')');
                str_contains($r->header('Server-Timing'), 'lane;desc="'.$served.'"') || $fail('Server-Timing does not mirror the lane');
                ! ($fixed[1] ?? false) || $r->header('X-Laneshift-Pinned') !== '' || $fail('pinned without a reason');

                $type = $r->header('Content-Type');
                $ext = strtolower(pathinfo($p, PATHINFO_EXTENSION));
                if (isset(self::TYPES[$ext])) {
                    str_starts_with($type, self::TYPES[$ext]) || ($ext === 'js' && str_starts_with($type, 'application/javascript')) || $fail("content type $type");
                } elseif ($ext === '') {
                    str_starts_with($type, 'text/html') || $fail("content type $type");
                }
                $exported = isset(ServeMatrix::PAGES[$p]) || preg_match('#^/(cart|checkout|shop|order)(/|$)#', $p);
                if ($want !== 'php' && $fixed === null) {
                    $cache = $r->header('Cache-Control');
                    if (preg_match('#^/(assets|docs/assets|build/assets)/#', $p)) {
                        str_contains($cache, 'immutable') || $fail("cache-control $cache");
                    } else {
                        str_contains($cache, 'no-cache') || str_contains($cache, 'no-store') || $fail("cache-control $cache");
                    }
                }
                if (str_starts_with($type, 'text/html')) {
                    // the docs' SharedHeader.vue renders #lsh and adds header.js after hydration
                    preg_match('#(shared/header|lane-switch)[\w-]*\.js|class="vp-raw"><header id="lsh"#', $r->body()) || $fail('no lane switch on this page');
                }
                if ($fixed === null) {
                    $body = $p === '/shared/demo-pages.json' ? json_encode($r->json()) : ($exported ? $this->norm($r->body()) : $r->body());
                    if ($p === '/demo/inertia') { // same shell; each lane puts its own Inertia data and Vite tags in it (FrameworkPagesParityTest compares props)
                        $body = preg_replace('#</figure>\s*</header>.*?<nav class="pnav"#s', '', $this->norm($r->body()), 1, $cut);
                        $cut === 1 || $fail('no page shell');
                        $body = preg_replace('#<script data-inertia-devtools-id[^>]*>.*?</script>#s', '', $body); // PHP adapter, debug only
                    }
                    $lane === 'php' ? $baseline[$who][$path] = $body : ($baseline[$who][$path] ?? null) === $body || $fail('body differs from PHP');
                }
                if (str_starts_with($type, 'text/html') || str_starts_with($type, 'text/css')) {
                    foreach ($this->assets($p, $r->body()) as $a) {
                        isset($seen[$a]) || ($seen[$a] = true) && $queue[] = $a;
                    }
                }
            }
            $this->assertGreaterThan(100, count($queue), 'crawl found too little');
        }
        $this->assertSame([], array_slice($errors, 0, 60), count($errors).' problems');
    }

    /** Pages fetch() more than the crawl can see: a GET route added later must answer the same in every lane. */
    public function test_no_get_route_disappears_in_a_lane(): void
    {
        $uris = collect(\Illuminate\Support\Facades\Route::getRoutes()->getRoutesByMethod()['GET'])->map(fn ($r) => '/'.ltrim($r->uri(), '/'))
            ->reject(fn ($u) => str_contains($u, '{') || Str::is(['/lane/*', '/livewire*'], $u))->values();
        $php = $this->visitor('php');
        $expected = $uris->mapWithKeys(fn ($u) => [$u => $this->fetch($php, $u)->status()]);
        $errors = [];
        foreach (array_diff($this->lanes(), ['php']) as $lane) {
            $jar = $this->visitor($lane);
            foreach ($uris as $u) {
                $r = $this->fetch($jar, $u);
                // PHP answering means the lane choice did not matter (some artisan pages vary between calls)
                if ($r->status() !== $expected[$u] && $r->header('X-Laneshift-Lane') !== 'php') {
                    $errors[] = "[$lane] $u: {$r->status()}, php answers {$expected[$u]}";
                }
            }
        }
        $this->assertSame([], $errors);
    }

    public function test_one_visitors_choice_does_not_change_anothers(): void
    {
        $rust = $this->visitor('rust');
        $this->assertSame('rust', $this->fetch($rust, '/')->header('X-Laneshift-Lane'));
        $this->assertSame('php', Http::get($this->base.'/')->header('X-Laneshift-Lane'));
        $this->assertSame('cookie', $this->fetch($rust, '/__laneshift/fallback')->json('source'));
    }
}
