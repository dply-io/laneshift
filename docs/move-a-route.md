# Move a route

<ArtHero section />

Move one route at a time. Never rewrite and cut over in one step.

## Lanes and the route map

A **lane** is an HTTP server with a name and a URL, by default on `127.0.0.1`. A Laravel app starts with three
(`lanes` in the config can name more):

| Lane | Role |
|---|---|
| `php` | Default. Your Laravel app. Receives every request no route claims. |
| `rust` | A Rust service built on the `laneshift` crate. |
| `go` | A Go service built on `github.com/dply-io/laneshift/go`. |

`config/laneshift.php` is the single source of truth. Rules are evaluated top to bottom and **the first
match wins**; no match means PHP. Paths are globs where `*` matches any characters, including `/`.
The PHP side validates it with `Laneshift\RouteMap`; the proxy and lanes read the JSON export at
`storage/laneshift/config.json`.

## Steps

### 1. Pick a route
Choose a read-mostly GET endpoint with clear inputs and outputs. Avoid anything with side effects first. Let the app rank its own routes:
```bash
php artisan laneshift:suggest --limit=10
```
See [suggest](/features/make-lane#laneshift-suggest) for how the score is built.

### 2. Check the foundation
```bash
php artisan laneshift:doctor
```

### 3. Implement it in the lane
```bash
php artisan laneshift:make:lane rust reports --route='/reports/*'
```
Port the handler. Use the shared [session](/features/sessions), [cache](/features/cache) and [models](/features/models) so behavior matches. Keep JSON deterministic. Middleware does not follow the route, so carry over what the PHP route had: [Sanctum](/features/sanctum) for `auth:sanctum`, [rate limiting](/features/rate-limit) for `throttle`, [maintenance mode](/features/flags-maintenance) for `down`, and [tracing](/features/tracing) so one request id spans both tiers. Streaming responses need no change ([SSE and WebSocket](/features/streaming)).

#### Check middleware

```bash
php artisan laneshift:middleware --fail-on-uncovered   # in CI
```

It lists every Laravel route that the route map sends to a lane, with its middleware, marked as:

- `helper`: the Go or Rust library has something for it. **It cannot read your lane code**, so check that you use it.
- `proxy`: `laneshift-proxy` does it (a `rate_limit` in the map that matches the `throttle`, forwarded headers). Caddy, nginx, Traefik and Apache configs do not rate limit.
- `not needed`: it only matters to PHP code.
- `NOT COVERED`: write it in the lane, or keep the route on PHP. For example `can:`, `verified` and your own middleware.

Once the lane does one of these itself, add its class to `middleware_handled` in `config/laneshift.php`. Global middleware (such as `TrimStrings`) is listed too but does not fail the command. A rule for one literal path inside a `{param}` route (`/users/5` for `/users/{user}`) is not matched to that route.

### 4. Shadow it
```php
['path' => '/api/v2/reports*', 'lane' => 'rust', 'shadow' => true],
```
```bash
php artisan laneshift:export-config
```
Traffic is served from the lane, and a sample is replayed to PHP and diffed ([details](/features/shadow#shadow-requests)). Let it soak, then:

```bash
php artisan laneshift:shadow:report
```

### 5. Fix mismatches
Typical causes: key ordering in non-JSON output, timestamps, float vs decimal strings, trailing whitespace, differing default headers. Fix in the lane, rerun.

### 6. Cut over
When status and body matches are near 100% and latency is better, remove `'shadow' => true`. Measure the gain with [`laneshift-bench`](/features/bench) rather than guessing. If a problem appears, delete the rule: PHP serves the route again with no deploy of the lane.

### 7. Repeat
Writes (POST/PUT/DELETE) are never shadowed. Port them last, behind a [feature flag](/features/flags-maintenance) rollout (`laneshift:flags set reports 10`), and verify CSRF with `verify_csrf` / `VerifyCSRF`.

### 8. Ship it
Run the same stack in containers with [`laneshift:compose`](/features/compose), and keep `laneshift:doctor` in your deploy script.

## Worked example: the demo shop

The demo shop at `/shop` is split by path, not per visitor: each path has one lane, every page says which lane answered it, and `/shop/routes` prints the table and the config behind it. The table lives in one file, `demo/config/shop-flow.json`; `config/laneshift.php` builds its routes from it and every lane renders the page strip from it, so the table, the routes and the strip cannot drift.

| Path | Methods | Lane | Why |
|---|---|---|---|
| `/shop` | GET | `go` | The catalog reads the shared database; it needs no session to render |
| `/shop/*` | GET | `php` | Product pages carry the CSRF token PHP issues for a new visitor |
| `/cart/*` | POST | `php` | Cart writes need CSRF and write the Laravel session, then redirect back |
| `/cart` | GET | `rust` | Reads the PHP session cart: the same session PHP just wrote |
| `/checkout` | GET, POST | `php` | Login, CSRF and the order write |
| `/order/*` | GET | `php` | Shows the order PHP saved and the steps Rust, Go and PHP workers added |
| `/search*` | GET | `rust` | A read-only endpoint, the hot path moved first |
| `/export/*` | GET, POST | `go` | Streams large files without holding a PHP worker |

A visitor goes catalog (Go), product (PHP), add to cart (PHP), cart (Rust), checkout (PHP), order (PHP). The cart is one Laravel session value that PHP writes and Rust reads ([Sessions](/features/sessions)); the rules are the [route map](/features/route-map) syntax above.

### Walk an order through all three lanes

Checkout does not end in PHP. After PHP saves the order it starts a pipeline over the shared Redis queues, and each worker adds its own step to the order page at `/order/{id}` (`/shop/routes` prints the same table):

| Step | Lane | What it proves |
|---|---|---|
| Order saved | `php` | The proxy sent `POST /checkout` to Laravel: cache lock, shared-session cart, order row. PHP pushes `fulfil_order` to the `rust` queue |
| Packed (`fulfil_order`) | `rust` | Queue bridge PHP to Rust. The worker writes the shared cache key `order:{id}:summary` and pushes `send_receipt` to the `go` queue |
| Receipt sent (`send_receipt`) | `go` | Queue bridge Rust to Go and the notification path. The worker reads the key Rust wrote and logs the receipt to a mail-log table (no real email) |
| Event broadcast | `go` | Event path: a signed broadcast event on `demo.orders`, then `order_completed` pushed to PHP's `default` queue |
| Order completed (`order_completed`) | `php` | Round trip back to PHP, which reads the same cache key and closes the order |

The page builds its headline from the steps that really ran ("PHP saved your order, Rust packed it, Go sent the receipt, PHP completed it"). A step that failed shows as failed and stops the line. The code is the [queue](/send-jobs#queued-job) and [cache](/features/cache) calls from those pages; the handlers are in `demo/lanes/rust/src/main.rs`, `demo/lanes/go/pipeline.go` and `demo/app/Bridge/RunLaneJob.php`.

## How it works

```
        ┌──────────────────────────────────────────────────┐
        │                  laneshift-proxy                 │
 req ──►│ 1. match path/method against route map           │
        │ 2. optional edge rate limit (shared counter)     │
        │ 3. add X-Laneshift-* headers and traceparent     │
        │ 4. forward to lane; stream SSE, tunnel WebSocket │
        │ 5. (shadow routes) replay GET to PHP, diff, log  │
        │ 6. one JSON access-log line                      │
        └───────┬───────────────┬──────────────┬───────────┘
                ▼               ▼              ▼
             Rust lane       Go lane       Laravel (PHP)
                └───────┬───────┴──────────────┘
                        ▼
        shared state: Redis / SQL (sessions, cache, locks, queues)
```

The lanes never talk to each other. They agree on **formats**, not on a protocol: the same encrypted
cookie, the same Redis keys, the same job payloads. That is why a user logged in through PHP is logged in
inside Rust, and why a job pushed from Go can be run by a Rust worker or by `queue:work`.

### What the proxy adds

The proxy forwards the original request unchanged, plus these headers:

| Header | Meaning |
|---|---|
| `X-Laneshift-Lane` | Lane that received the request. |
| `X-Laneshift-Request-Id` | Id shared by the primary and shadow request. Lanes echo it on the response. |
| `traceparent`, `tracestate` | W3C trace context. The lane continues the trace as a child span ([Tracing](/features/tracing)). |
| `X-Forwarded-*` | Standard forwarding headers (host, proto, for). |

Every lane must answer `GET /__laneshift/health` with `{"ok":true,"lane":"<name>"}`. Lanes that honour maintenance mode add `"maintenance": true|false`.

### Config flow

```
config/laneshift.php ──laneshift:export-config──► storage/laneshift/config.json ──► proxy, Rust, Go
                     └─laneshift:proxy──► Caddy / Nginx / Traefik snippet
```

The proxy hot-reloads the JSON when it changes (or on `SIGHUP`) and keeps the previous config if the new one is invalid.

### What lanes share with Laravel

Every item is a **format** that both sides read and write; there is no laneshift service in the middle.

| Shared thing | Where it lives | Page |
|---|---|---|
| Session, user id, CSRF token | Redis or the `sessions` table, encrypted cookie | [Sessions](/features/sessions) |
| Cache, locks | Redis keys `<prefix><key>` | [Cache and locks](/features/cache) |
| Jobs | Redis lists `queues:<name>` | [Queue bridge](/features/cache#queue-bridge) |
| API tokens | `personal_access_tokens` table | [Sanctum](/features/sanctum) |
| Rate-limit counters | Redis `<prefix><key>` and `<key>:timer` | [Rate limiting](/features/rate-limit) |
| Request id and trace | `X-Laneshift-Request-Id`, `traceparent` | [Tracing](/features/tracing) |
| Maintenance state | `storage/framework/down` or the cache | [Flags and maintenance](/features/flags-maintenance) |
| Feature flags | Redis `<prefix>laneshift:feature:<name>` | [Flags and maintenance](/features/flags-maintenance) |
