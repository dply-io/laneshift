# Shared rate limiting

Count requests in one place, so a client cannot get a fresh limit by hitting a Rust or Go route.

::: info At a glance
- **Does:** counts requests in one shared place, so PHP and the lanes use the same limit.
- **Need it when:** a route with a Laravel limit such as `throttle:api` moves to Rust or Go.
- **Start with:** add the route to `'routes'`, then `php artisan laneshift:export-config`.
:::

## Set it up in 5 minutes

You need the starter lanes (`php artisan laneshift:install`).

1. Preview, which writes nothing: `php artisan laneshift:add rate-limit --dry-run`
2. Apply it: `php artisan laneshift:add rate-limit`. It adds one rule to `routes` in `config/laneshift.php` and runs `laneshift:export-config`:

   ```text
   ['path' => '/lane-demo/rate-limit/*', 'lane' => 'rust']
   ```

   It also writes the lane code: `lanes/<lane>/feature_rate_limit.go` (Go) or `lanes/<lane>/src/feature_rate_limit.rs` (Rust), five requests a minute per client address on that demo route, counted in Laravel's keys. It registers the file at the `// laneshift:features` marker of the lane's `main.go` / `main.rs`, and adds the `laneshift` module (Go: a `require` line, then `go mod tidy`) or the crates the file uses (Rust: `laneshift_lib`, `serde_json`, `tokio` in `Cargo.toml`, those that are missing) at the installed version. The lane must be one `laneshift:install` or `laneshift:make:lane` wrote after this feature existed; for an older lane the command prints the lines to add. Rate limiting needs `CACHE_STORE=redis` (the command sets it only if `.env` has no value; `--force` changes one). Use `--route=/api/v2/*` for the route that has your `throttle:` limit; the generated 5-a-minute limit is a starting point, edit it in the file.
3. Check it: `php artisan laneshift:routes` prints

   ```text
   +---+-------------------------+---------+------+---------+--------+
   | # | path                    | methods | lane | options | source |
   +---+-------------------------+---------+------+---------+--------+
   | 1 | /lane-demo/rate-limit/* | *       | rust |         | config |
   +---+-------------------------+---------+------+---------+--------+
   ```
4. See it working, with Redis running, `REDIS_URL` and `APP_KEY` in the lane's environment (`php artisan laneshift:dev` does that, building `REDIS_URL` from `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` and `REDIS_DB` when you have not set it): `for i in 1 2 3 4 5 6; do curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8080/lane-demo/rate-limit/x; done`. A generated Go lane and a generated Rust lane, run on their own ports against one Redis, each answered five `200`s then `429` (the Go lane's sixth answer was `Too Many Attempts.` with `Retry-After: 60`). The two lanes share the counter: with the Go lane's bucket used up, the Rust lane's first request was already `429`; after the key was cleared it counted `200 200 200 200 200 429`. Without Redis or `APP_KEY` the lane answers `503` (or `500` for some Redis errors) with the reason, not a crash.
5. Undo: delete the lane file and the one registration line it added (`handler = featureRateLimit(mux, handler)` in `main.go`; `mod feature_rate_limit;` and the `if feature_rate_limit::serve(...)` line in `main.rs`), delete that line from `routes` and run `php artisan laneshift:export-config`. The command prints each one.

## Do this

::: code-group
```php [PHP]
// app/Providers/AppServiceProvider.php
RateLimiter::for('api', fn (Request $r) => Limit::perMinute(60)->by($r->ip()));

Route::middleware('throttle:api')->get('/api/v2/products', ProductIndex::class);

// config/laneshift.php: add to 'routes', then run `php artisan laneshift:export-config`
// ['path' => '/api/v2/*', 'lane' => 'rust'],   // or 'go'
```
```rust [Rust]
use axum::{extract::State, http::{HeaderMap, HeaderName, HeaderValue, StatusCode}, response::{IntoResponse, Response}, Json};
use laneshift::{ratelimit::named_key, Laneshift};
use serde_json::json;
use std::time::Duration;

async fn products(State(ls): State<Laneshift>, headers: HeaderMap) -> Response {
    // the last X-Forwarded-For entry is the one your proxy wrote; earlier ones come from the visitor
    let ip = headers.get("x-forwarded-for").and_then(|v| v.to_str().ok()).and_then(|v| v.rsplit(',').next()).unwrap_or("unknown").trim();
    let key = named_key("api", ip); // md5("api" . ip), the key `throttle:api` uses
    let t = match ls.rate_limiter().unwrap().throttle(&key, 60, Duration::from_secs(60)).await {
        Ok(t) => t,
        Err(e) => return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response(),
    };
    let status = if t.allowed { StatusCode::OK } else { StatusCode::TOO_MANY_REQUESTS };
    let mut res = (status, Json(json!({ "allowed": t.allowed, "remaining": t.remaining }))).into_response();
    for (k, v) in t.headers() {
        res.headers_mut().insert(HeaderName::from_bytes(k.to_lowercase().as_bytes()).unwrap(), HeaderValue::from_str(&v).unwrap());
    }
    res
}
```
```go [Go]
import (
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

func limited(mux *http.ServeMux, cache *laneshift.Cache, products http.Handler) {
	limiter := laneshift.NewRateLimiter(cache)
	// Same counter as `throttle:api` in Laravel. Several Limits may be returned; all of them apply.
	throttle := limiter.Throttle("api", func(r *http.Request) []laneshift.Limit {
		return []laneshift.Limit{laneshift.PerMinute(60).By(laneshift.ClientIP(r))}
	})
	mux.Handle("GET /api/v2/products", throttle(products))
}
```
:::

If the key prefixes differ, each side counts alone. For the shared keys and the export, see [Before you start](/quick-start#before-you-start). Redis must be the cache store (`CACHE_STORE=redis`, same `CACHE_PREFIX` everywhere: see [Send work](/send-work#set-up)).

The limiter name (`api`) and the number (60 a minute) must match on both sides: that is what makes `throttle:api` in PHP and `Throttle("api", ...)` in Go count one bucket. The `by(...)` key must match too (here the client IP).

## Check it works

```bash
for i in $(seq 61); do curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8080/api/v2/products; done | sort | uniq -c
```

With a fresh counter you see 60 × `200` and 1 × `429`:

```text
  60 200
   1 429
```

The `429` carries `Retry-After: 60`, `X-RateLimit-Limit: 60`, `X-RateLimit-Remaining: 0` and `X-RateLimit-Reset: <unix time>`. The Rust sample's body is `{"allowed":false,"remaining":0}`, the Go middleware's is `Too Many Attempts.`. The counter is the Laravel one: right after the Rust route used up the `api` bucket, a Go route behind `Throttle("api", ...)` answered `429` on its first request, and a PHP route with `throttle:api` shares it too. The counter resets when the minute is up (`Retry-After` says how long); run the check again after that.

::: warning Common mistakes
- **Edge and PHP limits do not share a counter** — `--cache-prefix` must be Laravel's `cache.prefix` alone. [Limits](/reference/limits#shared-rate-limiting)
- **Every client looks like one address** — the proxy keys on the TCP peer; it reads `X-Forwarded-For` (last hop) only from a loopback peer. Behind a load balancer on another machine that is the balancer. [Limits](/reference/limits#shared-rate-limiting)
- **No limit applies** — the edge limit is off until you add `rate_limit` to the route, with integer `max` and `window`. [At the edge](#at-the-edge-in-the-proxy)
:::

## Try it

Hit one Redis counter from PHP, Rust and Go until you get a 429.

<TryIt>

<RateLimitLab/>

</TryIt>

:::: details How it matches Laravel

PHP, the lanes and the proxy can throttle the **same counter**. They use the keys and values of `Illuminate\Cache\RateLimiter`, so a client who spends its quota on a PHP route has spent it in Rust and Go too.

| Piece | Key in Redis | Value |
|---|---|---|
| Counter | `<cache_prefix><clean(key)>` | raw integer, TTL = decay |
| Timer | `<cache_prefix><clean(key)>:timer` | raw unix timestamp of the reset |

`clean(key)` is `preg_replace('/&([a-z])[a-z]+;/i', '$1', htmlentities(key))`. `throttle:api` (a named limiter) hashes the key as `md5("api" . limitKey)`. A plain `throttle:60,1` uses `sha1(user id)` or, for guests, `sha1(domain|ip)`.

Responses carry `X-RateLimit-Limit` and `X-RateLimit-Remaining`; a blocked one gets `429` plus `Retry-After` and `X-RateLimit-Reset`.

`RateLimiter` methods exist in both libraries: `hit`, `attempts`, `too_many_attempts`, `remaining`, `available_in`, `clear` (Go also `Attempt`, `Increment`, `Decrement`). Rust has `throttle` for one `ThrottleRequests` step; Go's `Throttle` is the whole middleware.

### Client IP

Go's `ClientIP(r)` reads `X-Forwarded-For` only when the peer is a trusted proxy (default: loopback, which is where `laneshift-proxy` runs; `LANESHIFT_TRUSTED_PROXIES` replaces that, in Rust too, and `*` trusts whoever connects) and takes the right-most hop that is not itself trusted, so a client cannot choose its own key. Change the list with `LANESHIFT_TRUSTED_PROXIES` (both lanes; comma separated addresses or CIDRs, or `*` to trust whoever connects, only for a lane nothing but the proxy can reach) or `laneshift.SetTrustedProxies("10.0.0.0/8")`; `laneshift:compose` sets `*`. The Rust helpers' `throttle` does the same, and needs `axum::serve(listener, router.into_make_service_with_connect_info::<SocketAddr>())`; the raw Rust crate does no IP handling.

### At the edge, in the proxy

The proxy can refuse requests before any lane runs. It is optional and off until you add `rate_limit` to the route map. `window` is in seconds.

```php
// config/laneshift.php
'routes' => [
    ['path' => '/api/v2/*', 'lane' => 'rust', 'rate_limit' => ['max' => 60, 'window' => 60, 'name' => 'api']],
    ['path' => '/search*',  'lane' => 'rust'],   // inherits the default below
],
'rate_limit' => [
    'redis'   => env('REDIS_URL'),               // else --redis / $REDIS_URL
    'prefix'  => 'myapp-cache-',                 // else the exported cache.prefix; --cache-prefix / $CACHE_PREFIX win
    'default' => ['max' => 120, 'window' => 60],
],
```

With `name`, the key is `md5(name + ip)` like a named limiter; without it, `sha1("|" + ip)` like plain `throttle:N,M`. Counting is one atomic Lua script. Over the limit the proxy answers `429` JSON with `Retry-After`, `X-RateLimit-Limit/Remaining/Reset` and `X-Served-By: proxy`, and the blocked request does not increment the counter. With `max` 5, the sixth request in a minute to that route gets:

```text
429
retry-after: 60
x-ratelimit-limit: 5
x-ratelimit-remaining: 0
x-served-by: proxy
{"message":"Too Many Attempts.","lane":"proxy","retry_after":60}
```

To try it, add the rule, run `php artisan laneshift:export-config` (`laneshift:dev` reloads the proxy on its own), and send six requests; the lane does not need to answer 200 for the proxy to count them.

::: warning Gotchas
- **Prefix.** Laravel's real Redis key is the connection prefix (`database.redis.options.prefix`) **plus** `cache.prefix`. The proxy, Go and Rust add both from the export (`redis.prefix`, `cache.prefix`), so `--cache-prefix` and `rate_limit.prefix` are the cache prefix only. Go's `NewCache(rdb, prefix)` takes the two joined.
- `rate_limit.default` applies only to requests that match a route; PHP-fallback traffic is not limited by the proxy.
- Redis errors **fail open**: the request is allowed and the access log records the error.
- The proxy keys on the TCP peer address, or on the last `X-Forwarded-For` hop when the peer is loopback (a local TLS front). Behind a load balancer on another machine every client looks like the balancer.
- A route's `rate_limit` needs integer `max` and `window`; `laneshift:doctor` and `export-config` reject anything else.
- Not covered: `ThrottleRequestsWithRedis` and `DurationLimiter` (`throttleWithRedis()`) use a different key layout.
:::

Related: [Proxy flags](/reference/commands#laneshift-proxy), [Tracing](/features/tracing) (`rate_limited` in the access log).

::::
