<?php

namespace Tests\Feature;

use App\Models\User;
use Illuminate\Foundation\Http\Middleware\PreventRequestForgery;
use Illuminate\Foundation\Http\Middleware\ValidateCsrfToken;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

/** What a stranger must not get from a public demo. In-process; storage is a throwaway directory. */
class PublicDemoHardeningTest extends TestCase
{
    use RefreshDatabase;

    private string $tmp;

    protected function setUp(): void
    {
        parent::setUp();
        $this->tmp = sys_get_temp_dir().'/laneshift-demo-'.uniqid();
        File::makeDirectory($this->tmp.'/laneshift', 0775, true);
        File::makeDirectory($this->tmp.'/framework', 0775, true);
        $this->app->useStoragePath($this->tmp);
    }

    protected function tearDown(): void
    {
        File::deleteDirectory($this->tmp);
        parent::tearDown();
    }

    public function test_the_exported_config_is_owner_only(): void
    {
        $this->artisan('demo:export-config')->assertSuccessful();

        clearstatcache();
        $this->assertSame(0600, fileperms(storage_path('laneshift/config.json')) & 0777);
    }

    public function test_the_route_map_page_shows_routes_and_no_secrets(): void
    {
        Process::fake();
        File::put(storage_path('laneshift/config.json'), json_encode([
            'routes' => [['path' => '/shown-route', 'lane' => 'go']],
            'disks' => ['s3' => ['secret' => 'S3-SECRET']],
            'broadcast' => ['secret' => 'BROADCAST-SECRET'],
            'console' => ['token' => 'CONSOLE-SECRET'],
        ]));

        $this->get('/demo/routes/data')->assertOk()->assertSee('shown-route')
            ->assertDontSee('S3-SECRET')->assertDontSee('BROADCAST-SECRET')->assertDontSee('CONSOLE-SECRET');
    }

    public function test_the_demo_console_token_exists_only_locally(): void
    {
        $this->assertNull(config('laneshift.console.token'));

        $was = $_SERVER['APP_ENV'] ?? null;
        $_SERVER['APP_ENV'] = 'local';
        try {
            $this->assertSame('demo', (require config_path('laneshift.php'))['console']['token']);
        } finally {
            $_SERVER['APP_ENV'] = $was;
        }
    }

    public function test_the_edge_log_hides_who_visited(): void
    {
        File::put(storage_path('laneshift/access.jsonl'), json_encode([
            'path' => '/shop', 'status' => 200, 'trace_id' => 't1', 'remote' => '203.0.113.9', 'user_agent' => 'SecretBrowser', 'query' => 'token=abc',
        ])."\n");

        $row = $this->getJson('/demo/edge/log')->assertOk()->json('rows.0');

        $this->assertSame(['path', 'status', 'trace_id'], array_keys($row));
    }

    public function test_a_stream_is_capped_at_ten_seconds_and_throttled(): void
    {
        // 3 ticks 5 s apart would be 15 s. In a child process: the stream closes every output buffer, PHPUnit's too.
        $body = Process::path(base_path())->run([PHP_BINARY, '-r', 'require "vendor/autoload.php"; $app = require "bootstrap/app.php";'
            .' $app->make(Illuminate\\Contracts\\Http\\Kernel::class)->handle(Illuminate\\Http\\Request::create("/lane/php/sse?count=3&interval=5000"))->sendContent();'])->output();
        $this->assertSame(2, substr_count($body, 'event: tick'), $body);

        for ($i = 0; $i < 20; $i++) {
            $this->get('/lane/php/sse?count=1&interval=50')->assertOk();
        }
        $this->get('/lane/php/sse?count=1&interval=50')->assertStatus(429);
    }

    public function test_the_artisan_endpoints_are_throttled(): void
    {
        Process::fake();
        for ($i = 0; $i < 30; $i++) {
            $this->get('/demo/doctor/data')->assertOk();
        }
        foreach (['/demo/doctor/data', '/demo/shadow/data', '/demo/ops/data', '/demo/routes/data', '/lane/php/doctor'] as $url) {
            $this->get($url)->assertStatus(429);
        }
    }

    public function test_a_stranger_cannot_take_the_site_down(): void
    {
        $this->postJson('/lane/php/maintenance/down', [], ['X-Laneshift-Demo' => '1'])->assertStatus(403);
        $this->postJson('/demo/ops/maintenance', ['down' => true])->assertStatus(403);
        $this->assertFileDoesNotExist(storage_path('framework/down'));
    }

    public function test_a_signed_in_visitor_can_take_the_site_down(): void
    {
        $this->actingAs(User::factory()->create())
            ->postJson('/lane/php/maintenance/down', [], ['X-Laneshift-Demo' => '1'])->assertOk();
        $this->assertFileExists(storage_path('framework/down'));
    }

    public function test_a_local_stack_needs_no_login_to_go_down(): void
    {
        $this->app['env'] = 'local';
        // outside the `testing` env Laravel checks CSRF again
        $this->withoutMiddleware([ValidateCsrfToken::class, PreventRequestForgery::class]);
        $this->postJson('/demo/ops/maintenance', ['down' => true])->assertOk()->assertJsonPath('down', true);
    }

    public function test_minting_a_token_needs_a_login(): void
    {
        $this->postJson('/lane/php/widgets/sanctum/mint')->assertStatus(401);

        User::factory()->create();
        $user = User::factory()->create();
        $id = $this->actingAs($user)->postJson('/lane/php/widgets/sanctum/mint')->assertOk()->json('id');
        $this->assertDatabaseHas('personal_access_tokens', ['id' => $id, 'tokenable_id' => $user->id]);
    }

    /** Everything that signs, decrypts or stores for whoever asks. The Rust and Go lanes gate their twins the same way. */
    private const PRIVATE = [
        ['GET', '/lane/php/cache'], ['POST', '/lane/php/cache'], ['POST', '/lane/php/cache/forget'], ['POST', '/lane/php/storage/put'],
        ['GET', '/lane/php/signed/link'], ['POST', '/lane/php/crypt/encrypt'], ['POST', '/lane/php/crypt/decrypt'], ['POST', '/lane/php/crypt/cookie'],
        ['POST', '/lane/php/storage/upload'], ['POST', '/lane/php/broadcast'], ['POST', '/lane/php/broadcast/event'],
        ['GET', '/lane/php/storage/s3'], ['GET', '/lane/php/s3/presign'],
    ];

    public function test_a_stranger_cannot_sign_decrypt_or_store(): void
    {
        Storage::fake('public');
        foreach (self::PRIVATE as [$method, $url]) {
            $r = $this->json($method, $url, [], ['X-Laneshift-Demo' => '1']);
            $this->assertSame([403, true], [$r->status(), $r->json('sign_in_required')], "$method $url");
        }
        // token mint and broadcast auth ask for a login of their own
        foreach (['/lane/php/upload', '/lane/php/tokens', '/lane/php/widgets/sanctum/mint', '/lane/php/broadcast/auth', '/lane/php/broadcast/signed/auth'] as $url) {
            $this->postJson($url, [], ['X-Laneshift-Demo' => '1'])->assertStatus(401);
        }
        $this->assertSame([], Storage::disk('public')->allFiles());
    }

    public function test_a_signed_in_visitor_or_a_local_stack_can(): void
    {
        Storage::fake('public');
        $this->actingAs(User::factory()->create())->postJson('/lane/php/crypt/encrypt', ['text' => 'hi'])->assertOk()->assertJsonStructure(['payload']);
        $this->app['auth']->forgetGuards();
        $this->app['env'] = 'local';
        $this->withoutMiddleware([ValidateCsrfToken::class, PreventRequestForgery::class]);
        $this->postJson('/lane/php/crypt/encrypt', ['text' => 'hi'])->assertOk();
    }
}
