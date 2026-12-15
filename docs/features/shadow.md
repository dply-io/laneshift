# Shadow, canary and fallback

<ArtHero section />

Move traffic to Rust or Go a little at a time. Shadow compares a lane with PHP on real traffic, canary sends a small share of one route first and pulls it back if errors rise, and the fallback lane chooses who answers every route you have not listed.

First: [Before you start](/quick-start#before-you-start).

::: info At a glance
- **Does:** moves traffic to a lane in steps: compare with PHP, then a small share, then a default lane.
- **Need it when:** you want to prove a lane is right on real traffic before it takes over.
- **Start with:** `'shadow' => true` on a route, see [Shadow requests](#shadow-requests).
:::

## Do this

### Shadow requests

::: code-group
```php [PHP]
// config/laneshift.php
['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],   // in 'routes'
'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],

// then: php artisan laneshift:export-config
```
```rust [Rust]
// Nothing to add: respond deterministically. Avoid timestamps/random ids
// in JSON, or the diff will flag them.
```
```go [Go]
// Same: keep output deterministic so mismatches mean something.
```
:::

### Canary rollout

<ArtHero icon="canary" />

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

The live percentage is kept in Redis, so start the proxy with the same `REDIS_URL` as Laravel (it uses the cache database and key prefixes that `export-config` wrote).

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

## Check it works

**Shadow.** Send a few `GET` requests (set `sample` to `1.0` while testing, then export again), then:

```bash
php artisan laneshift:shadow:report
```

It shows each route's mismatches and timings. You should see something like this (numbers differ):

```text
+-----------+-----+---------+-------+----------+----------+---------+---------+
| route     | n   | status≠ | body≠ | lane p50 | lane p95 | php p50 | php p95 |
+-----------+-----+---------+-------+----------+----------+---------+---------+
| /api/v2/* | 229 | 1       | 1     | 0        | 10       | 29      | 182     |
| /api/v3/* | 100 | 0       | 0     | 0        | 1        | 20      | 29      |
+-----------+-----+---------+-------+----------+----------+---------+---------+
2 diff(s)
```

**Canary.**

```bash
php artisan laneshift:canary set '/api/v2/*' 100
curl -s -D - -o /dev/null http://127.0.0.1:8080/api/v2/products
```

After a couple of seconds the response says `X-Laneshift-Canary: canary`. Set it back with `set '/api/v2/*' 10`.

**Fallback lane.**

```bash
php artisan laneshift:fallback status
```

You should see something like this (your lane and route count may differ):

```text
fallback lane: php (config php, live not set)
29 route(s) pinned to php; failover: php
```

Then request a page your lane serves and no route lists. `X-Laneshift-Lane` names the fallback lane.

::: warning Common mistakes
- **The shadow report is empty** — the route lacks `shadow: true`, the request is not GET/HEAD, or the sample is too low. [Troubleshooting](/features/doctor#troubleshooting)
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

A request is in the canary when `crc32(<sticky key>) % 100 < percent` (`session` = the raw `laravel_session` cookie, `ip` = client IP). Either side of the route may be `php`; the other is `rust` or `go`. The response carries `X-Laneshift-Canary: canary|stable`.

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

#### How the proxy decides

- **Route key.** `md5("METHODS|path")`: the route's methods upper-case, sorted, joined with `,`, then `|` and the path pattern as written in config (`GET,POST|/products*`). A route without `methods` has an empty method part (`|/products*`), so give canary routes explicit `methods` and every tool computes the same key.
- **Sticky `session`** uses the raw `laravel_session` cookie, then any `*_session` or `*-session` cookie, then the client IP. `none` picks at random per request.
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

A page cannot read its own response headers, so the proxy also mirrors them into `Server-Timing` (`lane;desc="rust"`, plus `pin;desc="…"` and `failover;desc="…"`). Add `'pinned' => 'why'` to a `lane: php` route and the reason comes back as `X-Laneshift-Pinned`.

#### What the proxy does

- `X-Laneshift-Lane` is the lane that **really answered**, also after a failover (`php`, plus `X-Laneshift-Failover: rust`). The access log records the same.
- [Shadow requests](#shadow-requests) are unchanged: only `shadow: true` routes shadow, and the replay always goes to PHP.
- `laneshift-proxy` refuses to start when the effective fallback lane is not healthy (it retries for about five seconds), unless you pass `--force`. A config reload that names an unreachable fallback lane is rejected and the old config stays.
- `GET /__laneshift/fallback` shows `{lane, source, cookie, origin, lanes, configured, failover, failovers, served}`. The failover count is the real number of retries since the proxy started.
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

The header of every page (site, docs, shop, demo) has a lane menu and a badge. The menu sets your `laneshift_lane` cookie; the badge shows which lane actually answered the page you are on, and why when it is not the one you picked. Pages only Laravel can serve (artisan reports, Livewire, the Inertia PHP adapter, login, writes) say **pinned**. [`demo/serve-matrix.md`](https://github.com/dply-io/laneshift/blob/main/demo/serve-matrix.md) lists every route, who can serve it and why a pin is a pin. The cross-lane test crawls every page and file under each lane and compares them with PHP's.

::::
