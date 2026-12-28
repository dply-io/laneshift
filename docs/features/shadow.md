# Shadow, canary and fallback

<ArtHero section />

Move traffic to Rust or Go a little at a time. Shadow compares a lane with PHP on real traffic, canary sends a small share of one route first and pulls it back if errors rise, and the fallback lane chooses who answers every route you have not listed.

First: [Before you start](/quick-start#before-you-start).

Also needed:

- **A running setup.** `php artisan laneshift:dev` starts PHP, the lanes and the proxy at `http://127.0.0.1:8080`. Every `curl` below goes to that address.
- **Redis as the cache store, for canary and fallback.** Set `CACHE_STORE=redis` in `.env` (the Laravel default is `database`). Without it `laneshift:canary` and `laneshift:fallback` stop with `laneshift canary/response cache need the Redis cache store (set laneshift.flags.store or CACHE_STORE=redis).` Shadow does not use Redis.
- **A lane that answers the route.** The examples use `/reports/*`, the route `php artisan laneshift:make:lane rust reports` wires. See [make:lane](/features/make-lane).

::: info At a glance
- **Does:** moves traffic to a lane in steps: compare with PHP, then a small share, then a default lane.
- **Need it when:** you want to prove a lane is right on real traffic before it takes over.
- **Start with:** `'shadow' => true` on a route, see [Shadow requests](#shadow-requests).
:::

## Set it up in 5 minutes

Three features live on this page, each with its own `laneshift:add` name. You need the starter lanes (`php artisan laneshift:install`). Every command takes `--dry-run` first, then the same line without it.

**Shadow:** `php artisan laneshift:add shadow` adds one rule and runs `laneshift:export-config`:

```text
['path' => '/lane-demo/shadow/*', 'lane' => 'rust', 'shadow' => true]
```

Check it with `php artisan laneshift:routes`, which lists `shadow` under options:

```text
+---+---------------------+---------+------+---------+--------+
| # | path                | methods | lane | options | source |
+---+---------------------+---------+------+---------+--------+
| 1 | /lane-demo/shadow/* | *       | rust | shadow  | config |
+---+---------------------+---------+------+---------+--------+
```

Keep your Laravel route for the same path: PHP's answer is the reference. Use `--route=/reports/*` for a real path. Undo: delete the line and run `php artisan laneshift:export-config`.

**Canary:** `php artisan laneshift:add canary` adds a canary rule (PHP stable, 10% to the lane) and sets `CACHE_STORE=redis`:

```text
['path' => '/lane-demo/canary/*', 'lane' => 'php', 'methods' => ['GET'], 'canary' => ['percent' => 10, 'lane' => 'rust', 'sticky' => 'session']]
```

A new Laravel app has `CACHE_STORE=database`; the command leaves a value you set alone and says so. Run it with `--force` to switch to Redis (which must be running). Check it with `php artisan laneshift:canary list`:

```text
+---------------------+-------------+--------+---------+------+--------+----------+
| route               | lanes       | config | sticky  | live | state  | key      |
+---------------------+-------------+--------+---------+------+--------+----------+
| /lane-demo/canary/* | php -> rust | 10%    | session | -    | active | c52163c9 |
+---------------------+-------------+--------+---------+------+--------+----------+
```

The `key` is a hash of the rule, so yours will differ. Undo: delete the line, run `php artisan laneshift:export-config`, and set `CACHE_STORE` back.

**Fallback:** `php artisan laneshift:add fallback` sets `CACHE_STORE=redis` the same way and prints the one command that flips every unlisted route, `php artisan laneshift:fallback rust`. It does not run it for you: that changes what the whole app serves. Check with `php artisan laneshift:fallback status` and undo with `php artisan laneshift:fallback --clear`; both need the Redis store and stop with `laneshift canary/response cache need the Redis cache store` on any other.

## Do this

### Shadow requests

Shadow answers every visitor from the lane, and also asks PHP the same question for a share of GET requests, so you can see where the two differ. PHP's answer is the reference, so **PHP must still answer the same path**: keep your Laravel route and add the lane's version next to it.

```php
// routes/web.php: the reference answer, unchanged
Route::get('/reports/products', fn () => ['products' => [['id' => 1], ['id' => 2]]]);
```

::: code-group
```php [PHP]
// config/laneshift.php
['path' => '/reports/*', 'lane' => 'rust', 'shadow' => true],   // in 'routes'
'shadow' => ['sample' => 1.0, 'report' => storage_path('laneshift/shadow.jsonl')],   // 1.0 = every request, while testing

// then: php artisan laneshift:export-config
```
```rust [Rust]
// The lane gives the same JSON as PHP. Keep it deterministic: a timestamp
// or random id in the body is reported as a difference.
use axum::{routing::get, Json, Router};
use serde_json::json;

fn routes() -> Router {
    Router::new().route("/reports/products", get(|| async {
        Json(json!({ "products": [{ "id": 1 }, { "id": 2 }] }))
    }))
}
```
```go [Go]
// Same JSON as PHP, and deterministic, so a mismatch means something.
mux.HandleFunc("GET /reports/products", func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"products": []map[string]int{{"id": 1}, {"id": 2}}})
})
```
:::

`sample` is the share of requests that are compared (default `0.1`). Lower it in production, where every compared request costs PHP one extra request.

::::: details Other options

### Canary rollout

<ArtHero icon="canary" />

::: code-group
```php [PHP]
// config/laneshift.php
['path' => '/exports/*', 'lane' => 'php', 'methods' => ['GET'], 'canary' => [
    'percent' => 10,                 // 10% of requests go to the canary lane
    'lane' => 'go',                  // the lane being tried; `lane` above is the stable side
    'sticky' => 'session',           // session | ip | none | header:<Name> | cookie:<name>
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

The live percentage is kept in Redis, so start the proxy with the same `REDIS_URL` as Laravel (it uses the cache database and key prefixes that `export-config` wrote). Give a canary route explicit `methods`: the route key the commands use includes them.

`laneshift:dev` starts the canary lane too, even when no route has it as its own `lane`.

### Fallback lane

PHP answers every unlisted route by default. To change that:

::: code-group
```php [PHP]
// config/laneshift.php
'fallback_lane'     => 'rust',   // php (default) | rust | go
'fallback_failover' => 'php',    // optional: retry failed GET/HEAD once on PHP

'routes' => [
    ['path' => '/admin*', 'lane' => 'php'],   // pin what must stay on PHP
    ['path' => '/*', 'lane' => 'php', 'methods' => ['POST', 'PUT', 'PATCH', 'DELETE']],   // keep writes on PHP
],

// then: php artisan laneshift:export-config
```
```rust [Rust]
// serve the pages you have ported. An unknown route is a 404, and a 404 is not retried on PHP.
```
```go [Go]
// serve the pages you have ported. An unknown route is a 404, and a 404 is not retried on PHP.
```
:::

The proxy refuses to start when the fallback lane is not running (it waits about five seconds). `laneshift:dev` starts the fallback lane for you, and waits for it before the proxy starts.

:::::

## Check it works

**Shadow.** Send a few `GET` requests (the second one below is a path where the lane differs from PHP), then read the report:

```bash
for i in 1 2 3 4 5; do curl -s -o /dev/null http://127.0.0.1:8080/reports/products; done
curl -s -o /dev/null http://127.0.0.1:8080/reports/legacy
php artisan laneshift:shadow:report
```

It shows each route's mismatches and timings (times are milliseconds). You should see something like this (numbers differ):

```text
+------------+---+---------+-------+----------+----------+---------+---------+
| route      | n | status≠ | body≠ | lane p50 | lane p95 | php p50 | php p95 |
+------------+---+---------+-------+----------+----------+---------+---------+
| /reports/* | 6 | 0       | 1     | 0        | 2        | 521     | 1888    |
+------------+---+---------+-------+----------+----------+---------+---------+
1 diff(s)
```

The one body difference is `/reports/legacy`, where the scaffolded lane and PHP answer with different JSON. The first PHP requests are slow because PHP was cold. `--fail-on-diff` exits `1` when there is any diff (for CI), and `--json` prints the same summary as JSON. Each compared request is also one line in the report file:

```json
{"ts":"2026-12-17T14:50:28.287106Z","request_id":"3847dcd88159043a5429485749c60461","method":"GET","path":"/reports/legacy","route":"/reports/*","primary":{"lane":"rust","status":200,"ms":0},"shadow":{"lane":"php","status":200,"ms":74},"status_match":true,"body_match":false,"latency_delta_ms":-74}
```

`primary` is the lane that answered the visitor and `shadow` is the PHP replay.

Once a route's comparisons are clean and `shadow` is off its rule, [`laneshift:retire`](/features/retire) lists the PHP code you can delete.

**Canary.** Set it to 100% so the effect is easy to see, then look at which side answers:

```bash
php artisan laneshift:canary set '/exports/*' 100
curl -s -D - -o /dev/null http://127.0.0.1:8080/exports/products | grep -iE '^x-laneshift-(canary|lane)'
php artisan laneshift:canary list
```

```text
set /exports/*: now 100% to go
X-Laneshift-Canary: canary
X-Laneshift-Lane: go
+------------+-----------+--------+------+--------+----------+
| route      | lanes     | config | live | state  | key      |
+------------+-----------+--------+------+--------+----------+
| /exports/* | php -> go | 10%    | 100% | active | e17e2be3 |
+------------+-----------+--------+------+--------+----------+
```

The proxy reads the live percentage at most every 2 seconds, and it reads it when a request arrives, so **the first request after a change can still use the old value**. Send the request twice. A response from the stable side says `X-Laneshift-Canary: stable`. Set the percentage back with `laneshift:canary set '/exports/*' 10`.

**Rollback.** When the canary lane's 5xx rate passes `max_error_rate` the proxy sets the live percentage to `0` by itself, and `list` shows why:

```text
+------------+-----------+--------+------+--------------------------------------------------------------------------------+----------+
| route      | lanes     | config | live | state                                                                          | key      |
+------------+-----------+--------+------+--------------------------------------------------------------------------------+----------+
| /exports/* | php -> go | 10%    | 0%   | rolled back 14:43:52 (5xx rate 98.0% > 5.0% (49 of 50 canary requests in 60s)) | e17e2be3 |
+------------+-----------+--------+------+--------------------------------------------------------------------------------+----------+
```

`laneshift:canary set '/exports/*' 10` starts it again.

**Fallback lane.**

```bash
php artisan laneshift:fallback status
```

You should see something like this (your lane and route count may differ). "Pinned" counts every route whose lane is `php`, a canary route included:

```text
fallback lane: php (config php, live not set)
4 route(s) pinned to php; failover: off
```

Flip it and look at who answers a path no route lists:

```bash
php artisan laneshift:fallback rust
curl -s -D - -o /dev/null http://127.0.0.1:8080/not-listed | grep -iE '^(HTTP|x-laneshift-lane)'
php artisan laneshift:fallback --clear
```

```text
fallback lane: rust (config php, live rust)
4 route(s) pinned to php; failover: off
HTTP/1.1 404 Not Found
X-Laneshift-Lane: rust
fallback lane: php (config php, live not set)
4 route(s) pinned to php; failover: off
```

The `404` is the lane saying it has no such route, which is what a lane that has not ported a page answers. A name that is not `php` or a configured lane is refused: `'bogus' is not php or a configured lane (rust, go).`

::: warning Common mistakes
- **The shadow report is empty** — `No shadow report at …/shadow.jsonl` means nothing was compared yet: the route lacks `shadow: true`, the request is not GET/HEAD, you did not run `export-config` again, or the sample is too low. [Troubleshooting](/features/doctor#troubleshooting)
- **`laneshift canary/response cache need the Redis cache store`** — set `CACHE_STORE=redis` (or `laneshift.flags.store`) and use the same Redis for the proxy.
- **A canary answers `502 laneshift: lane go unavailable`** — nothing listens on the canary lane. `laneshift:dev` starts it; if you run the lanes yourself, start it, and check its URL in `lanes`.
- **A canary fails on a route** — it receives the original request unchanged, so both sides must answer that path. [How the canary works](#how-the-canary-works)
- **A `404` did not fail over** — only 5xx and connection errors do. Writes are never retried. [Fallback lane](#how-the-fallback-lane-works)
:::

## Try it

Diff shadowed requests, slide a canary and flip the fallback lane.

<TryIt>

<ShadowDiffLab/>

<CanaryRollout/>

<FallbackLane/>

</TryIt>

:::: details How it matches Laravel

### How shadowing compares

PHP's answer is the reference; no PHP code changes.

For a route with `shadow: true`, the proxy answers from the configured lane as usual. For a sampled fraction of requests (default `0.1`), **GET and HEAD only**, it also replays the request to PHP and compares:

- status code
- body, after normalization (gzip decoded, JSON keys sorted); bodies over 1 MiB are not diffed
- latency of both sides

Each comparison appends one JSON line to the report file with timestamp, request id, method, path, route, both sides' status and ms, `status_match` and `body_match`.

The user never sees the shadow response. Because only safe methods are replayed, there are no duplicated writes.

### How the canary works

A request is in the canary when `crc32(<sticky key>) % 100 < percent` (`session` = the raw `laravel_session` cookie, `ip` = client IP, `header:<Name>` / `cookie:<name>` = that request value, see [Sticky by tenant](#sticky-by-tenant-or-any-request-value)). Either side of the route may be `php`; the other is `rust` or `go`. The response carries `X-Laneshift-Canary: canary|stable`.

`php artisan laneshift:export-config` validates the options and writes them to `config.json`. The live percentage is a Redis hash `<cache_prefix>laneshift:canary:<md5("METHODS|path")>` (fields `percent`, `rolled_back_at`, `reason`, `updated_at`). The proxy reads it at most every 2 s and it wins over config. If the 5xx rate (or shadow diff rate) passes `max_*` after `min_requests` within `window_seconds`, the proxy writes `percent=0`, `rolled_back_at` and `reason`.

#### Commands

```bash
php artisan laneshift:canary list                     # config vs live percent, rolled back or not
php artisan laneshift:canary set /api/v2/* 50         # 0-100; also re-arms a rolled-back canary
php artisan laneshift:canary promote /api/v2/*        # 100%; then change the route's lane in config
php artisan laneshift:canary rollback /api/v2/*       # 0% now, reason "manual"
```

`<route>` is the path as written in config, or the route key (md5).

#### From PHP

```php
$canary = new Laneshift\Canary(app(Laneshift\RouteMap::class));
$route = $canary->find('/api/v2/*');
$canary->set($route, 25);
$canary->state($route);   // ['percent' => 25, 'rolled_back_at' => null, 'reason' => null, 'updated_at' => ...]
```

Both sides must answer the route's path, since the canary lane receives the original request unchanged. Demo: `/demo/canary`.

#### Sticky by tenant (or any request value)

Move 15% of **tenants** to Go: every request that carries the same `X-Tenant-Id` gets the same lane, whatever session or IP it comes from.

```php
// config/laneshift.php
['path' => '/reports/*', 'lane' => 'php', 'methods' => ['GET'], 'canary' => [
    'percent' => 15, 'lane' => 'go', 'sticky' => 'header:X-Tenant-Id',   // or 'cookie:tenant'
]],
```

<!-- not-checked: needs a running proxy on :8080 with this route exported -->
```js
// node 20+, with percent 15: the same tenant never flips lane
for (const tenant of ['acme', 'globex', 'acme']) {
  const r = await fetch('http://127.0.0.1:8080/reports/summary', { headers: { 'X-Tenant-Id': tenant } })
  console.log(tenant, r.headers.get('x-laneshift-lane'), r.headers.get('x-laneshift-canary'))
}
// acme go canary      (crc32('acme') % 100 = 14, below 15)
// globex php stable   (crc32('globex') % 100 = 18)
// acme go canary
```

The lane for a value is `crc32(value) % 100 < percent`, so you can predict it in a test:

```php
it('keeps a tenant on one lane', function () {
    $inCanary = fn (string $tenant, int $percent) => crc32($tenant) % 100 < $percent;

    expect($inCanary('acme', 10))->toBe($inCanary('acme', 10));  // always the same answer
    // roughly 10% of 1000 tenants are in the canary
    $n = count(array_filter(range(1, 1000), fn ($i) => $inCanary("tenant-$i", 10)));
    expect($n)->toBeBetween(60, 140);
});
```

#### How the proxy decides

- **Route key.** `md5("METHODS|path")`: the route's methods upper-case, sorted, joined with `,`, then `|` and the path pattern as written in config (`GET,POST|/products*`). A route without `methods` has an empty method part (`|/products*`), so give canary routes explicit `methods` and every tool computes the same key.
- **Sticky `session`** uses the raw `laravel_session` cookie, then any `*_session` or `*-session` cookie, then the client IP. `none` picks at random per request.
- **Sticky `header:<Name>` / `cookie:<name>`** buckets by that request value (header lookup is case-insensitive, cookie names are exact), so `percent` is a share of tenants, not of sessions. A missing or empty value falls back to `session`. Both names must be valid HTTP tokens; anything else is refused by `laneshift:export-config` and by the proxy at load. `user` (the authenticated user id) is not offered: Laravel encrypts the session cookie with `APP_KEY` and keeps the user id in the session store, so the proxy cannot read it without PHP's help. Send the id yourself in a header or a plain cookie.
- **Forced lane and rollback** do not look at the sticky key: `X-Laneshift-Force-Lane` bypasses the canary, and rollback counts the canary lane's answers whichever key picked them.
- **Rollback.** Rates are fractions (`0.05` = 5%). Only requests the canary lane answered count; the defaults are `min_requests: 20` and `window_seconds: 60`. A rollback writes `percent=0`, `rolled_back_at`, `reason` and `updated_at`, logs an event (shown in the console) and holds even while an older Redis read is still in flight. To re-arm, write a new percent and delete `rolled_back_at` and `reason` (what `laneshift:canary set` does).
- Redis unreachable: the proxy keeps the last state it knew and never blocks a request on it.

Live demo with a slider, an induced failure and the console embedded: `/demo/canary-live`.

### How the fallback lane works

```
┌─ route says lane: php ─────────────▶ php   (pinned: artisan pages, writes)
request ─▶ proxy ─────┼─ route says lane: rust / go ───────▶ that lane
                      └─ no route matches ─▶ fallback_lane ─▶ php | rust | go
                                                  │
                          5xx or connect error, GET/HEAD,
                          fallback_failover = php ──▶ retry once on php
```

A route that names a lane always keeps it. The fallback only decides what is left.

#### Set it

Pins are ordinary routes (first match wins), so put them before any catch-all. `lane: php` is allowed on any route.

Flip it live, no deploy, no restart:

```bash
php artisan laneshift:fallback rust      # the proxy picks it up within a second
php artisan laneshift:fallback status    # effective lane, config value, live value, number of pins
php artisan laneshift:fallback --clear   # back to config
```

That writes the Redis string `<cache_prefix>laneshift:fallback` (`php|rust|go`; anything else is ignored). It wins over config, like the [canary](#canary-rollout) state. If Redis is down the proxy keeps the last good value.

#### One lane per visitor

The override above is global: it moves everybody. To let one visitor try a lane without touching anyone else, name a cookie:

```php
'fallback_cookie' => 'laneshift_lane',   // default null: the cookie is ignored
```

A request carrying that cookie with a configured lane name uses it as its own fallback (cookie, then Redis, then config). Routes that name a lane, pins and canaries still win. Only opt in when every unmatched route is safe to serve from any lane: a visitor can set any cookie they like.

##### Failover in tests and in the numbers

A request that forces its lane (`X-Laneshift-Force-Lane`, local development only, see [Contracts](/features/contracts#contracts-test)) still fails over to PHP when that lane fails with 5xx or cannot be reached, as long as `fallback_failover` is `php` and the method is GET or HEAD. The response is PHP's page, so look for the header to tell it from the lane's own answer:

```php
$r = Http::withHeaders(['X-Laneshift-Force-Lane' => 'rust'])->get('http://127.0.0.1:8080/widgets');

expect($r->header('X-Laneshift-Lane'))->toBe('php')         // who answered
    ->and($r->header('X-Laneshift-Failover'))->toBe('rust') // the lane that failed
    ->and($r->header('X-Laneshift-Forced'))->toBe('rust');  // what the request asked for
```

The visitor gets a page, but the failed lane is **charged with an error**. After one failed-over request:

```text
$ php artisan laneshift:top --once
| lane | rps | p50 | p95 | p99 | errors | inflight |
| rust | 0.0 | 1.9 ms | 1.9 ms | 1.9 ms | 1 | 0 |
```

`errors` for `rust` in `GET /__laneshift/stats`, the console card and `laneshift:top` goes up by one for each failover, and the lane's `requests` count includes it. Older releases counted PHP's 200 against the lane, so a lane that only ever failed over showed zero errors.

A page cannot read its own response headers, so the proxy also mirrors them into `Server-Timing` (`lane;desc="rust"`, plus `pin;desc="…"` and `failover;desc="…"`). Add `'pinned' => 'why'` to a `lane: php` route and the reason comes back as `X-Laneshift-Pinned`.

#### What the proxy does

- `X-Laneshift-Lane` is the lane that **really answered**, also after a failover (`php`, plus `X-Laneshift-Failover: rust`, which names the lane that failed). The access log records the same. A request that forces a lane (`X-Laneshift-Force-Lane`, local development only) fails over the same way and still carries `X-Laneshift-Forced`.
- A failover is **still an error for the lane that failed**: the visitor gets PHP's page, but that lane's `errors` count in `GET /__laneshift/stats`, the console and `laneshift:top` goes up by one (and its `requests` by one). Canary rollback and ramp read the canary's own counters, and only matched routes are canaried and never fail over, so they are unaffected.
- [Shadow requests](#shadow-requests) are unchanged: only `shadow: true` routes shadow, and the replay always goes to PHP.
- `laneshift-proxy` refuses to start when the effective fallback lane is not healthy (it retries for about five seconds), unless you pass `--force`. A config reload that names an unreachable fallback lane is rejected and the old config stays.
- `GET /__laneshift/fallback` needs the same access as the [console](/features/console#access-rules-in-detail). It shows `{lane, source, cookie, origin, lanes, configured, failover, failovers, served}`. The failover count is the real number of retries since the proxy started.
- `php artisan laneshift:doctor` **warns** (it does not fail) when the fallback lane is unhealthy, when the fallback is not PHP and nothing is pinned to PHP, or when a pin is a GET catch-all (`/*`) that would leave the fallback lane nothing to do.

#### When to move the fallback

Move it when most of your traffic is pages the lane can already render the same way PHP does: static assets, marketing and docs pages, read-only JSON, pages whose data is a database read plus the shared session. You pay no PHP boot for those, and you can still pin the rest.

Keep PHP as the fallback when:

- the long tail of routes is Blade, Eloquent relations, policies, events or anything else you have not ported. A lane answers `404` for a route it does not know, and a `404` is not a failover (only 5xx and connection errors are).
- most requests write. Writes are never retried, and no lane implements your controllers.
- you cannot yet run the [shadow](#shadow-requests) comparison for the routes you are about to move.

Moving the fallback is the same safe loop as moving one route: shadow, canary, then promote. Pin first, flip second, and watch `X-Laneshift-Lane` and the failover count.

#### Speed: measure the server, not the language

PHP's numbers depend on how PHP is served. `php artisan serve` is a development server (the demo starts it with four workers). PHP-FPM or Octane (FrankenPHP, Swoole) is what production uses. `demo/run.sh` picks one with `PHP_SERVER=artisan` (default), `fpm` or `octane`; it only uses what is already installed and prints how to install the rest. The server that answered is sent as `X-Laneshift-Php-Server`, [`laneshift-bench`](/features/bench) records it in `docs/bench/results.json`, and the demo's bench page says "PHP server measured: …" or "not recorded". A comparison run on `artisan` says nothing about PHP-FPM.

#### Demo

The demo keeps `fallback_lane` on `php`: every page of the demo (shop, cart, checkout, the `/demo/*` pages, the docs and the site) is rendered by PHP, and Rust and Go only answer the API endpoints the demo and these widgets call. The fallback lane is for your own app, where you move the long tail one route at a time.

::::
