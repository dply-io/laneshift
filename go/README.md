# laneshift — Go lane helper

`github.com/dply-io/laneshift/go` lets a Go `net/http` service sit behind a Laravel app and share its
session, auth, CSRF, cache, locks and queue (see `ARCHITECTURE.md` §3, §6, §7).

| Contract | Go API |
|---|---|
| route map (§1) | `LoadConfig`, `Config.Match`, `Config.NewRedis` |
| `Session::load` (§3) | `SessionManager.Load(r)` → `*Session{ID, UserID, CSRFToken, Get}` |
| `verify_csrf` | `SessionManager.VerifyCSRF(r, s)`, `VerifyCSRF(enc, r, s)`; middleware `Middleware`, `CSRFMiddleware`, `RequireAuth` |
| `Cache::get/put/forget/remember` (§6) | `Cache.Get/Put/Forget/Remember` (+`Increment`) |
| `Lock::acquire` (§6) | `Cache.Lock(name, ttl).Acquire/Release/Refresh/Block`, `Cache.WithLock` |
| `Queue::push/work` (§7) | `Queue.Push/PushTo/Work/WorkOnce`, failures → `failed_jobs` |
| health | `MountHealth(mux, "go")` → `/__laneshift/health` |
| Sanctum auth (§11) | `NewSanctum(db)`, `Authenticate(r)`, `Middleware(abilities...)`, `CreateToken`, `Revoke`; `AccessToken.Can/Cant` |
| rate limiting (§12) | `NewRateLimiter(cache)`: `Hit/Attempts/TooManyAttempts/Remaining/AvailableIn/Clear/Attempt`; `Throttle(name, resolver)`, `PerMinute(n).By(key)`, `ClientIP`, `SetTrustedProxies` |
| tracing (§13) | `NewTracing`/`NewTracingFromConfig` → `Middleware`, `RoundTripper`; `ParseTraceparent`, `TraceFromContext`, `LoggerFromContext`, `NewOTLPExporter` |
| maintenance + flags (§18) | `Maintenance{File, Cache}.Middleware`; `Features.Get/Set/Delete/Enabled/Require`, `Bucket` |

Sessions: Laravel encrypted cookies (AES-CBC/GCM, `APP_KEY`, `APP_PREVIOUS_KEYS`, HMAC cookie-name
prefix), `redis`, `database`, `file` (shared filesystem needed) and `cookie` stores, PHP-`serialize` and `json` session serialization.
Config falls back to the same env vars as Laravel (`APP_KEY`, `APP_NAME`, `SESSION_DRIVER`, `SESSION_COOKIE`,
`CACHE_PREFIX`, `REDIS_*`, `LANESHIFT_CONFIG`). Optional `app/redis/session/cache/queue` sections in
`config.json` override them.

Queue notes: `Push` writes a Laravel-valid payload (`CallQueuedHandler@call`, serialized
`Laneshift\Bridge\RunLaneJob` with `lane`, `handler`, `payload`, plus `data.lane/handler/args`).
`Work` only runs jobs addressed to its lane; others are put back at the tail, so prefer a dedicated queue per lane.
Retries use `Queue.Tries`/payload `maxTries` and `Backoff`; exhausted jobs go to `failed_jobs`.

## Round 2 wiring
```go
tr, shutdown, _ := laneshift.NewTracingFromConfig(cfg, "go", os.Stdout) // JSON logs (+ OTLP when configured)
defer shutdown(ctx)
rl := laneshift.NewRateLimiter(cache)
san := laneshift.NewSanctum(db)
maint := &laneshift.Maintenance{File: "storage/framework/down", Cache: cache}
mux.Handle("GET /api/me", rl.Throttle("api", func(r *http.Request) []laneshift.Limit {
	return []laneshift.Limit{laneshift.PerMinute(60).By(laneshift.ClientIP(r))}
})(san.Middleware("read")(meHandler)))
handler := tr.Middleware(sessions.Middleware(maint.Middleware(mux)))
```
Sanctum's session fallback is opt-in (`san.Sessions`, `san.StatefulDomains`). `laneshift.SetTrustedProxies` or `LANESHIFT_TRUSTED_PROXIES` controls which peers may set `X-Forwarded-For` (default loopback).

## Round 3 (storage, broadcasting, cache tags)
```go
disk, _ := laneshift.NewStorage(cfg).Disk("uploads")          // local or s3, from cfg.Disks
url, _ := disk.TemporaryURL(ctx, "a/b.txt", time.Now().Add(5*time.Minute))
path, _ := laneshift.Upload{Disk: disk, Dir: "avatars"}.FromMultipart(ctx, r, "avatar")
bc, _ := laneshift.NewBroadcast(cfg)                           // cfg.Broadcast or REVERB_* / PUSHER_*
bc.Event(ctx, []string{"orders"}, "OrderShipped", data, "")
laneshift.SetCacheTags(w.Header(), "products")                 // tag a cacheable response
laneshift.NewResponseCacheFromConfig(rdb, cfg).ForgetTag(ctx, "products")
```
See docs/features/storage.md and response-cache.md. The S3 tests run against a signature-verifying fake (no MinIO needed); `go/testdata/round3/gen_*.php` regenerate the fixtures from real Laravel, aws-sdk-php and pusher-php-server.

## Tests
```
cd go && go test ./...          # needs redis-server on PATH
cd go/testdata && composer install   # laravel/framework + sanctum + predis; or LARAVEL_VENDOR=/path/to/vendor. Enables the real-Laravel tests
```
Without the vendor dir the cross-language tests skip; everything else uses a real `redis-server`
(started on a random port) and a real sqlite database.

Example: `examples/go-hello`.
