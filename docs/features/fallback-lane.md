# Fallback lane

Choose who answers every route you have not listed: PHP (the default), Rust or Go.

## Do this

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

```bash
php artisan laneshift:fallback status
```

Then request a page your lane serves and no route lists. `X-Laneshift-Lane` names the fallback lane.

## Try it

<FallbackLane/>

:::: details How it matches Laravel

Without this setting, the route map sends a few routes to Rust or Go and everything else to PHP. The fallback lane makes "everything else" a setting.

```
┌─ route says lane: php ─────────────▶ php   (pinned: artisan pages, writes)
request ─▶ proxy ─────┼─ route says lane: rust / go ───────▶ that lane
                      └─ no route matches ─▶ fallback_lane ─▶ php | rust | go
                                                  │
                          5xx or connect error, GET/HEAD,
                          fallback_failover = php ──▶ retry once on php
```

A route that names a lane always keeps it. The fallback only decides what is left.

### Set it

```php
// config/laneshift.php
'fallback_lane'     => 'rust',   // php (default) | rust | go
'fallback_failover' => 'php',    // optional: retry failed GET/HEAD once on PHP

'routes' => [
    ['path' => '/admin*',        'lane' => 'php'],   // pinned: needs Blade/Eloquent/artisan
    ['path' => '/horizon*',      'lane' => 'php'],
    // last: no lane implements writes outside its own routes, keep them on PHP
    ['path' => '/*', 'lane' => 'php', 'methods' => ['POST', 'PUT', 'PATCH', 'DELETE']],
],
```

Pins are ordinary routes (first match wins), so put them before any catch-all. `lane: php` is allowed on any route.

Flip it live, no deploy, no restart:

```bash
php artisan laneshift:fallback rust      # the proxy picks it up within a second
php artisan laneshift:fallback status    # effective lane, config value, live value, number of pins
php artisan laneshift:fallback --clear   # back to config
```

That writes the Redis string `<cache_prefix>laneshift:fallback` (`php|rust|go`; anything else is ignored). It wins over config, like the [canary](/features/canary) state. If Redis is down the proxy keeps the last good value.

### One lane per visitor

The override above is global: it moves everybody. To let one visitor try a lane without touching anyone else, name a cookie:

```php
'fallback_cookie' => 'laneshift_lane',   // default null: the cookie is ignored
```

A request carrying that cookie with a configured lane name uses it as its own fallback (cookie, then Redis, then config). Routes that name a lane, pins and canaries still win. Only opt in when every unmatched route is safe to serve from any lane: a visitor can set any cookie they like.

A page cannot read its own response headers, so the proxy also mirrors them into `Server-Timing` (`lane;desc="rust"`, plus `pin;desc="…"` and `failover;desc="…"`). Add `'pinned' => 'why'` to a `lane: php` route and the reason comes back as `X-Laneshift-Pinned`.

### What the proxy does

- `X-Laneshift-Lane` is the lane that **really answered**, also after a failover (`php`, plus `X-Laneshift-Failover: rust`). The access log records the same.
- [Shadow requests](/features/shadow) are unchanged: only `shadow: true` routes shadow, and the replay always goes to PHP.
- `laneshift-proxy` refuses to start when the effective fallback lane is not healthy (it retries for about five seconds), unless you pass `--force`. A config reload that names an unreachable fallback lane is rejected and the old config stays.
- `GET /__laneshift/fallback` shows `{lane, source, cookie, origin, lanes, configured, failover, failovers, served}`. The failover count is the real number of retries since the proxy started.
- `php artisan laneshift:doctor` **warns** (it does not fail) when the fallback lane is unhealthy, when the fallback is not PHP and nothing is pinned to PHP, or when a pin is a GET catch-all (`/*`) that would leave the fallback lane nothing to do.

### When to move the fallback

Move it when most of your traffic is pages the lane can already render the same way PHP does: static assets, marketing and docs pages, read-only JSON, pages whose data is a database read plus the shared session. You pay no PHP boot for those, and you can still pin the rest.

Keep PHP as the fallback when:

- the long tail of routes is Blade, Eloquent relations, policies, events or anything else you have not ported. A lane answers `404` for a route it does not know, and a `404` is not a failover (only 5xx and connection errors are).
- most requests write. Writes are never retried, and no lane implements your controllers.
- you cannot yet run the [shadow](/features/shadow) comparison for the routes you are about to move.

Moving the fallback is the same safe loop as moving one route: shadow, canary, then promote. Pin first, flip second, and watch `X-Laneshift-Lane` and the failover count.

### Speed: measure the server, not the language

PHP's numbers depend on how PHP is served. `php artisan serve` is a development server (the demo starts it with four workers). PHP-FPM or Octane (FrankenPHP, Swoole) is what production uses. `demo/run.sh` picks one with `PHP_SERVER=artisan` (default), `fpm` or `octane`; it only uses what is already installed and prints how to install the rest. The server that answered is sent as `X-Laneshift-Php-Server`, [`laneshift-bench`](/features/bench) records it in `docs/bench/results.json`, and the demo's bench page says "PHP server measured: …" or "not recorded". A comparison run on `artisan` says nothing about PHP-FPM.

### Demo

The header of every page (site, docs, shop, demo) has a lane menu and a badge. The menu sets your `laneshift_lane` cookie; the badge shows which lane actually answered the page you are on, and why when it is not the one you picked. Pages only Laravel can serve (artisan reports, Livewire, the Inertia PHP adapter, login, writes) say **pinned**. [`demo/serve-matrix.md`](https://github.com/dply-io/laneshift/blob/main/demo/serve-matrix.md) lists every route, who can serve it and why a pin is a pin. The cross-lane test crawls every page and file under each lane and compares them with PHP's.

::::
