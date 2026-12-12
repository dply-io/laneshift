<?php

namespace Tests\Feature;

use GuzzleHttp\Cookie\CookieJar;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

/**
 * Every /lane/node/... endpoint the demo pages call, checked against what Laravel itself answers or accepts.
 * Needs the whole stack with the AdonisJS lane (`./run.sh` on Node >= 24); skipped otherwise.
 */
class NodeLaneParityTest extends TestCase
{
    private string $base;

    private CookieJar $jar;

    private string $csrf = '';

    protected function setUp(): void
    {
        parent::setUp();
        $this->base = rtrim(getenv('LANESHIFT_URL') ?: 'http://localhost:8080', '/');
        if (! @fopen($this->base.'/__laneshift/health', 'r') || ! in_array('node', (array) Http::get($this->base.'/__laneshift/fallback')->json('lanes'), true)) {
            $this->markTestSkipped("no stack with the node lane at {$this->base} (run ./run.sh)");
        }
        $this->jar = new CookieJar;
        $this->http()->get('/lane/php/shop')->throw();
        $this->csrf = $this->http()->get('/lane/php/session')->json('csrf_token');
        $this->http()->asForm()->post('/login', ['_token' => $this->csrf, 'email' => 'demo@example.com', 'password' => 'password']);
        $session = $this->http()->get('/lane/php/session')->json();
        $this->assertTrue($session['authenticated'], 'demo user could not log in');
        $this->csrf = $session['csrf_token'];
    }

    private function http()
    {
        return Http::baseUrl($this->base)->withOptions(['cookies' => $this->jar, 'allow_redirects' => false])
            ->withHeaders(array_filter(['X-CSRF-TOKEN' => $this->csrf, 'Accept' => 'application/json']));
    }

    /** The same request to both lanes: same status, same body apart from the lane's name and `$ignore`. */
    private function same(string $method, string $path, array $data = [], array $ignore = []): Response
    {
        $out = [];
        foreach (['php', 'node'] as $l) {
            $r = $this->http()->{$method}("/lane/$l$path", $data);
            $this->assertSame($l, $r->header('X-Served-By'), "$l $path served by");
            $json = Arr::except($r->json() ?? [], ['lane', ...$ignore]);
            $out[$l] = [$r->status(), str_replace(["\\/lane\\/$l\\/", "/lane/$l/"], '/lane/L/', json_encode($json))];
        }
        $this->assertSame($out['php'], $out['node'], "$method $path ".json_encode($data));

        return $r;
    }

    public function test_session_products_search_and_exports(): void
    {
        $this->same('get', '/session');
        $this->same('get', '/products?limit=7', [], ['ms', 'source']);
        $this->same('get', '/search?q=lamp&limit=5', [], ['ms']);
        $this->same('get', '/search?q=%25', [], ['ms']);
        $this->same('get', '/api/products?q=brass');
        $this->assertSame($this->http()->get('/lane/php/api/products?q=lamp')->body(), $this->http()->get('/lane/node/api/v2/products?q=lamp')->body());
        foreach (['/export/products.csv', '/export/products.json'] as $path) {
            $node = $this->http()->get("/lane/node$path");
            $php = $this->http()->get("/lane/php$path");
            $this->assertSame('node', $node->header('X-Served-By'));
            $this->assertSame(str_replace('"lane":"php"', '"lane":"node"', $php->body()), $node->body(), $path);
        }
    }

    public function test_resources_and_every_pagination_kind(): void
    {
        foreach (['length&per_page=2', 'length&per_page=2&page=5', 'length&per_page=2&page=15', 'length&per_page=2&page=30', 'length&per_page=50&page=9', 'simple&per_page=3&page=2', 'cursor&per_page=2'] as $q) {
            $this->same('get', "/products/page?kind=$q");
        }
        $next = $this->http()->get('/lane/php/products/page?kind=cursor&per_page=2')->json('meta.next_cursor');
        $page2 = $this->same('get', "/products/page?kind=cursor&per_page=2&cursor=$next");
        $this->same('get', '/products/page?kind=cursor&per_page=2&cursor='.$page2->json('meta.prev_cursor'));
    }

    public function test_validation_answers_as_laravel(): void
    {
        $good = ['name' => 'Widget', 'email' => 'new@example.com', 'age' => 30, 'password' => 'secret-pw', 'password_confirmation' => 'secret-pw', 'role' => 'buyer', 'tos' => true, 'tags' => ['a', 'b_2']];
        $cases = [
            $good,
            [],
            ['name' => 'ab', 'email' => 'demo@example.com', 'age' => 12, 'password' => 'short', 'password_confirmation' => 'other', 'role' => 'admin', 'tos' => false, 'tags' => ['ok', 'not ok', 'far-too-long-tag']],
            ['name' => '  ', 'email' => 'nope', 'age' => 'abc', 'password' => '        ', 'role' => '', 'tos' => 'on', 'tags' => 'x'],
            ['name' => 12345, 'email' => 7, 'age' => '30', 'password' => 123456789, 'role' => 'seller', 'tos' => 'yes', 'tags' => []],
            ['name' => str_repeat('é', 41), 'age' => 30.5, 'tos' => 1, 'tags' => ['a', 'b', 'c', 'd', 'e'], 'extra' => 1] + $good,
            ['age' => null, 'tags' => [null, '', 'ümlaut']] + $good,
        ];
        foreach ($cases as $case) {
            $this->same('post', '/validate', $case);
        }
    }

    public function test_signed_urls_crypt_cookies_and_hashes_cross_over(): void
    {
        foreach ([['php', 'node'], ['node', 'php']] as [$from, $to]) {
            $url = $this->http()->get("/lane/$from/signed/link", ['ttl' => 60, 'name' => "a&c'(1).txt"])->json('url');
            $this->assertTrue($this->http()->post("/lane/$to/signed/verify", ['url' => $url])->json('valid'), "$from link, $to verify");
            $this->assertFalse($this->http()->post("/lane/$to/signed/verify", ['url' => $url.'0'])->json('valid'));
            $path = substr($url, strlen($this->base));
            $this->assertSame(200, $this->http()->get($path)->status(), "$from link downloads");
            $this->assertSame(403, $this->http()->get(str_replace('report', 'x', $path).'0')->status());

            $payload = $this->http()->post("/lane/$from/crypt/encrypt", ['text' => 'héllo / <world>'])->json('payload');
            $this->assertSame('héllo / <world>', $this->http()->post("/lane/$to/crypt/decrypt", ['payload' => $payload])->json('text'));

            $this->http()->post("/lane/$from/crypt/cookie", ['value' => "from $from"])->throw();
            $this->assertSame("from $from", $this->http()->get("/lane/$to/crypt/cookie")->json('value'));

            $hash = $this->http()->post("/lane/$from/hash/make", ['plain' => 'correct horse'])->json('hash');
            $this->assertStringStartsWith('$2y$', $hash);
            $this->same('post', '/hash/check', ['plain' => 'correct horse', 'hashed' => $hash]);
            $this->same('post', '/hash/check', ['plain' => 'wrong', 'hashed' => $hash]);
        }
        $this->assertSame(422, $this->http()->post('/lane/node/crypt/decrypt', ['payload' => 'nonsense'])->status());
    }

    public function test_cache_lock_queue_and_csrf_are_shared(): void
    {
        $this->same('post', '/csrf');
        $this->assertSame(419, $this->http()->replaceHeaders(['X-CSRF-TOKEN' => 'wrong'])->post('/lane/node/csrf')->status());
        foreach ([['node', 'php'], ['php', 'node']] as [$writer, $reader]) {
            $value = "$writer ".bin2hex(random_bytes(4));
            $this->http()->post("/lane/$writer/cache", ['key' => 'parity', 'value' => $value])->throw();
            $this->assertSame($value, $this->http()->get("/lane/$reader/cache?key=parity")->json('value'));
            $this->http()->post("/lane/$writer/cache/forget", ['key' => 'remember'])->throw();
            $this->assertFalse($this->http()->get("/lane/$writer/cache/remember")->json('hit'));
            $this->assertSame($writer, $this->http()->get("/lane/$reader/cache/remember")->json('value.computed_by'));

            // one holds the lock, the other is refused
            $cookies = ['cookies' => $this->jar];
            $head = ['X-CSRF-TOKEN' => $this->csrf];
            $out = Http::pool(fn ($pool) => [
                $pool->as('held')->withOptions($cookies)->withHeaders($head)->post("{$this->base}/lane/$writer/lock", ['hold_ms' => 1500]),
                $pool->as('refused')->withOptions($cookies + ['delay' => 500])->withHeaders($head)->post("{$this->base}/lane/$reader/lock"),
            ]);
            $this->assertTrue($out['held']->json('acquired'), "$writer lock");
            $this->assertFalse($out['refused']->json('acquired'), "$reader saw $writer's lock");
        }

        foreach ([['node', 'php'], ['node', 'node'], ['php', 'node']] as [$from, $to]) {
            $note = 'parity '.bin2hex(random_bytes(4));
            $this->http()->post("/lane/$from/queue", ['target' => $to, 'note' => $note])->throw();
            $row = null;
            for ($i = 0; $i < 60 && ! $row; $i++) {
                usleep(250_000);
                $q = (new \PDO('sqlite:'.database_path('database.sqlite')))->prepare('SELECT ran_in FROM lane_events WHERE payload LIKE ?');
                $q->execute(["%$note%"]);
                $row = $q->fetch(\PDO::FETCH_OBJ) ?: null;
            }
            $this->assertSame($to, $row?->ran_in, "$from pushed to $to");
        }
    }

    public function test_sanctum_tokens_work_in_both_directions(): void
    {
        foreach ([['node', 'php'], ['php', 'node']] as [$from, $to]) {
            $token = $this->http()->post("/lane/$from/tokens", ['abilities' => ['read']])->throw()->json('token');
            $bearer = Http::baseUrl($this->base)->withToken($token);
            $this->assertSame('token', $bearer->get("/lane/$to/whoami")->json('who.auth'));
            $this->assertSame(200, $bearer->get("/lane/$to/protected?ability=read")->status());
            $this->assertSame(403, $bearer->get("/lane/$to/protected?ability=write")->status());
            $this->assertSame(200, $bearer->get("/lane/$to/me")->status());
            $this->assertSame(['message' => 'Invalid ability provided.'], $bearer->get("/lane/$to/me/export")->json());
        }
        $this->assertSame(401, Http::baseUrl($this->base)->withToken('1|nope')->get('/lane/node/me')->status());
    }

    public function test_flags_canary_maintenance_and_rate_limit(): void
    {
        foreach ([true, false] as $on) {
            $this->http()->post('/lane/node/features', ['name' => 'dark-banner', 'enabled' => $on, 'percentage' => 50, 'users' => ['9']])->throw();
            $this->same('get', '/flags', [], ['routes']);
        }
        $this->http()->post('/lane/node/canary/set', ['path' => '/demo/canary-live/hit', 'percent' => 33])->throw();
        $this->same('get', '/canary/state?path=/demo/canary-live/hit');
        $this->http()->post('/lane/node/canary/set', ['path' => '/demo/canary-live/hit', 'percent' => 20])->throw();

        try {
            $this->assertTrue($this->http()->post('/lane/node/maintenance/down')->json('down'));
            $this->same('get', '/maintenance?path=search');
            $this->assertSame(503, $this->http()->get('/lane/node/products')->status());
        } finally {
            $this->http()->post('/lane/node/maintenance/up')->throw();
        }

        $this->http()->delete('/lane/node/limited')->throw();
        $codes = array_map(fn () => $this->http()->get('/lane/node/limited')->status(), range(1, 6));
        $this->assertSame([200, 200, 200, 200, 200, 429], $codes);
        $this->assertGreaterThan(0, $this->http()->get('/lane/node/limited')->json('retry_after'));
    }

    public function test_storage_and_presign(): void
    {
        $png = base64_decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==');
        $up = $this->http()->attach('file', $png, 'x.txt')->post('/lane/node/upload')->throw()->json();
        $this->assertStringEndsWith('.png', $up['stored_as']);
        try {
            $path = substr($up['signed_url_60s'], strpos($up['signed_url_60s'], '/lane/'));
            $this->assertSame($png, $this->http()->get($path)->body());
            $this->assertSame(403, $this->http()->get($path.'0')->status());
            $this->assertContains($up['stored_as'], array_column($this->http()->get('/lane/php/uploads')->json('files'), 'path'));
            $this->assertSame(422, $this->http()->attach('file', 'not an image', 'x.png')->post('/lane/node/upload')->status());
        } finally {
            $this->http()->post('/lane/node/uploads/delete?path='.$up['stored_as'])->throw();
        }
        // SigV4 is deterministic for one timestamp: retry if the second ticked between the two calls
        for ($i = 0; $i < 5; $i++) {
            [$php, $node] = array_map(fn ($l) => $this->http()->get("/lane/$l/s3/presign?path=a/b c.txt")->json('url'), ['php', 'node']);
            if ($php === $node) {
                break;
            }
        }
        $this->assertSame($php, $node);
    }

    public function test_broadcast_from_laravel_is_accepted_by_the_node_receiver(): void
    {
        $r = $this->http()->post('/lane/php/broadcast/signed', ['receiver' => 'node', 'channel' => 'demo.public', 'event' => 'ping', 'message' => 'hi']);
        $this->assertSame(200, $r->status(), $r->body());
        $this->assertTrue($r->json('delivery.signature_ok'));
        $this->same('post', '/broadcast/auth', ['receiver' => 'node', 'channel_name' => 'bad', 'socket_id' => '1.2']);
        $auth = ['channel_name' => 'presence-demo.room', 'socket_id' => '1.2'];
        $this->assertSame(
            $this->http()->post('/lane/php/broadcast/signed/auth', ['receiver' => 'node'] + $auth)->json('auth'),
            $this->http()->post('/lane/node/broadcast/auth', $auth)->json('auth'),
        );
        $this->assertTrue($this->http()->post('/lane/node/broadcast', ['channel' => 'demo.public', 'event' => 'ping', 'message' => 'x'])->json('delivery.signature_ok'));
    }

    /** Errors, old input and the toast are written into the Laravel session by one lane and shown by the other. */
    public function test_inertia_flash_crosses_the_session(): void
    {
        $this->http()->get('/demo/inertia/start');
        $version = $this->http()->withHeaders(['X-Inertia' => 'true'])->get('/lane/node/inertia')->header('X-Inertia-Location');
        $this->assertNotSame('', $version, 'a stale version must answer 409');
        preg_match('#"version":"([0-9a-f]+)"#', $this->http()->replaceHeaders(['Accept' => 'text/html'])->get('/demo/inertia')->body(), $m);
        $inertia = fn () => $this->http()->withHeaders(['X-Inertia' => 'true', 'X-Inertia-Version' => $m[1]]);
        $this->same('get', '/inertia', [], ['version', 'props']);

        $this->assertSame(302, $inertia()->post('/lane/node/inertia/items', ['name' => 'ab', 'qty' => 200])->status());
        $props = $inertia()->get('/demo/inertia')->json('props');
        $this->assertSame('The name field must be at least 3 characters.', $props['errors']['name'] ?? null, 'php reads node errors');
        $this->assertSame('ab', $props['old']['name'] ?? null);
        $this->assertSame([], $inertia()->get('/demo/inertia')->json('props.errors'), 'flashed once');

        $this->assertSame(302, $inertia()->post('/lane/node/inertia/items', ['name' => 'From node', 'qty' => 2])->status());
        $this->assertSame('Added From node (node lane)', $inertia()->get('/demo/inertia')->json('flash.toast'));

        $inertia()->replaceHeaders(['Accept' => 'text/html'])->post('/demo/inertia/items', ['name' => 'x', 'qty' => 1]);
        $this->assertSame('The name field must be at least 3 characters.', $inertia()->get('/lane/node/inertia')->json('props.errors.name'), 'node reads php errors');
        $this->assertSame(302, $inertia()->replaceHeaders(['Accept' => 'text/html'])->post('/demo/inertia/items', ['name' => 'From php', 'qty' => 4])->status());
        $page = $inertia()->get('/lane/node/inertia')->json();
        $this->assertSame('Added From php (php lane)', $page['flash']['toast']);
        $this->assertContains('From node', array_column($page['props']['items'], 'name'));
    }
}
