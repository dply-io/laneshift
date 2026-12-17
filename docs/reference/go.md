# Go API

Module `github.com/dply-io/laneshift/go`.

```bash
go get github.com/dply-io/laneshift/go
```

```go
cfg, _ := laneshift.LoadConfig("")            // $LANESHIFT_CONFIG or storage/laneshift/config.json
rdb, _ := cfg.NewRedis()                      // REDIS_URL, else host/port; the exported database wins
sessions, _ := laneshift.NewSessionManager(cfg, rdb, nil)   // pass a *sql.DB for SESSION_DRIVER=database
cache := laneshift.NewCacheFromConfig(rdb, cfg)
```

### A smallest lane

A whole program: it answers the proxy's health check and one route. The `lanes/go` that `laneshift:install` writes uses none of the module; start from this when a feature page says "link the library". Run it from `lanes/<name>` inside the Laravel app, with `go get github.com/dply-io/laneshift/go` done.

```go
package main

import (
	"log"
	"net/http"
	"os"

	laneshift "github.com/dply-io/laneshift/go"
)

func main() {
	cfg, err := laneshift.LoadConfig("") // $LANESHIFT_CONFIG, else storage/laneshift/config.json
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	laneshift.MountHealth(mux, "go")
	mux.HandleFunc("GET /go/hello", func(w http.ResponseWriter, r *http.Request) {
		laneshift.WriteJSON(w, 200, map[string]any{"lane": "go", "routes": len(cfg.Routes)})
	})
	log.Fatal(http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux))
}
```

Add `['path' => '/go/*', 'lane' => 'go']` to the route map, run `php artisan laneshift:export-config` and `php artisan laneshift:dev`. `laneshift:dev` gives the lane `PORT`, `LANESHIFT_CONFIG` and Laravel's environment from `.env`. Started by hand, set `PORT` and the variables you use (`APP_KEY`, `REDIS_URL`).

`go doc -all github.com/dply-io/laneshift/go` prints every identifier. Imports below are `laneshift`.

## Core

| Item | Description |
|---|---|
| `LoadConfig(path)`, `ParseConfig(raw)` | Route map plus optional `app`, `redis`, `session`, `cache`, `queue`, `tracing` sections, each falling back to the Laravel env var. `cfg.Match(method, path)` returns the lane. |
| `MountHealth(mux, lane)`, `Health(lane)` | `GET /__laneshift/health`. |
| `NewSessionManager(cfg, rdb, db)` | `.Middleware(next)` loads the session into the context, `.CSRFMiddleware(next)` answers `419`, `.Load(r)`, `.VerifyCSRF(r, s)`. |
| `Write(ctx, id, SessionWrite)`, `Destroy`, `DestroyOthers` | On the session manager: change or delete a `redis` or `database` session. Never pass key names from a request. |
| `Session.Raw`, `ParseErrors(v)` | The stored payload; the validation errors in a session value. |
| `FromContext(ctx)`, `RequireAuth(next)` | The `*Session` (`ID`, `UserID`, `CSRFToken`, `Get(key)`, `Authenticated()`); `401` for guests. |
| `NewEncrypter(key, previous...)` | Laravel's `Encrypter` (CBC and GCM), cookie helpers. |
| `PHPSerialize`, `PHPUnserialize` | PHP `serialize()` format; `*Array`, `*Object`. |

## Cache, locks, queue

| Item | Description |
|---|---|
| `NewCache(rdb, prefix)`, `NewCacheFromConfig(rdb, cfg)` | `Get`, `Put`, `Add`, `Has`, `Forget`, `Increment`, `Remember`, `Forever`, `WithLock`; `Put` with `ttl <= 0` removes the key, as Laravel does. |
| `cache.Lock(name, ttl, owner...)` | `Acquire`, `Block(ctx, wait)`, `Release`, `Refresh`, `ForceRelease`, `Owner`. |
| `NewQueue(cfg, rdb, db, lane)` | `Push`, `PushTo`, `Work`, `WorkOnce`, `Size`; `Force` works in maintenance mode or on a paused queue. Handlers are `func(ctx, *Job) error`; `job.Decode(&v)`. |

## Sanctum ([page](/features/sanctum))

| Item | Description |
|---|---|
| `NewSanctum(db)` | Fields: `Table`, `Expiration`, `TokenPrefix`, `TokenableType`, `TrackLastUsed`, `Sessions`, `StatefulDomains`, `SessionTokenableType`, `Location`, `Placeholder`. |
| `.Middleware(abilities...)` | `401 {"message":"Unauthenticated."}`, `403 {"message":"Invalid ability provided."}`. |
| `.Authenticate(r)`, `.FindToken`, `.CreateToken`, `.Revoke` | `CreateToken(ctx, type, id, name, abilities, expiresAt) (plain, *AccessToken, error)`. |
| `TokenFromContext(ctx)`, `AccessToken.Can / Cant` | `*` means all abilities. |

## Rate limiting ([page](/features/rate-limit))

| Item | Description |
|---|---|
| `NewRateLimiter(cache)` | `Hit`, `Attempts`, `TooManyAttempts`, `Remaining` / `RetriesLeft`, `AvailableIn`, `Clear`, `ResetAttempts`, `Increment`, `Decrement`, `Attempt`. |
| `.Throttle(name, resolve)` | Middleware for a named limiter; `resolve` returns `[]Limit`. |
| `PerSecond / PerMinute / PerMinutes / PerHour / PerDay(n)` `.By(key)` | `Limit`. |
| `ClientIP(r)`, `SetTrustedProxies(cidrs...)` | Trusted-proxy aware client address. `LANESHIFT_TRUSTED_PROXIES` sets the list. |
| `NamedKey`, `UserSignature`, `IPSignature`, `CleanKey` | Laravel's key derivations. |

## Tracing ([page](/features/tracing))

| Item | Description |
|---|---|
| `NewTracingFromConfig(cfg, lane, logs)` | `(*Tracing, shutdown, error)`. `.Middleware(next)`, `.RoundTripper(base)`, fields `Logger`, `Exporter`, `SkipPaths`. |
| `NewTracing(lane, logs, level, exporter)` | Same without a config. |
| `LoggerFromContext(ctx)`, `NewJSONLogger(w, lane, level)` | `slog` logger carrying `request_id`, `trace_id`, `span_id`. |
| `TraceFromContext`, `RequestIDFromContext`, `Inject(ctx, header)`, `ParseTraceparent` | Read or propagate the current span. |
| `NewOTLPExporter(OTLPConfig)` | Batching OTLP/HTTP JSON exporter; `ExportSpan`, `Shutdown`. |

## Maintenance and flags ([page](/features/flags-maintenance))

| Item | Description |
|---|---|
| `Maintenance{File, Cache, CacheKey, Except, CookiePath}` | `.Middleware(next)`, `.Active(ctx)`, `.Data(ctx)`. File driver first, then the cache driver. |
| `NewFeatures(cache, lane)` | `Get`, `Set`, `Delete`, `Enabled(ctx, name, Who)`, `Require(name, whoFn)` (404 while off). |
| `Flag{Enabled, Percentage, Users, Lanes}` `.On(name, Who)`, `Bucket(name, user)` | The evaluation rules; `Who{UserID, Lane}`. |

Generated models live in `lanes/<name>/models/models.go`.
