---
app: laravel
---

# Helpers

A short, Laravel-style layer over the lane libraries: cache, locks, sessions, queue, rate limits, flags and Sanctum in one to three lines, with the same names in Rust and Go. Every helper expands to a raw call (named in its doc comment as `raw:`). Mix both in one handler. Import `laneshift::prelude::*` (Rust) or `github.com/dply-io/laneshift/go/helpers` (Go).

## Boot

Boot once. It reads the config and environment the lane already uses: `LANESHIFT_CONFIG` (default `storage/laneshift/config.json`), `APP_KEY`, `REDIS_URL`, `CACHE_PREFIX`, `SESSION_COOKIE`, `SESSION_DRIVER`, and `DATABASE_URL` (Go also accepts `DB_URL`). Nothing else is passed around afterwards.

```php
// Laravel boots itself; app() is the container
```

<div data-for-lane="rust">

```rust
let app = boot().await?;   // later: app() returns the same App (panics before boot)
```

Raw:

```rust
let cfg = Config::load("storage/laneshift/config.json")?;   // + env overrides
let ls = Laneshift::connect(cfg).await?;
let app = App::new(ls);                                      // wrap an existing handle
let ls: &Laneshift = app.raw();                              // and back out
```

</div>

<div data-for-lane="go">

```go
app := helpers.MustBoot()                    // or: app, err := helpers.Boot()
// options: WithConfig WithLane WithDB WithRedis WithLogs WithDownFile WithMaintenanceExcept
app, err := helpers.New(cfg, rdb, db)        // wrap pieces you already built
```

Raw:

```go
cfg, _ := laneshift.LoadConfig("")
rdb, _ := cfg.NewRedis()
// NewCacheFromConfig, NewSessionManager, NewQueue, NewRateLimiter, NewFeatures,
// Maintenance, NewTracingFromConfig, NewSanctum (about ten lines)
raw := app.Raw()   // *helpers.Raw: .Config .Redis .DB .Cache .Queue .Limiter .Features .Sessions .Maint .Tracing .Sanctum
```

</div>

In Go the database only opens when a SQL driver is linked in (`import _ "modernc.org/sqlite"`) or you pass `helpers.WithDB(db)`. Sanctum needs it; without one `app.Sanctum()` answers 500 naming `DB_URL`.

## Helpers vs Raw

Each area shows the helper, then the raw call it expands to.

### Cache: get / put / remember / forget

Values are stored the way Laravel stores them (ints raw, everything else PHP-serialized in Rust; scalars native and other values JSON text in Go), so PHP reads what the lanes write.

```php
Cache::put('prod:7', $p, 60);
$p = Cache::get('prod:7');
$p = Cache::remember('prod:7', 60, fn () => load(7));
Cache::forget('prod:7');
```

<div data-for-lane="rust">

```rust
app.cache().put("prod:7", &p, 60).await?;
let p: Option<Product> = app.cache().get("prod:7").await?;
let p: Product = app.cache().remember("prod:7", 60, || async { load(7) }).await?;
app.cache().forget("prod:7").await?;
```

Raw:

```rust
let c = app.raw().cache()?;
c.put("prod:7", &Value::Int(1), Duration::from_secs(60)).await?;
let v: Option<Value> = c.get("prod:7").await?;   // decode yourself: v.to_json()
c.forget("prod:7").await?;
```

</div>

<div data-for-lane="go">

```go
app.Cache().Put("prod:7", p, 60)
p, ok, err := helpers.Get[Product](app.Cache(), "prod:7")
p, err := helpers.Remember(app.Cache(), "prod:7", 60, func() (Product, error) { return load(7) })
app.Cache().Forget("prod:7")
```

Raw:

```go
c := app.Raw().Cache
c.Put(ctx, "prod:7", int64(1), 60*time.Second)
v, ok, err := c.Get(ctx, "prod:7")   // v is any: assert it yourself
c.Forget(ctx, "prod:7")
c.Remember(ctx, "prod:7", 60*time.Second, func() (any, error) { return 1, nil })
```

</div>

Also: `has`, `add` (only if absent), `increment`, `get_or`, `pull`, `forever`, `remember_forever` (Rust, on the store); `Has Add Increment Forever` on the Go `Cache` and `GetOr Pull RememberForever` as generic functions. Rust `forever` is a 10-year TTL (it stays inside `SETEX`); Go `Put` with `seconds <= 0` stores without expiry.

### Lock

The closure form always releases (compare-and-delete, the same Lua as Laravel's `RedisLock`); if the process dies, the TTL does.

```php
Cache::lock('import', 10)->get(fn () => import());        // null if held
Cache::lock('import', 10)->block(5, fn () => import());   // waits up to 5 s
```

<div data-for-lane="rust">

```rust
let out: Option<_> = app.lock("import", 10).get(|| async { import().await }).await?;         // None: held
let out: Option<_> = app.lock("import", 10).block(5, || async { import().await }).await?;   // None: timed out
```

Raw:

```rust
let cache = app.raw().cache()?;
if let Some(g) = Lock::acquire(&cache, "import", Duration::from_secs(10)).await? {
    import().await;
    g.release().await?;   // you must release on every path
}
```

</div>

<div data-for-lane="go">

```go
_, ok, err := helpers.LockGet(app, "import", 10, func() (struct{}, error) { return struct{}{}, doImport() })      // ok=false: held
_, ok, err := helpers.LockBlock(app, "import", 10, 5, func() (struct{}, error) { return struct{}{}, doImport() }) // waits up to 5 s
// takes app or a request c; releases even if the closure panics
```

Raw:

```go
l := app.Raw().Cache.Lock("import", 10*time.Second)
if got, _ := l.Acquire(ctx); got {
    defer l.Release(ctx)
    doImport()
}
// or: acquired, err := cache.WithLock(ctx, "import", 10*time.Second, doImport)
```

</div>

### Session, auth, CSRF, maintenance, trace: the `web` group

`web` bundles request id + trace, maintenance mode, session load and CSRF (419 on unsafe methods). `web_api` / `Api()` is the same without CSRF.

```php
Route::middleware('web')->group(...);   // + auth()->id(), auth()->check()
```

<div data-for-lane="rust">

```rust
let router = Router::new().route("/me", get(me)).web(&app);          // trace + maintenance + session + CSRF
let router = Router::new().route("/api/x", post(x)).web_api(&app);   // same, no CSRF

async fn me(ctx: Ctx) -> String { format!("{:?} {}", ctx.user_id(), ctx.request_id()) }
async fn save(_: Csrf, auth: Auth) -> String { auth.id().to_string() }   // 419 / 401 as extractors
```

Raw:

```rust
// layers: from_fn(trace_layer), from_fn_with_state(ls, maintenance_layer)
let s = Session::load(app.raw(), &headers).await?;
let ok = verify_csrf(app.raw(), &headers, None, &s);
```

</div>

<div data-for-lane="go">

```go
http.ListenAndServe(":7002", app.Web()(mux))                 // + app.Web(helpers.Except("/hook/*"))
api := app.Api()(apiMux)                                     // no CSRF
c := app.Ctx(r)
id, ok := c.UserID(); c.Check(); c.Guest(); c.CSRFOK(); c.RequestID()
```

Raw:

```go
h := tracing.Middleware(maint.Middleware(sessions.Middleware(sessions.CSRFMiddleware(mux))))
s := laneshift.FromContext(r.Context()); id, ok := s.UserIDInt()
sessions.VerifyCSRF(r, s)
```

</div>

Rust `Ctx` methods: `user_id check guest session csrf_ok trace request_id log token can flag app`. Go `Ctx` embeds `context.Context` and has `Session Check Guest UserID UserIDStr CSRFToken CSRFOK Token Can Cache Queue Flag Log RequestID TraceID`. Rust `Auth` here is the extractor that requires a logged-in user; the raw `laneshift::Auth` enum is a different type and the prelude does not export it. In Go `app.Auth()` answers 401 to guests.

Axum layer order: later `.layer`s wrap earlier ones, so write `router.sanctum(..).throttle(..).web(&app)` (web outermost). Without `web()`, an extractor answers 500 "apply router.web(&app)".

### Queue

```php
RunLaneJob::dispatch('rust', 'thumb', $data)->onQueue('rust')->delay(5);
```

<div data-for-lane="rust">

```rust
app.queue().push("rust", "thumb", &json!({"id": 5})).delay(5).await?;   // .to("go") addresses another lane
app.queue().handle("thumb", |job| async move { resize(job.args).await.map_err(|e| e.to_string()) });
app.queue().work("rust").await?;                                        // dispatches by handler name
```

Raw:

```rust
let q = app.raw().queue()?;
q.push("rust", "thumb", "thumb", &json!({"id": 5}), Some(Duration::from_secs(5))).await?;
q.work("rust", |job| async move { Ok::<(), String>(()) }).await?;
```

</div>

<div data-for-lane="go">

```go
app.Queue().Push("rust", "thumb", data).Delay(5).Do()          // .To("go") addresses another lane
app.Queue().Handle("thumb", func(ctx context.Context, j *laneshift.Job) error { return resize(j) })
helpers.On(app.Queue(), "thumb", func(ctx context.Context, d Thumb) error { return resize(d) })   // typed
app.Queue().Work("rust")
```

Raw:

```go
q := app.Raw().Queue
q.Push(ctx, "rust", "thumb", "thumb", data, 5*time.Second)     // PushTo(ctx, queue, lane, name, handler, data, delay)
q.Work(ctx, "rust", func(ctx context.Context, j *laneshift.Job) error { return nil })
```

</div>

Also `size(queue)` and `work_once(queue)` / `Size` and `WorkOnce` on both sides. A job with no registered handler fails with `no handler registered for '<name>'`.

### Rate limit

Key = `md5(name . by)` with `by` = user id, else the client IP (right-most `X-Forwarded-For` hop, set by the laneshift proxy; lanes bind 127.0.0.1). Same Redis counters as Laravel's `RateLimiter`; a refused request gets 429 and `Retry-After`.

```php
Route::middleware('throttle:api,60')->group(...);
```

<div data-for-lane="rust">

```rust
Router::new().route("/api/x", get(x)).throttle(&app, "api", 60)   // per minute
```

Raw:

```rust
let key = ratelimit::named_key("api", &by);
let t = app.raw().rate_limiter()?.throttle(&key, 60, Duration::from_secs(60)).await?;   // t.allowed, t.headers()
```

</div>

<div data-for-lane="go">

```go
http.Handle("/api/x", app.Throttle("api", 60)(h))   // optional decay minutes; app.ThrottleBy(...) for your own key
```

Raw:

```go
app.Raw().Limiter.Throttle("api", func(r *http.Request) []laneshift.Limit {
    return []laneshift.Limit{laneshift.PerMinutes(1, 60).By(laneshift.ClientIP(r))}
})(h)
```

</div>

### Feature flags

```php
Flags::on('beta', $user);
```

<div data-for-lane="rust">

```rust
if app.flag("beta").on_for(user_id).await? { .. }   // or ctx.flag("beta").await? for the current user
```

Raw:

```rust
let on = app.raw().flags()?.active("beta").await?;   // for a guest; on_for(user) for a user
```

</div>

<div data-for-lane="go">

```go
if app.Flag("beta").OnFor(userID) { .. }             // or c.Flag("beta").On() for the current user
```

Raw:

```go
app.Raw().Features.Enabled(ctx, "beta", laneshift.Who{UserID: "5", Lane: "go"})
```

</div>

A stored object `{enabled, percentage, users, lanes}` is evaluated per the contract (`crc32("<name>:<user>") % 100 < percentage`); anything else is plain truthiness. Go flags also have `Set`, `Delete` and a `Require()` middleware.

### Sanctum

```php
$request->user()->tokenCan('write');   // middleware: auth:sanctum + abilities:write
```

<div data-for-lane="rust">

```rust
Router::new().route("/w", post(w)).sanctum(&["write"]).web_api(&app)   // 401 Unauthenticated. / 403 Invalid ability provided.
// in the handler: ctx.token(); ctx.can("write")
```

Raw:

```rust
if let Auth::Token(t) = app.raw().authenticate(&headers).await? { t.can("write"); }
```

</div>

<div data-for-lane="go">

```go
http.Handle("/w", app.Sanctum("write")(h))   // same 401 / 403; c.Token(); c.Can("write")
```

Raw:

```go
app.Raw().Sanctum.Middleware("write")(h)     // nil without a DB
```

</div>

### Log with request id

```php
Log::info('done', ['id' => 5]);
```

<div data-for-lane="rust">

```rust
ctx.log().info("done", json!({"id": 5}));   // one JSON line with request_id, trace_id, span_id; also warn, error
```

Raw:

```rust
trace::log("info", ctx.trace(), "done", json!({"id": 5}));
```

</div>

<div data-for-lane="go">

```go
c.Log().Info("done", "id", 5)               // slog with request_id / trace_id; also Debug, Warn, Error
```

Raw:

```go
laneshift.LoggerFromContext(ctx).InfoContext(ctx, "done", "id", 5)
```

</div>

### Not wrapped yet

The newer feature modules exist as raw APIs in both lanes, but neither `helpers` package wraps them: no `validate`, `signed_url`, `encrypt` / `hash_make`, `resource`, `storage`, `broadcast` or response-cache-tag helper exists in `crates/laneshift/src/helpers/` or `go/helpers/`. Use the raw API.

| Task | Raw entry point (Rust) | Raw entry point (Go) | Page |
|---|---|---|---|
| validation | `Validator::make(..)` | `ValidateRequest(..)` | [Validation](/reference/laravel-features#validation) |
| signed URLs | `ls.signed()` | `NewSignedFromConfig(cfg)` | [Signed URLs](/reference/laravel-features#signed-urls) |
| crypt / hash | `ls.crypt()`, `ls.encrypter()`, `Hash::make` / `Hash::check` | `NewCryptFromConfig`, `NewHash()` | [Crypt and hash](/reference/laravel-features#crypt-and-hash) |
| resources | `Resource::make(..)` | `resource.go` | [Resources](/reference/laravel-features#resources-and-pagination) |
| storage | `ls.disk("s3")` | `NewStorage(cfg)` | [Storage](/data#storage) |
| broadcasting | `ls.broadcast()` | `NewBroadcast(cfg)` | [Broadcasting](/send-work#event) |
| response cache tags | `ls.response_cache()?.forget_tag(..)` | `NewResponseCacheFromConfig` | [Response cache](/reference/laravel-features#response-cache) |

## Gotchas

- Rust helpers read Redis lazily: with no `REDIS_URL`, calls return a config error ("redis.url (or REDIS_URL) not set"), they do not fail at boot.
- `app()` panics if `boot()` has not run; `boot()` is idempotent and returns the same app.
- Rust `Ctx`, `Auth` and `Csrf` need `web()` / `web_api()` upstream; `sanctum()` and `throttle()` need the session layer outside them.
- A Go `Ctx` belongs to one request and is not safe for concurrent use by several goroutines.
- `Auth` in the Rust prelude is the extractor, not `laneshift::Auth`.
- Throttle `per_minute` / `max` are per minute; Go's optional `decayMinutes` widens the window.
