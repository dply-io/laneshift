# Canary rollout with auto-rollback

Send a small share of one route to Rust or Go first, and pull it back automatically if errors rise.

## Do this

::: code-group
```php [PHP]
// config/laneshift.php
['path' => '/api/v2/*', 'lane' => 'php', 'canary' => [
    'percent' => 10,                 // 10% of requests go to the canary lane
    'lane' => 'rust',
    'sticky' => 'session',           // session | ip | none
    'rollback' => ['max_error_rate' => 0.05, 'min_requests' => 50, 'window_seconds' => 60],
]],

// then: php artisan laneshift:export-config
```
```rust [Rust]
// Nothing to do: the proxy chooses the lane. The lane only has to answer the route.
// Read the verdict you were given, if you want to log it:
let side = headers.get("x-laneshift-canary");
```
```go [Go]
// Nothing to do: the proxy chooses the lane. The lane only has to answer the route.
side := r.Header.Get("X-Laneshift-Canary")
```
:::

The live percentage is kept in Redis, so start the proxy with the same `REDIS_URL` as Laravel (it uses the cache database that `export-config` wrote) and the whole key prefix in `CACHE_PREFIX` (or set `rate_limit.redis` and `rate_limit.prefix` in the route map).

## Check it works

```bash
php artisan laneshift:canary set '/api/v2/*' 100
curl -s -D - -o /dev/null http://127.0.0.1:8080/api/v2/products
```

After a couple of seconds the response says `X-Laneshift-Canary: canary`. Set it back with `set '/api/v2/*' 10`.

## Try it

<CanaryRollout/>

:::: details How it matches Laravel

A request is in the canary when `crc32(<sticky key>) % 100 < percent` (`session` = the raw `laravel_session` cookie, `ip` = client IP). Either side of the route may be `php`; the other is `rust` or `go`. The response carries `X-Laneshift-Canary: canary|stable`.

`php artisan laneshift:export-config` validates the options and writes them to `config.json`. The live percentage is a Redis hash `<cache_prefix>laneshift:canary:<md5("METHODS|path")>` (fields `percent`, `rolled_back_at`, `reason`, `updated_at`). The proxy reads it at most every 2 s and it wins over config. If the 5xx rate (or shadow diff rate) passes `max_*` after `min_requests` within `window_seconds`, the proxy writes `percent=0`, `rolled_back_at` and `reason`.

### Commands

```bash
php artisan laneshift:canary list                     # config vs live percent, rolled back or not
php artisan laneshift:canary set /api/v2/* 50         # 0-100; also re-arms a rolled-back canary
php artisan laneshift:canary promote /api/v2/*        # 100%; then change the route's lane in config
php artisan laneshift:canary rollback /api/v2/*       # 0% now, reason "manual"
```

`<route>` is the path as written in config, or the route key (md5). From PHP: `(new Laneshift\Canary(app(RouteMap::class)))->set($route, 25)`.

### From PHP

```php
$canary = new Laneshift\Canary(app(Laneshift\RouteMap::class));
$route = $canary->find('/api/v2/*');
$canary->set($route, 25);
$canary->state($route);   // ['percent' => 25, 'rolled_back_at' => null, 'reason' => null, 'updated_at' => ...]
```

Both sides must answer the route's path, since the canary lane receives the original request unchanged. Demo: `/demo/canary`.

### How the proxy decides

- **Route key.** `md5("METHODS|path")`: the route's methods upper-case, sorted, joined with `,`, then `|` and the path pattern as written in config (`GET,POST|/products*`). A route without `methods` has an empty method part (`|/products*`), so give canary routes explicit `methods` and every tool computes the same key.
- **Sticky `session`** uses the raw `laravel_session` cookie, then any `*_session` or `*-session` cookie, then the client IP. `none` picks at random per request.
- **Rollback.** Rates are fractions (`0.05` = 5%). Only requests the canary lane answered count; the defaults are `min_requests: 20` and `window_seconds: 60`. A rollback writes `percent=0`, `rolled_back_at`, `reason` and `updated_at`, logs an event (shown in the console) and holds even while an older Redis read is still in flight. To re-arm, write a new percent and delete `rolled_back_at` and `reason` (what `laneshift:canary set` does).
- Redis unreachable: the proxy keeps the last state it knew and never blocks a request on it.

Live demo with a slider, an induced failure and the console embedded: `/demo/canary-live`.

::::
