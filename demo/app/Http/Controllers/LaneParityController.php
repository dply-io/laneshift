<?php

namespace App\Http\Controllers;

use App\Http\Middleware\LocalOrSignedIn;
use App\Models\Product;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\URL;
use Illuminate\Support\Str;
use Laneshift\Canary;
use Laneshift\Flags;
use Laneshift\Maintenance;
use Laneshift\RouteMap;

/**
 * The PHP lane's side of every /lane/<lane>/... endpoint the Rust and Go lanes serve beyond the base set in LaneController
 * (see demo/lanes/PARITY.md). Native Laravel everywhere. Where Rust and Go name or shape one thing differently the response
 * carries the union of both lanes' keys. PHP keeps no state between requests, so lane-side state (log ring, canary switch,
 * broadcast log, upload owners) lives in the Laravel cache (Redis), like the shared lane state.
 *
 * POSTs are CSRF-free but need either the lanes' `X-Laneshift-Demo: 1` header (a custom header forces a CORS preflight no
 * lane answers) or a valid X-CSRF-TOKEN.
 */
class LaneParityController extends Controller
{
    private const LOGS = 'laneshift:php-logs';

    private const FLAGS = ['new-checkout', 'dark-banner', 'lane-banner'];

    private const MAX_UPLOADS = 20;

    private function j(array $body, int $status = 200, array $headers = []): JsonResponse
    {
        return response()->json(['lane' => 'php'] + $body, $status, $headers);
    }

    /** 400 unless the request carries the demo header or a valid CSRF token. */
    private function guard(Request $r): ?JsonResponse
    {
        $csrf = (string) ($r->header('X-CSRF-TOKEN') ?: $r->header('X-XSRF-TOKEN'));
        if ($r->header('X-Laneshift-Demo') === '1' || ($csrf !== '' && hash_equals($r->session()->token(), $csrf))) {
            return null;
        }

        return $this->j(['error' => 'missing X-Laneshift-Demo header (or X-CSRF-TOKEN)'], 400);
    }

    // ---- info -------------------------------------------------------------------------------------

    /** Lane-visible facts for the pages that are PHP-side by nature (console, ops, doctor, routes, livewire). */
    public function info(Flags $flags)
    {
        $p = Maintenance::payload();

        return $this->j([
            'php' => PHP_VERSION, 'laravel' => app()->version(), 'server' => $_SERVER['LANESHIFT_PHP_SERVER'] ?? getenv('LANESHIFT_PHP_SERVER') ?: PHP_SAPI,
            'pid' => getmypid(), 'time' => now()->toIso8601String(), 'health' => 'ok', 'version' => app()->version(),
            'maintenance' => ['down' => $p !== null], 'flags' => array_keys($flags->all()),
            'routes' => count((array) config('laneshift.routes')), 'livewire_pinned' => true,
            'request_id' => request()->header('X-Laneshift-Request-Id'),
        ]);
    }

    /** Go's /lane/go/round3: storage disks and broadcast config. */
    public function round3()
    {
        return $this->j([
            'disks' => ['demo-public' => ['driver' => 'local', 'root' => Storage::disk('public')->path(''), 'visibility' => 'public'],
                'demo-private' => ['driver' => 'local', 'root' => Storage::disk('local')->path(''), 'visibility' => 'private']],
            'storage_root' => storage_path('app'), 'broadcast' => ['mode' => 'loopback'] + array_diff_key($this->pusher(), ['secret' => 1]),
        ]);
    }

    /** PHP cannot upgrade a connection (one request, one process); the proxy tunnels WebSockets to Rust and Go only. */
    public function ws()
    {
        return $this->j(['websocket' => false, 'reason' => 'the PHP lane cannot upgrade a connection (a request is a process); use rust or go, or SSE at /lane/php/sse'], 426);
    }

    // ---- export (Go: /export/products.{csv,json}) -------------------------------------------------

    public function exportJson()
    {
        $ps = Product::orderBy('id')->get();

        return $this->j(['count' => $ps->count(), 'products' => $ps->map(fn ($p) => $p->toApi() + ['description' => $p->description])->all()],
            200, ['Content-Disposition' => 'inline; filename="products.json"']);
    }

    public function exportCsv()
    {
        return response()->streamDownload(function () {
            $o = fopen('php://output', 'w');
            // not fputcsv: it quotes any field with a space, and the rust and go lanes only quote , " and newlines (byte-identical exports)
            $line = fn (array $f) => fwrite($o, implode(',', array_map(fn ($v) => strpbrk((string) $v, ",\"\r\n") === false ? $v : '"'.str_replace('"', '""', (string) $v).'"', $f))."\n");
            $line(['id', 'name', 'slug', 'price', 'stock', 'featured', 'tags', 'released']);
            foreach (Product::orderBy('id')->lazy() as $p) {
                $line([$p->id, $p->name, $p->slug, (string) $p->price, $p->stock, $p->featured ? 'true' : 'false',
                    implode('|', $p->tags ?? []), $p->released_at->format('Y-m-d')]);
            }
            fclose($o);
        }, 'products.csv', ['Content-Type' => 'text/csv; charset=utf-8', 'X-Served-By' => 'php']);
    }

    /** Go's /lane/go/resources: Resource::collection(paginate | simplePaginate | cursorPaginate) plus "lane". */
    public function resources(Request $r)
    {
        return app(Round3aController::class)->productsPage($r)->additional(['lane' => 'php']);
    }

    // ---- sanctum ----------------------------------------------------------------------------------

    private function tokensTable(): void
    {
        if (! Schema::hasTable('personal_access_tokens')) {
            DB::statement('CREATE TABLE IF NOT EXISTS personal_access_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, tokenable_type VARCHAR NOT NULL, tokenable_id INTEGER NOT NULL, name TEXT NOT NULL, token VARCHAR(64) NOT NULL UNIQUE, abilities TEXT, last_used_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)');
        }
    }

    /** Like HasApiTokens::createToken(): `<id>|<40 random chars><crc32b hex>`, stored as sha256, owned by the logged-in user. */
    public function tokens(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        if (! ($uid = Auth::id())) {
            return $this->j(['error' => 'log in to the shop first (demo@example.com / password): tokens belong to the logged-in user'], 401);
        }
        $this->tokensTable();
        $abilities = array_values(array_filter((array) $r->input('abilities', ['read']), 'is_string')) ?: ['read'];
        $name = (string) ($r->input('name') ?: 'php-lane-demo');
        $min = (int) ($r->input('minutes') ?: $r->input('expires_minutes'));
        $entropy = Str::random(40);
        $plain = $entropy.hash('crc32b', $entropy);
        $now = now()->utc()->format('Y-m-d H:i:s');
        $id = DB::table('personal_access_tokens')->insertGetId([
            'tokenable_type' => 'App\\Models\\User', 'tokenable_id' => $uid, 'name' => $name, 'token' => hash('sha256', $plain),
            'abilities' => json_encode($abilities), 'expires_at' => $min > 0 ? now()->utc()->addMinutes($min)->format('Y-m-d H:i:s') : null,
            'created_at' => $now, 'updated_at' => $now,
        ]);

        return $this->j(['token' => "$id|$plain", 'id' => $id, 'name' => $name, 'abilities' => $abilities,
            'note' => 'shown once; stored as sha256 in personal_access_tokens, same as Sanctum']);
    }

    /** Bearer `id|plain` (sha256, expiry, abilities) or the session user. Null = guest. */
    private function who(Request $r): ?array
    {
        if ($bearer = $r->bearerToken()) {
            [$id, $plain] = array_pad(explode('|', $bearer, 2), 2, '');
            $this->tokensTable();
            $t = ctype_digit($id) ? DB::table('personal_access_tokens')->find((int) $id) : null;
            if (! $t || ! hash_equals($t->token, hash('sha256', $plain)) || ($t->expires_at && $t->expires_at < now()->utc()->format('Y-m-d H:i:s'))) {
                return null;
            }
            $now = now()->utc()->format('Y-m-d H:i:s');
            DB::table('personal_access_tokens')->where('id', $t->id)->update(['last_used_at' => $now]);

            return ['auth' => 'token', 'user_id' => (int) $t->tokenable_id, 'token' => $t->name, 'token_id' => (int) $t->id,
                'abilities' => json_decode($t->abilities ?: '[]', true), 'last_used_at' => $now, 'via_session' => false];
        }
        if ($uid = Auth::id()) {
            return ['auth' => 'session', 'user_id' => $uid, 'abilities' => ['*'], 'via_session' => true];
        }

        return null;
    }

    private static function can(array $who, string $ability): bool
    {
        return in_array('*', $who['abilities'], true) || in_array($ability, $who['abilities'], true);
    }

    public function whoami(Request $r)
    {
        return $this->j(['who' => $this->who($r) ?? ['auth' => 'guest', 'user_id' => null]]);
    }

    /** Rust's /lane/rust/protected?ability= */
    public function protected(Request $r)
    {
        $need = (string) $r->query('ability', 'read');
        $who = $this->who($r);
        if (! $who) {
            return $this->j(['error' => 'Unauthenticated.', 'need' => $need], 401);
        }
        if (! self::can($who, $need)) {
            return $this->j(['error' => 'token lacks ability', 'need' => $need, 'who' => $who], 403);
        }

        return $this->j(['ok' => true, 'need' => $need, 'who' => $who]);
    }

    /** Go's /lane/go/me and /me/export (needs the `export` ability): Sanctum's own 401/403 messages. */
    public function me(Request $r, ?string $ability = null)
    {
        $who = $this->who($r);
        if (! $who) {
            return response()->json(['message' => 'Unauthenticated.'], 401);
        }
        if ($ability && ! self::can($who, $ability)) {
            return response()->json(['message' => 'Invalid ability provided.'], 403);
        }

        return $this->j(['user_id' => $who['user_id'], 'token_id' => $who['token_id'] ?? null, 'name' => $who['token'] ?? null,
            'abilities' => $who['abilities'], 'last_used_at' => $who['last_used_at'] ?? null, 'via_session' => $who['via_session']]);
    }

    public function meExport(Request $r)
    {
        return $this->me($r, 'export');
    }

    // ---- rate limit (5 per 30 s per client, Laravel RateLimiter) ----------------------------------

    private function limiter(Request $r): array
    {
        $ip = trim(explode(',', (string) $r->header('X-Forwarded-For'))[0]) ?: (string) $r->server('REMOTE_ADDR');

        return [md5('php-demo'.$ip), $ip];
    }

    /** Rust: /lane/rust/limited. Go: /lane/go/rate-limit. Union of both bodies; 429 past the limit. */
    public function limited(Request $r)
    {
        [$k, $ip] = $this->limiter($r);
        $max = 5;
        $ok = ! RateLimiter::tooManyAttempts($k, $max);
        $ok && RateLimiter::hit($k, 30);
        $retry = $ok ? null : RateLimiter::availableIn($k);
        $rem = RateLimiter::remaining($k, $max);

        return $this->j(['ok' => $ok, 'allowed' => $ok, 'limit' => $max, 'remaining' => $rem, 'retry_after' => $retry, 'attempts' => (int) RateLimiter::attempts($k),
            'redis_key' => config('cache.prefix').$k, 'client_ip' => $ip, 'php' => "RateLimiter::hit('php-demo', 30);"], $ok ? 200 : 429,
            ['X-RateLimit-Limit' => $max, 'X-RateLimit-Remaining' => $rem] + ($ok ? [] : ['Retry-After' => $retry]));
    }

    public function limitedReset(Request $r)
    {
        RateLimiter::clear($this->limiter($r)[0]);

        return $this->j(['cleared' => true]);
    }

    // ---- tracing + logs ---------------------------------------------------------------------------

    private function log(string $msg, array $ctx, array $fields = []): void
    {
        $line = ['time' => now()->toIso8601String(), 'level' => 'info', 'msg' => $msg, 'lane' => 'php'] + $ctx + $fields;
        Cache::put(self::LOGS, array_slice([...(array) Cache::get(self::LOGS, []), $line], -30), 3600);
    }

    private function trace(Request $r): array
    {
        $tp = (string) $r->header('traceparent');
        $in = preg_match('/^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$/', $tp, $m) && $m[1] !== str_repeat('0', 32) ? $m : null;
        $rid = (string) $r->header('X-Laneshift-Request-Id');
        $rid = preg_match('/^[A-Za-z0-9._-]{8,64}$/', $rid) ? $rid : (string) Str::uuid();
        $traceId = $in[1] ?? bin2hex(random_bytes(16));
        $span = bin2hex(random_bytes(8));

        return ['request_id' => $rid, 'trace_id' => $traceId, 'span_id' => $span, 'parent_span_id' => $in[2] ?? null,
            'traceparent_out' => "00-$traceId-$span-".($in[3] ?? '01'), 'sampled' => (hexdec($in[3] ?? '01') & 1) === 1];
    }

    public function traceInfo(Request $r)
    {
        $t = $this->trace($r);
        $this->log('trace probe', ['request_id' => $t['request_id'], 'trace_id' => $t['trace_id'], 'span_id' => $t['span_id']], ['note' => 'handler log line']);

        return $this->j($t + ['traceparent' => $t['traceparent_out'], 'incoming_traceparent' => $r->header('traceparent'),
            'received' => ['x-laneshift-request-id' => $r->header('X-Laneshift-Request-Id'), 'traceparent' => $r->header('traceparent'), 'x-laneshift-lane' => $r->header('X-Laneshift-Lane')],
            'otlp_export' => false], 200, ['X-Laneshift-Request-Id' => $t['request_id'], 'traceparent' => $t['traceparent_out']]);
    }

    public function logs(Request $r)
    {
        $l = (array) Cache::get(self::LOGS, []);
        if ($rid = $r->query('request_id')) {
            $l = array_values(array_filter($l, fn ($x) => ($x['request_id'] ?? null) === $rid));
        }

        return $this->j(['logs' => $l, 'lines' => array_reverse($l)]);
    }

    // ---- flags + maintenance ----------------------------------------------------------------------

    private function featureRows(Flags $flags): array
    {
        $user = Auth::id();

        return array_map(function ($n) use ($flags, $user) {
            $f = $flags->get($n);

            return ['name' => $n, 'exists' => $f !== null, 'enabled' => $f['enabled'] ?? false, 'percentage' => $f['percentage'] ?? 0, 'users' => $f['users'] ?? [],
                'lanes' => $f['lanes'] ?? [], 'on_for_you' => $flags->enabled($n, $user), 'your_bucket' => $user ? Flags::bucket($n, (string) $user) : null,
                'value' => $f, 'active' => $flags->enabled($n, $user), 'cache_key' => config('cache.prefix').Flags::PREFIX.$n];
        }, array_values(array_unique([...self::FLAGS, ...array_keys($flags->all())])));
    }

    /** Go: /lane/go/features, Rust: /lane/rust/flags. */
    public function features(Flags $flags)
    {
        $rows = $this->featureRows($flags);

        return $this->j(['user_id' => Auth::id() === null ? '' : (string) Auth::id(), 'banner' => $flags->enabled('lane-banner', Auth::id()),
            'redis_hash' => config('cache.prefix').Flags::PREFIX.'*', 'flags' => $rows]);
    }

    public function setFeature(Request $r, Flags $flags)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        $name = (string) $r->input('name');
        $pct = $r->input('percentage', 100);
        if (! in_array($name, self::FLAGS, true) || ! is_numeric($pct) || $pct < 0 || $pct > 100) {
            return $this->j(['error' => 'unknown flag or percentage outside 0..100', 'flags' => self::FLAGS], 422);
        }
        $flags->set($name, ['enabled' => $r->boolean('enabled'), 'percentage' => (int) $pct, 'users' => array_map('strval', (array) $r->input('users', []))]);

        return $this->features($flags);
    }

    /** Go: /lane/go/maintenance, Rust: /lane/rust/maintenance?path= . */
    public function maintenance(Request $r)
    {
        $p = Maintenance::payload();
        $probe = (string) $r->query('path', 'search');
        $d = $p === null ? null : Maintenance::decide($probe, $p);

        return $this->j(['down' => $p !== null, 'file' => Maintenance::file(), 'retry' => $p['retry'] ?? null, 'secret' => ! empty($p['secret']), 'status' => $p['status'] ?? null,
            'payload' => $p === null ? null : ['status' => $p['status'] ?? 503, 'retry' => $p['retry'] ?? null, 'refresh' => $p['refresh'] ?? null, 'redirect' => $p['redirect'] ?? null,
                'secret' => ! empty($p['secret']), 'except' => $p['except'] ?? [], 'template' => ! empty($p['template'])],
            'probe' => $probe, 'for_this_request' => $p === null ? null : ($d ? ['decision' => $d['status'] === 302 ? 'redirect' : 'down'] + $d : ['decision' => 'pass'])]);
    }

    /** Like Go: the same `php artisan down --secret=letmein --retry=30`, which every lane then honours. */
    public function down(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        if (! app()->isLocal() && ! $r->user()) {
            return $this->j(['error' => 'sign in to take the site down'], 403);
        }
        Artisan::call('down', ['--retry' => 30, '--secret' => 'letmein']);

        return $this->maintenance($r);
    }

    public function up(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        Artisan::call('up');

        return $this->maintenance($r);
    }

    // ---- canary + response cache ------------------------------------------------------------------

    /** The canary route `path` names (default: the first one, the route /demo/canary shows). */
    private function canaryRoute(Canary $c, string $path): ?array
    {
        return $path === '' ? ($c->routes()[0] ?? null) : collect($c->routes())->firstWhere('path', $path);
    }

    private function canaryBody(Canary $c, array $route): JsonResponse
    {
        return $this->j(['path' => $route['path'], 'key' => Canary::redisKey($route), 'config' => $route['canary'],
            'live' => $c->state($route), 'effective' => $c->effective($route)]);
    }

    public function canaryState(Request $r, RouteMap $map)
    {
        $c = new Canary($map);
        $route = $this->canaryRoute($c, (string) $r->query('path'));

        return $route ? $this->canaryBody($c, $route) : $this->j(['error' => 'no such canary route'], 404);
    }

    public function canaryAct(Request $r, RouteMap $map, string $action)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        $c = new Canary($map);
        if (! $route = $this->canaryRoute($c, (string) $r->input('path'))) {
            return $this->j(['error' => 'no such canary route'], 404);
        }
        $percent = $r->input('percent');
        if ($action === 'set' && (! is_numeric($percent) || $percent < 0 || $percent > 100)) {
            return $this->j(['error' => 'percent must be 0-100'], 422);
        }
        $action === 'set' ? $c->set($route, (int) $percent) : $c->{$action}($route);

        return $this->canaryBody($c, $route);
    }

    public static function canaryFailing(): bool
    {
        return (bool) Cache::get('laneshift:php-canary-failing', false);
    }

    public function failingGet()
    {
        return $this->j(['failing' => self::canaryFailing()]);
    }

    /** POST ?on=1 breaks /demo/canary-live/hit in PHP (500s the proxy counts and rolls back on), ?on=0 repairs it. */
    public function failingSet(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        Cache::forever('laneshift:php-canary-failing', $r->query('on') === '1');

        return $this->failingGet();
    }

    /** Cacheable: no session or cookies; with a `cache` route entry the proxy stores it under the tag. */
    public function tagged()
    {
        return $this->j(['generated_at' => now()->format('H:i:s.v'), 'tags' => ['demo-tagged']], 200,
            ['X-Laneshift-Cache-Tags' => 'demo-tagged', 'Cache-Control' => 'public, max-age=60']);
    }

    public function taggedForget(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }

        return $this->j(['tag' => 'demo-tagged', 'forgot_entries' => \Laneshift\Cache::forgetTag('demo-tagged'), 'tag_key' => \Laneshift\Cache::tagKey('demo-tagged')]);
    }

    // ---- storage ----------------------------------------------------------------------------------

    /** Go names its two demo disks; Laravel's `public` and `local` (private) disks stand in for them. */
    private function disk(Request $r): array
    {
        $n = (string) ($r->query('disk') ?: 'demo-public');

        return match ($n) {
            'demo-public', 'public' => ['demo-public', 'public', 'public'],
            'demo-private', 'local' => ['demo-private', 'local', 'private'],
            default => [$n, null, null],
        };
    }

    private function signedUrl(string $disk, string $path, int $ttl): string
    {
        return URL::temporarySignedRoute('lane.php.file', now()->addSeconds($ttl), ['disk' => $disk, 'path' => $path]);
    }

    /** Behind the `signed` middleware: Rust's /lane/rust/signed/{path} and Go's disk.ServeHTTP for a private disk. */
    public function file(string $disk, string $path)
    {
        abort_unless(in_array($disk, ['public', 'local'], true) && preg_match('#^uploads/[A-Za-z0-9._-]+$#', $path) && Storage::disk($disk)->exists($path), 404);

        return Storage::disk($disk)->response($path, null, ['X-Content-Type-Options' => 'nosniff', 'Content-Security-Policy' => "default-src 'none'; sandbox", 'X-Served-By' => 'php']);
    }

    private function fileRows(Request $r, string $name, string $disk, string $vis, int $ttl): array
    {
        $d = Storage::disk($disk);
        $sid = $r->session()->getId();

        return collect($d->files('uploads'))->sort()->values()->map(function ($p) use ($d, $disk, $name, $vis, $ttl, $sid) {
            $own = $vis === 'public' || Cache::get("laneshift:php-owner:$name:$p") === $sid; // a private disk's signed URLs are bearer credentials
            $u = $own ? $this->signedUrl($disk, $p, $ttl) : '';

            return ['path' => $p, 'bytes' => $d->size($p), 'size' => $d->size($p), 'image' => (bool) preg_match('/\.(png|jpe?g|gif|webp)$/i', $p),
                'php_view' => '/demo/rust-storage/file/'.$p, 'signed_url' => $u ?: null, 'temporary_url' => $u]
                + ($vis === 'public' ? ['url' => $d->url($p)] : []);
        })->all();
    }

    /** Rust: /lane/rust/uploads. Go: /lane/go/storage/list (php's own /lane/php/storage/list stays as it was). */
    public function uploads(Request $r)
    {
        [$name, $disk, $vis] = $this->disk($r);
        if (! $disk) {
            return $this->j(['error' => 'disk must be demo-public or demo-private'], 400);
        }
        $ttl = max(1, min((int) $r->query('ttl', 60), 3600));

        return $this->j(['disk' => $name, 'visibility' => $vis, 'ttl' => $ttl, 'files' => $this->fileRows($r, $name, $disk, $vis, $ttl)]);
    }

    /** Rust: multipart `file`, images only, checked by content; named from the content. Go: same field, any file. */
    public function upload(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        [$name, $disk, $vis] = $this->disk($r);
        if (! $disk) {
            return $this->j(['error' => 'disk must be demo-public or demo-private'], 400);
        }
        $f = $r->file('file');
        if (! $f || ! $f->isValid()) {
            return $this->j(['error' => 'send an image in the multipart field `file`'], 422);
        }
        $ext = ['image/png' => 'png', 'image/jpeg' => 'jpg', 'image/gif' => 'gif', 'image/webp' => 'webp'][(string) $f->getMimeType()] ?? null;
        if (! $ext) {
            return $this->j(['error' => 'the file is not a png, jpeg, gif or webp image (checked by content, not by name)'], 422);
        }
        if (count(Storage::disk($disk)->files('uploads')) >= self::MAX_UPLOADS) {
            return $this->j(['error' => 'demo storage is full ('.self::MAX_UPLOADS.' files): delete some'], 409);
        }
        $path = $f->storeAs('uploads', Str::random(20).'.'.$ext, $disk);
        Cache::put("laneshift:php-owner:$name:$path", $r->session()->getId(), 86400);
        $signed = $this->signedUrl($disk, $path, 60);

        return $this->j(['stored_as' => $path, 'stored_path' => $path, 'original_name' => $f->getClientOriginalName(), 'bytes' => $f->getSize(), 'size' => $f->getSize(),
            'disk' => $name, 'url' => $vis === 'public' ? Storage::disk($disk)->url($path) : null, 'signed_url_60s' => $signed, 'temporary_url' => $signed,
            'php_view' => '/demo/rust-storage/file/'.$path, 'note' => 'name and extension were chosen from the content; the client\'s file name is only echoed back']);
    }

    /** Rust: POST /uploads/delete {path}. Go: POST /storage/delete {path}. Only what this browser uploaded. */
    public function deleteUpload(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        [$name, $disk] = $this->disk($r);
        $p = (string) $r->input('path');
        if (! $disk || ! preg_match('#^uploads/[A-Za-z0-9._-]+$#', $p)) {
            return $this->j(['error' => 'only files directly in uploads/ can be deleted here'], 422);
        }
        if (Cache::get("laneshift:php-owner:$name:$p") !== $r->session()->getId()) {
            return $this->j(['error' => 'you can only delete files you uploaded in this browser'], 403);
        }
        Storage::disk($disk)->delete($p);
        Cache::forget("laneshift:php-owner:$name:$p");

        return $this->j(['deleted' => $p, 'disk' => $name, 'exists_after' => Storage::disk($disk)->exists($p)]);
    }

    /** SigV4 query presign (what the S3 adapter's temporaryUrl computes), with sample credentials unless AWS_* is configured: nothing is contacted. */
    public function s3()
    {
        // may presign with the app's real s3 credentials; checked here because /s3/presign reaches this from two routes
        if ($e = LocalOrSignedIn::refusal(request())) {
            return $e;
        }

        $cfg = (array) config('filesystems.disks.s3');
        $sample = empty($cfg['key']) || empty($cfg['bucket']);
        $key = $sample ? 'AKIDEXAMPLE' : $cfg['key'];
        $secret = $sample ? 'sample-secret-not-real' : $cfg['secret'];
        $region = ($sample ? null : $cfg['region']) ?: 'us-east-1';
        $bucket = $sample ? 'demo-bucket' : $cfg['bucket'];
        $host = "$bucket.s3.$region.amazonaws.com";
        $path = '/laneshift-demo/sample.txt'; // demo-only key: never sign an arbitrary object of a real bucket
        $t = gmdate('Ymd\THis\Z');
        $day = substr($t, 0, 8);
        $scope = "$day/$region/s3/aws4_request";
        $q = ['X-Amz-Algorithm' => 'AWS4-HMAC-SHA256', 'X-Amz-Credential' => "$key/$scope", 'X-Amz-Date' => $t, 'X-Amz-Expires' => '900', 'X-Amz-SignedHeaders' => 'host'];
        ksort($q);
        $qs = http_build_query($q, '', '&', PHP_QUERY_RFC3986);
        $canon = "GET\n$path\n$qs\nhost:$host\n\nhost\nUNSIGNED-PAYLOAD";
        $k = hash_hmac('sha256', 'aws4_request', hash_hmac('sha256', 's3', hash_hmac('sha256', $region, hash_hmac('sha256', $day, 'AWS4'.$secret, true), true), true), true);
        $sig = hash_hmac('sha256', "AWS4-HMAC-SHA256\n$t\n$scope\n".hash('sha256', $canon), $k);
        $url = "https://$host$path?$qs&X-Amz-Signature=$sig";
        $q['X-Amz-Signature'] = substr($sig, 0, 12).'…';

        return $this->j(['disk' => $sample ? 'sample-s3' : 's3', 'url' => $url, 'temporary_url' => $url, 'host' => $host, 'path' => $path, 'params' => $q, 'query' => $q, 'public_url' => null,
            'note' => $sample ? 'SAMPLE credentials (AKIDEXAMPLE): no s3 disk is configured, so this shows the shape only; the URL will not work against a real bucket' : 'uses the s3 disk from your config']);
    }

    // ---- broadcasting (Pusher protocol, signed with hash_hmac; the receiver verifies it in-process) -

    private function pusher(): array
    {
        return ['driver' => 'pusher', 'app_id' => 'demo', 'key' => 'demo-key', 'secret' => substr(hash_hmac('sha256', 'laneshift-demo-pusher', (string) config('app.key')), 0, 20),
            'host' => 'in-process', 'scheme' => 'http'];
    }

    /** POST /lane/{rust,go}/broadcast{,/event}: sign a Pusher HTTP API call for `demo.*` / `demo-*` channels and deliver it to the receiver. */
    public function broadcast(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        $ch = (string) $r->input('channel');
        $ev = (string) $r->input('event');
        if (! preg_match('/^(private-|presence-)?demo[.-][A-Za-z0-9._-]{1,40}$/', $ch) || ! preg_match('/^[A-Za-z][A-Za-z0-9._]{0,40}$/', $ev)) {
            return $this->j(['error' => 'the demo only publishes to channels named demo-… or demo.… (letters, digits, . _ -) with a plain event name'], 422);
        }
        $data = $r->has('message') ? ['message' => (string) $r->input('message'), 'from' => 'php', 'user_id' => Auth::id()] : $r->input('data');
        $p = $this->pusher();
        $body = json_encode(array_filter(['name' => $ev, 'data' => json_encode($data), 'channels' => [$ch], 'socket_id' => $r->input('socket_id') ?: null]), JSON_UNESCAPED_SLASHES);
        $t0 = hrtime(true);
        $params = ['auth_key' => $p['key'], 'auth_timestamp' => (string) time(), 'auth_version' => '1.0', 'body_md5' => md5($body)];
        ksort($params);
        $path = "/apps/{$p['app_id']}/events";
        $sts = "POST\n$path\n".urldecode(http_build_query($params));
        $sig = hash_hmac('sha256', $sts, $p['secret']);
        // the receiver: Reverb/Pusher check body_md5 and the signature exactly like this
        $verified = md5($body) === $params['body_md5'] && hash_equals(hash_hmac('sha256', $sts, $p['secret']), $sig);
        $entry = ['at' => now()->toIso8601String(), 'path' => $path, 'signature_ok' => $verified, 'bytes' => strlen($body), 'channels' => [$ch], 'event' => $ev,
            'data' => $data, 'signature_verified' => $verified, 'received_at' => now()->toIso8601String()];
        Cache::put('laneshift:php-broadcast', array_slice([$entry, ...(array) Cache::get('laneshift:php-broadcast', [])], 0, 20), 3600);
        $to = "{$p['scheme']}://{$p['host']}$path";

        return $this->j(['sent' => true, 'mode' => 'loopback', 'to' => $to, 'channel' => $ch, 'event' => $ev,
            'receiver' => 'in-process Pusher-protocol receiver (no Reverb is configured in this demo)',
            'request' => ['method' => 'POST', 'url' => $to.'?'.http_build_query($params + ['auth_signature' => $sig]), 'body' => $body, 'body_md5' => $params['body_md5'],
                'string_to_sign' => $sts, 'auth_signature' => $sig],
            'response' => (object) [], 'ms' => round((hrtime(true) - $t0) / 1e6, 3), 'delivery' => $entry]);
    }

    /** POST /broadcasting/auth equivalent: private-demo.* / presence-demo.* (and Go's private-orders.{id}, presence-room.*) for a logged-in user. */
    public function broadcastAuth(Request $r)
    {
        if ($e = $this->guard($r)) {
            return $e;
        }
        $uid = Auth::id();
        if (! $uid) {
            return $this->j(['error' => 'log in first (demo@example.com / password), then reload'], 401);
        }
        $ch = (string) $r->input('channel_name');
        $sock = (string) $r->input('socket_id');
        $ok = preg_match('/^(private|presence)-demo\.[A-Za-z0-9._-]+$/', $ch) || $ch === "private-orders.$uid" || preg_match('/^presence-room\..+$/', $ch);
        if (! $ok) {
            return $this->j(['error' => 'only private-demo.* and presence-demo.* channels are authorized here'], 403);
        }
        if (! preg_match('/^\d+\.\d+$/', $sock)) {
            return $this->j(['error' => 'socket_id must look like 123.456'], 422);
        }
        $p = $this->pusher();
        $data = str_starts_with($ch, 'presence-') ? json_encode(['user_id' => (string) $uid, 'user_info' => ['name' => (string) Auth::user()?->name]]) : null;

        return $this->j(['auth' => $p['key'].':'.hash_hmac('sha256', "$sock:$ch".($data ? ":$data" : ''), $p['secret'])] + ($data ? ['channel_data' => $data] : []));
    }

    public function broadcastLog()
    {
        $l = (array) Cache::get('laneshift:php-broadcast', []);

        return $this->j(['requests' => array_reverse($l), 'received' => $l, 'mode' => 'loopback', 'sockets' => 0]);
    }
}
