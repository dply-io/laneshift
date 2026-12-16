# Helpers

A thin Laravel-flavoured layer over the raw lane libraries: cache, locks, sessions, queue, rate limits, flags and Sanctum in one to three lines, with the same names in Rust and Go. Every helper expands to a raw call (named in its doc comment as `raw:`), and the raw API is untouched. Mix both in one handler.

**Jump to:** [Boot](#boot) · [Cache](#cache-get-put-remember-forget) · [Lock](#lock) · [Session, auth, CSRF](#session-auth-csrf-maintenance-trace-the-web-group) · [Queue](#queue) · [Rate limit](#rate-limit) · [Feature flags](#feature-flags) · [Sanctum](#sanctum) · [Logs](#log-with-request-id) · [Not wrapped yet](#not-wrapped-yet) · [Raw or helper?](#helpers-vs-raw)

## Shape of the two layers

| | Rust | Go |
|---|---|---|
| import | `use laneshift::prelude::*;` | `import "github.com/dply-io/laneshift/go/helpers"` |
| source | `crates/laneshift/src/helpers/` (web glue needs feature `axum`) | `go/helpers/` |
| naming | `snake_case` | `PascalCase` |
| seconds | plain integers | plain integers |
| typed values | serde generics (`get::<T>`) | generics (`helpers.Get[T](c, key)`; Go methods cannot take type parameters) |
| accessors | methods: `app.cache()`, `app.queue()` | methods: `app.Cache()`, `app.Queue()` |
| errors | `Result<..>` | `error` as the last return value |
| middleware | `router.web(&app)` (axum) | `app.Web()(handler)` (net/http) |
| request context | `Ctx` extractor | `c := app.Ctx(r)` |

::: details Differences that are the language, not the design

- Go helpers carry their `context.Context` for you: `app.Cache()` lives as long as the app, `c.Cache()` is bound to the request. No `ctx` argument on helper calls (raw calls still take one).
- Go reads return `(value, ok, err)`; Rust returns `Result<Option<T>>`.
- Go closures return `(T, error)` and lock helpers return `(T, ok, err)`; Rust closures return the value and lock helpers return `Result<Option<T>>`.
- Go `Flag(...).OnFor(...)` returns a bare `bool` (errors read as off); Rust returns `Result<bool>`.
- Go queue pushes finish with `.Do()`; Rust's push is itself awaitable.
- Rust stores structs as PHP arrays (PHP reads them as arrays); Go stores structs as JSON text (PHP reads a string). Scalars are stored natively by both.

:::

## Boot

Boot once. It reads the config and environment the lane already uses: `LANESHIFT_CONFIG` (default `storage/laneshift/config.json`), `APP_KEY`, `REDIS_URL`, `CACHE_PREFIX`, `SESSION_COOKIE`, `SESSION_DRIVER`, and `DATABASE_URL` (Go also accepts `DB_URL`). Nothing else is passed around afterwards.

::: code-group
```php [PHP]
// the framework boots itself; app() is the container
```
```rust [Rust helpers]
let app = boot().await?;   // later: app() returns the same App (panics before boot)
```
```rust [Rust raw]
let cfg = Config::load("storage/laneshift/config.json")?;   // + env overrides
let ls = Laneshift::connect(cfg).await?;
let app = App::new(ls);                                      // wrap an existing handle
let ls: &Laneshift = app.raw();                              // and back out
```
```go [Go helpers]
app := helpers.MustBoot()                    // or: app, err := helpers.Boot()
// options: WithConfig WithLane WithDB WithRedis WithLogs WithDownFile WithMaintenanceExcept
app, err := helpers.New(cfg, rdb, db)        // wrap pieces you already built
```
```go [Go raw]
cfg, _ := laneshift.LoadConfig("")
rdb, _ := cfg.NewRedis()
// NewCacheFromConfig, NewSessionManager, NewQueue, NewRateLimiter, NewFeatures,
// Maintenance, NewTracingFromConfig, NewSanctum (about ten lines)
raw := app.Raw()   // *helpers.Raw: .Config .Redis .DB .Cache .Queue .Limiter .Features .Sessions .Maint .Tracing .Sanctum
```
:::

In Go the database only opens when a SQL driver is linked in (`import _ "modernc.org/sqlite"`) or you pass `helpers.WithDB(db)`. Sanctum needs it; without one `app.Sanctum()` answers 500 naming `DB_URL`.

## Try it

Pick a task and compare the PHP, Rust and Go calls side by side.

<TryIt>

<HelperTranslator/>

</TryIt>

## Helpers vs Raw

Each area shows the helper, then the raw call it expands to. Every sample here is type-checked against the current source.

### Cache: get / put / remember / forget

Values are stored the way Laravel stores them (ints raw, everything else PHP-serialized in Rust; scalars native and other values JSON text in Go), so PHP reads what the lanes write.

::: code-group
```php [PHP]
Cache::put('prod:7', $p, 60);
$p = Cache::get('prod:7');
$p = Cache::remember('prod:7', 60, fn () => load(7));
Cache::forget('prod:7');
```
```rust [Rust helpers]
app.cache().put("prod:7", &p, 60).await?;
let p: Option<Product> = app.cache().get("prod:7").await?;
let p: Product = app.cache().remember("prod:7", 60, || async { load(7) }).await?;
app.cache().forget("prod:7").await?;
```
```rust [Rust raw]
let c = app.raw().cache()?;
c.put("prod:7", &Value::Int(1), Duration::from_secs(60)).await?;
let v: Option<Value> = c.get("prod:7").await?;   // decode yourself: v.to_json()
c.forget("prod:7").await?;
```
```go [Go helpers]
app.Cache().Put("prod:7", p, 60)
p, ok, err := helpers.Get[Product](app.Cache(), "prod:7")
p, err = helpers.Remember(app.Cache(), "prod:7", 60, func() (Product, error) { return load(7) })
app.Cache().Forget("prod:7")
```
```go [Go raw]
c := app.Raw().Cache
c.Put(ctx, "prod:7", int64(1), 60*time.Second)
v, ok, err := c.Get(ctx, "prod:7")   // v is any: assert it yourself
c.Forget(ctx, "prod:7")
c.Remember(ctx, "prod:7", 60*time.Second, func() (any, error) { return 1, nil })
```
:::

Also: `has`, `add` (only if absent), `increment`, `get_or`, `pull`, `forever`, `remember_forever` (Rust, on the store); `Has Add Increment Forever` on the Go `Cache` and `GetOr Pull RememberForever` as generic functions. Rust `forever` is a 10-year TTL (it stays inside `SETEX`); Go `Put` with `seconds <= 0` stores without expiry.

### Lock

The closure form always releases (compare-and-delete, the same Lua as Laravel's `RedisLock`); if the process dies, the TTL does.

::: code-group
```php [PHP]
Cache::lock('import', 10)->get(fn () => import());        // null if held
Cache::lock('import', 10)->block(5, fn () => import());   // waits up to 5 s
```
```rust [Rust helpers]
let out: Option<_> = app.lock("import", 10).get(|| async { import().await }).await?;         // None: held
let out: Option<_> = app.lock("import", 10).block(5, || async { import().await }).await?;   // None: timed out
```
```rust [Rust raw]
let cache = app.raw().cache()?;
if let Some(g) = Lock::acquire(&cache, "import", Duration::from_secs(10)).await? {
    import().await;
    g.release().await?;   // you must release on every path
}
```
```go [Go helpers]
_, ok, err := helpers.LockGet(app, "import", 10, func() (struct{}, error) { return struct{}{}, doImport() })      // ok=false: held
_, ok, err = helpers.LockBlock(app, "import", 10, 5, func() (struct{}, error) { return struct{}{}, doImport() }) // waits up to 5 s
// takes app or a request c; releases even if the closure panics
```
```go [Go raw]
l := app.Raw().Cache.Lock("import", 10*time.Second)
if got, _ := l.Acquire(ctx); got {
    defer l.Release(ctx)
    doImport()
}
// or: acquired, err := cache.WithLock(ctx, "import", 10*time.Second, doImport)
```
:::

### Session, auth, CSRF, maintenance, trace: the `web` group

`web` bundles request id + trace, maintenance mode, session load and CSRF (419 on unsafe methods). `web_api` / `Api()` is the same without CSRF, except that a session cookie on an unsafe method counts as logged in only with CSRF proof.

::: code-group
```php [PHP]
Route::middleware('web')->group(...);   // + auth()->id(), auth()->check()
```
```rust [Rust helpers]
let router: Router = Router::new().route("/me", get(me)).web(&app);  // trace + maintenance + session + CSRF
let router: Router = Router::new().route("/api/x", post(x)).web_api(&app);   // same, no CSRF

async fn me(ctx: Ctx) -> String { format!("{:?} {}", ctx.user_id(), ctx.request_id()) }
async fn save(_: Csrf, auth: Auth) -> String { auth.id().to_string() }   // 419 / 401 as extractors
```
```rust [Rust raw]
// layers: from_fn(trace_layer), from_fn_with_state(ls, maintenance_layer)
let s = Session::load(app.raw(), &headers).await?;
let ok = verify_csrf(app.raw(), &headers, None, &s);
```
```go [Go helpers]
http.ListenAndServe(":7002", app.Web()(mux))                 // + app.Web(helpers.Except("/hook/*"))
api := app.Api()(apiMux)                                     // no CSRF
c := app.Ctx(r)
id, ok := c.UserID(); c.Check(); c.Guest(); c.CSRFOK(); c.RequestID()
```
```go [Go raw]
h := tracing.Middleware(maint.Middleware(sessions.Middleware(sessions.CSRFMiddleware(mux))))
s := laneshift.FromContext(r.Context()); id, ok := s.UserIDInt()
sessions.VerifyCSRF(r, s)
```
:::

Rust `Ctx` methods: `user_id check guest session csrf_ok trace request_id log token can flag app`. Go `Ctx` embeds `context.Context` and has `Session Check Guest UserID UserIDStr CSRFToken CSRFOK Token Can Cache Queue Flag Log RequestID TraceID`. Rust `Auth` here is the extractor that requires a logged-in user; the raw `laneshift::Auth` enum is a different type and the prelude does not export it. In Go `app.Auth()` answers 401 to guests.

Axum layer order: later `.layer`s wrap earlier ones, so write `router.sanctum(..).throttle(..).web(&app)` (web outermost). Without `web()`, an extractor answers 500 "apply router.web(&app)".

### Queue

::: code-group
```php [PHP]
RunLaneJob::dispatch('rust', 'thumb', $data)->onQueue('rust')->delay(5);
```
```rust [Rust helpers]
app.queue().push("rust", "thumb", &json!({"id": 5})).delay(5).await?;   // .to("go") addresses another lane
app.queue().handle("thumb", |job| async move { resize(job.args).await.map_err(|e| e.to_string()) });
app.queue().work("rust").await?;                                        // dispatches by handler name
```
```rust [Rust raw]
let q = app.raw().queue()?;
q.push("rust", "thumb", "thumb", &json!({"id": 5}), Some(Duration::from_secs(5))).await?;
q.work("rust", |job| async move { Ok::<(), String>(()) }).await?;
```
```go [Go helpers]
app.Queue().Push("rust", "thumb", data).Delay(5).Do()          // .To("go") addresses another lane
app.Queue().Handle("thumb", func(ctx context.Context, j *laneshift.Job) error { return resize(j) })
helpers.On(app.Queue(), "thumb", func(ctx context.Context, d Thumb) error { return resize(d) })   // typed
app.Queue().Work("rust")
```
```go [Go raw]
q := app.Raw().Queue
q.Push(ctx, "rust", "thumb", "thumb", data, 5*time.Second)     // PushTo(ctx, queue, lane, name, handler, data, delay)
q.Work(ctx, "rust", func(ctx context.Context, j *laneshift.Job) error { return nil })
```
:::

Also `size(queue)` and `work_once(queue)` / `Size` and `WorkOnce` on both sides. A job with no registered handler fails with `no handler registered for '<name>'`.

### Rate limit

Key = `md5(name . by)` with `by` = user id, else the client IP (right-most `X-Forwarded-For` hop, set by the laneshift proxy; lanes bind 127.0.0.1). Same Redis counters as Laravel's `RateLimiter`; a refused request gets 429 and `Retry-After`.

::: code-group
```php [PHP]
Route::middleware('throttle:api,60')->group(...);
```
```rust [Rust helpers]
let router: Router = Router::new().route("/api/x", get(x)).throttle(&app, "api", 60);   // per minute
```
```rust [Rust raw]
let key = ratelimit::named_key("api", &by);
let t = app.raw().rate_limiter()?.throttle(&key, 60, Duration::from_secs(60)).await?;   // t.allowed, t.headers()
```
```go [Go helpers]
http.Handle("/api/x", app.Throttle("api", 60)(h))   // optional decay minutes; app.ThrottleBy(...) for your own key
```
```go [Go raw]
app.Raw().Limiter.Throttle("api", func(r *http.Request) []laneshift.Limit {
    return []laneshift.Limit{laneshift.PerMinutes(1, 60).By(laneshift.ClientIP(r))}
})(h)
```
:::

### Feature flags

::: code-group
```php [PHP]
Flags::on('beta', $user);
```
```rust [Rust helpers]
if app.flag("beta").on_for(user_id).await? { /* ... */ }   // or ctx.flag("beta").await? for the current user
```
```rust [Rust raw]
let on = app.raw().flags()?.active("beta").await?;   // for a guest; on_for(user) for a user
```
```go [Go helpers]
if app.Flag("beta").OnFor(userID) { /* ... */ }            // or c.Flag("beta").On() for the current user
```
```go [Go raw]
app.Raw().Features.Enabled(ctx, "beta", laneshift.Who{UserID: "5", Lane: "go"})
```
:::

A stored object `{enabled, percentage, users, lanes}` is evaluated the same way in every lane (`crc32("<name>:<user>") % 100 < percentage`); anything else is plain truthiness. Go flags also have `Set`, `Delete` and a `Require()` middleware.

### Sanctum

::: code-group
```php [PHP]
$request->user()->tokenCan('write');   // middleware: auth:sanctum + abilities:write
```
```rust [Rust helpers]
let router: Router = Router::new().route("/w", post(w)).sanctum(&["write"]).web_api(&app);   // 401 Unauthenticated. / 403 Invalid ability provided.
// in the handler: ctx.token(); ctx.can("write")
```
```rust [Rust raw]
let method = http::Method::POST; // your request's method
if let laneshift::Auth::Token(t) = app.raw().authenticate(&method, &headers).await? { t.can("write"); }
```
```go [Go helpers]
http.Handle("/w", app.Sanctum("write")(h))   // same 401 / 403; c.Token(); c.Can("write")
```
```go [Go raw]
app.Raw().Sanctum.Middleware("write")(h)     // nil without a DB
```
:::

### Log with request id

::: code-group
```php [PHP]
Log::info('done', ['id' => 5]);
```
```rust [Rust helpers]
ctx.log().info("done", json!({"id": 5}));   // one JSON line with request_id, trace_id, span_id; also warn, error
```
```rust [Rust raw]
trace::log("info", ctx.trace(), "done", json!({"id": 5}));
```
```go [Go helpers]
c.Log().Info("done", "id", 5)               // slog with request_id / trace_id; also Debug, Warn, Error
```
```go [Go raw]
laneshift.LoggerFromContext(ctx).InfoContext(ctx, "done", "id", 5)
```
:::

### Not wrapped yet

The newer feature modules exist as raw APIs in both lanes, but neither `helpers` package wraps them: no `validate`, `signed_url`, `encrypt` / `hash_make`, `resource`, `storage`, `broadcast` or response-cache-tag helper exists in `crates/laneshift/src/helpers/` or `go/helpers/`. Use the raw API; each feature page shows it.

| Task | Raw entry point (Rust) | Raw entry point (Go) | Page |
|---|---|---|---|
| validation | `Validator::make(..)` | `ValidateRequest(..)` | [Validation](/features/validation) |
| signed URLs | `ls.signed()` | `NewSignedFromConfig(cfg)` | [Signed URLs](/features/signed-urls) |
| crypt / hash | `ls.crypt()`, `ls.encrypter()`, `Hash::make` / `Hash::check` | `NewCryptFromConfig`, `NewHash()` | [Crypt and hash](/features/signed-urls#crypt) |
| resources | `Resource::make(..)` | `resource.go` | [Resources](/features/resources) |
| storage | `ls.disk("s3")` | `NewStorage(cfg)` | [Storage](/features/storage) |
| broadcasting | `ls.broadcast()` | `NewBroadcast(cfg)` | [Broadcasting](/features/storage#broadcasting) |
| response cache tags | `ls.response_cache()?.forget_tag(..)` | `NewResponseCacheFromConfig` | [Response cache](/features/response-cache) |

## Cost: helper vs raw

Design rule: a helper adds no Redis round trip and no extra allocation beyond what its typing needs. What it can add is CPU for typed values (serde in Rust, JSON in Go). Benchmarks: `cargo bench --features axum --bench helpers` (criterion, Redis on localhost) and `go test ./go/helpers -run xxx -bench . -benchmem`.

Rust, criterion on an Apple-silicon laptop (CPU-only groups, `-- codec`; carried over from the earlier page, not re-run here):

| Case | raw | helper | overhead |
|---|---|---|---|
| decode a cached `String` (`Value` to `String`) | ~0.46 µs | ~0.63 µs | +0.2 µs (+38%), invisible next to a ~60 µs Redis round trip |
| decode + encode a 4-field struct | ~9 µs | ~32 µs | +22 µs: `Value` to JSON to struct and back; the raw call never builds your struct |
| `web_api(&app)` vs the same three layers by hand | ~51 µs | ~36 µs | within noise, same layers |

Cache `get` / `put`, `lock` and the session load issue the same Redis commands as the raw calls (a `GET`, a `SETEX`, `SET NX PX` plus the release script, the session `GET`). Strings and numbers cost nothing you can measure; large structs cost tens of microseconds, so keep those on the raw `Value` path (or cache a pre-serialized string) in hot loops. The Redis-bound Rust groups were run on a heavily loaded host and are not reported; re-run on a quiet machine to fill them in.

Go, a 14-thread laptop, Go 1.26, median of 8 runs of 2 s, local Redis (earlier measurement, not re-run here):

| Benchmark | Raw | Helper | Delta | Allocs raw / helper |
|---|---|---|---|---|
| cache get (string) | 23.0 µs | 22.5 µs | -2.0% | 15 / 15 |
| cache get (int) | 22.7 µs | 22.5 µs | -0.9% | 11 / 12 |
| cache put | 23.3 µs | 23.4 µs | +0.6% | 18 / 18 |
| lock (acquire + release) | 51.8 µs | 51.7 µs | -0.2% | 28 / 28 |
| session load | 29.9 µs | 29.4 µs | -1.6% | 103 / 104 |
| full web stack per request | 61.8 µs | 61.9 µs | +0.1% | 158 / 161 |
| throttle | 117.5 µs | 110.1 µs | -6.3% (noise) | 81 / 81 |
| queue push | 38.5 µs | 38.6 µs | +0.2% | 141 / 141 |
| flag check | 23.1 µs | 23.3 µs | +0.7% | 33 / 33 |

Every Go difference is inside run-to-run noise. The helpers add a seconds-to-`Duration` conversion, one generic type assertion and, for `Ctx`, one small allocation per request, all far below one Redis round trip. The one real cost is `Get[T]` for a struct: it decodes JSON, exactly what you would write by hand.

## When to use raw

- A hot loop where the last few microseconds count: call the raw API directly (`app.raw().cache()?.get(..)` / `app.Raw().Cache.Get(..)`) and skip serde.
- You need `Value` / `any` as-is (PHP objects, odd shapes, `laneshift.Array`) or a key outside the cache prefix.
- You need a `context.Context` with its own deadline per call (Go), or `time.Duration` precision finer than a second.
- You manage the connection yourself (custom pool, your own Redis client or `*sql.DB`) or want a layer subset (only trace + maintenance, no session lookup: the Rust demo lane's `/search` does this).
- Anything the helpers do not wrap: they are additive, never a replacement.

Everything else: use the helper. The demo Go lane (`demo/lanes/go`) uses helpers everywhere except `GET /lane/go/cache/remember` and `POST /lane/go/lock`, which are left raw and labelled so you can compare; see also `go/examples/go-helpers` and `examples/rust-helpers`.

## Gotchas

- Rust helpers read Redis lazily: with no `REDIS_URL`, calls return a config error ("redis.url (or REDIS_URL) not set"), they do not fail at boot.
- `app()` panics if `boot()` has not run; `boot()` is idempotent and returns the same app.
- Rust `Ctx`, `Auth` and `Csrf` need `web()` / `web_api()` upstream; `sanctum()` and `throttle()` need the session layer outside them.
- A Go `Ctx` belongs to one request and is not safe for concurrent use by several goroutines.
- `Auth` in the Rust prelude is the extractor, not `laneshift::Auth`.
- Throttle `per_minute` / `max` are per minute; Go's optional `decayMinutes` widens the window.

## Go deeper

- [Rust API](/reference/rust) and [Go API](/reference/go) for signatures.
- Feature pages that use these helpers: [Cache and locks](/features/cache), [Sessions](/features/sessions), [Queue](/features/cache#queue-bridge), [Rate limiting](/features/rate-limit), [Flags and maintenance](/features/flags-maintenance), [Sanctum](/features/sanctum), [Tracing](/features/tracing).
