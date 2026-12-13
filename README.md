<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="art/readme/hero-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="art/readme/hero-light.svg">
    <img alt="laneshift. Keep Laravel. Move the hot routes to Rust or Go." src="art/readme/hero-dark.svg" width="100%">
  </picture>
</p>

# laneshift

**Run selected routes of an existing Laravel app in Rust or Go, behind one domain. PHP keeps serving everything else.**

[Documentation](docs/index.md) · [Run the demo](#try-the-demo) · [Add it to your app](#add-it-to-your-app) · [Status and limits](#status-and-limitations)

The lanes share sessions, auth, CSRF, cache, locks and queues with Laravel by reading and writing the same formats: the lanes talk to Redis and SQL directly, not through PHP.

Not on Laravel? The adapters for [Rails](adapters/rails/README.md) and [AdonisJS](adapters/adonis/README.md) put the same proxy in front of those apps.

## How a request flows

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="art/readme/flow-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="art/readme/flow-light.svg">
    <img alt="The client calls laneshift-proxy. The proxy matches the route map (first match wins), applies canary, rate limit and response cache where configured, forwards to the Rust, Go or PHP lane, and writes an access log line. Shadowed routes also replay GET and HEAD to PHP. All lanes share Redis and SQL state." src="art/readme/flow-dark.svg" width="100%">
  </picture>
</p>

A route no rule matches goes to PHP (or to a [fallback lane](docs/rollout.md#send-everything-else-to-a-lane) if you set one).

The pages in [`docs/`](docs/index.md) read best as a site: `./run.sh` serves them at `/docs/`.

## Three lanes

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="art/readme/lanes-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="art/readme/lanes-light.svg">
    <img alt="PHP is the default lane: your Laravel app. Rust uses the crate in crates/laneshift. Go uses the module in go/." src="art/readme/lanes-light.svg" width="100%">
  </picture>
</p>

A lane is an HTTP server on a local port that answers `GET /__laneshift/health`. The [Rust API](docs/reference/rust.md) and [Go API](docs/reference/go.md) are the helper libraries for writing one.

## The route map

One file, `config/laneshift.php`. Rules are read top to bottom and the first match wins. `*` matches any characters, including `/`.

```php
<?php

return [
    'lanes' => [
        'rust' => ['url' => 'http://127.0.0.1:7001'],
        'go'   => ['url' => 'http://127.0.0.1:7002'],
    ],

    'routes' => [
        ['path' => '/search*',  'lane' => 'rust'],
        ['path' => '/export/*', 'lane' => 'go', 'methods' => ['GET', 'POST']],

        // answer from Rust, replay GET/HEAD to PHP and record the differences
        ['path' => '/api/v2/*', 'lane' => 'rust', 'shadow' => true],

        // send 10% to Go, set it back to 0% if Go starts failing
        ['path' => '/reports/*', 'lane' => 'php', 'canary' => [
            'percent' => 10, 'lane' => 'go', 'sticky' => 'ip',
            'rollback' => ['max_error_rate' => 0.05, 'min_requests' => 50, 'window_seconds' => 60],
        ]],

        // cache a PHP page at the proxy, forget it by tag
        ['path' => '/catalog', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['products']]],
    ],

    'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],
];
```

`php artisan laneshift:export-config` writes it to `storage/laneshift/config.json`, which the proxy and the lanes read. Full options: [Route map](docs/move-a-route.md).

## Features

### Routing and lanes

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/route-map.svg" width="28" alt=""> <a href="docs/move-a-route.md"><b>Route map</b></a><br>One PHP config decides which lane answers which path.</td>
<td width="33%" valign="top"><img src="art/readme/icons/scaffold.svg" width="28" alt=""> <a href="docs/quick-start.md"><b>Lane scaffolding</b></a><br><code>laneshift:install</code> writes the config and starter lanes.</td>
<td width="33%" valign="top"><img src="art/readme/icons/proxy.svg" width="28" alt=""> <a href="docs/operate.md#use-your-own-proxy"><b>Proxy</b></a><br><code>laneshift-proxy</code>, or generated Caddy, Nginx or Traefik rules.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/health.svg" width="28" alt=""> <a href="docs/operate.md#health"><b>Health contract</b></a><br>The proxy aggregates every lane's health check.</td>
<td valign="top"><img src="art/readme/icons/doctor.svg" width="28" alt=""> <a href="docs/operate.md#doctor"><b>Doctor</b></a><br>One command that reports what is misconfigured.</td>
<td valign="top"><img src="art/readme/icons/suggest.svg" width="28" alt=""> <a href="docs/move-a-route.md#start-a-lane"><b>make:lane and suggest</b></a><br>Scaffold a lane; rank routes that look safe to move.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/logs.svg" width="28" alt=""> <a href="docs/rollout.md#send-everything-else-to-a-lane"><b>Fallback lane</b></a><br>Choose which lane takes unmatched requests.</td>
<td></td><td></td>
</tr>
</table>

### Auth and state

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/sessions.svg" width="28" alt=""> <a href="docs/login.md"><b>Sessions, auth, CSRF</b></a><br>Lanes read Laravel's cookie and session store.</td>
<td width="33%" valign="top"><img src="art/readme/icons/sanctum.svg" width="28" alt=""> <a href="docs/login.md#api-tokens"><b>Sanctum tokens</b></a><br>Bearer tokens checked against <code>personal_access_tokens</code>.</td>
<td width="33%" valign="top"><img src="art/readme/icons/cache.svg" width="28" alt=""> <a href="docs/data.md#cache-and-locks"><b>Cache and locks</b></a><br>Same Redis keys and value format as Laravel.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/queue.svg" width="28" alt=""> <a href="docs/send-work.md#queued-job"><b>Queue bridge</b></a><br>Push and consume Laravel's Redis job payloads.</td>
<td valign="top"><img src="art/readme/icons/models.svg" width="28" alt=""> <a href="docs/data.md#database"><b>Model import</b></a><br>Generate Rust and Go structs from Eloquent models.</td>
<td valign="top"><img src="art/readme/icons/rate-limit.svg" width="28" alt=""> <a href="docs/operate.md#rate-limit"><b>Rate limiting</b></a><br>One Redis counter for PHP, lanes and proxy.</td>
</tr>
</table>

### Safety and migration

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/shadow.svg" width="28" alt=""> <a href="docs/rollout.md#shadow"><b>Shadow requests</b></a><br>Compare a lane with PHP on live GET traffic.</td>
<td width="33%" valign="top"><img src="art/readme/icons/canary.svg" width="28" alt=""> <a href="docs/rollout.md#canary"><b>Canary rollout</b></a><br>Shift a percentage; roll back on errors or diffs.</td>
<td width="33%" valign="top"><img src="art/readme/icons/flags.svg" width="28" alt=""> <a href="docs/rollout.md#feature-flags"><b>Flags and maintenance</b></a><br>Shared flags; lanes honour <code>artisan down</code>.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/compose.svg" width="28" alt=""> <a href="docs/operate.md#docker-compose"><b>Docker compose</b></a><br>Generate compose and Dockerfiles for the stack.</td>
<td></td><td></td>
</tr>
</table>

### Performance and observability

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/bench.svg" width="28" alt=""> <a href="docs/operate.md#benchmarks"><b>Benchmarks</b></a><br>Measure the same endpoint in each lane.</td>
<td width="33%" valign="top"><img src="art/readme/icons/tracing.svg" width="28" alt=""> <a href="docs/operate.md#logs-and-tracing"><b>Tracing and JSON logs</b></a><br>Request id, W3C <code>traceparent</code>, optional OTLP.</td>
<td width="33%" valign="top"><img src="art/readme/icons/response-cache.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#response-cache"><b>Response cache</b></a><br>Cache GET/HEAD at the proxy, invalidate by tag.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/console.svg" width="28" alt=""> <a href="docs/operate.md#console"><b>Live console</b></a><br>Per-lane rate, latency and errors in the browser.</td>
<td valign="top"><img src="art/readme/icons/streaming.svg" width="28" alt=""> <a href="docs/move-a-route.md#streaming"><b>SSE and WebSocket</b></a><br>Streams flushed per write; upgrades tunnelled.</td>
<td></td>
</tr>
</table>

### Security and data

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/signed-urls.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#signed-urls"><b>Signed URLs</b></a><br>Make and verify Laravel's signatures.</td>
<td width="33%" valign="top"><img src="art/readme/icons/crypt.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#crypt-and-hash"><b>Crypt and Hash</b></a><br><code>APP_KEY</code> encryption, bcrypt and argon2id.</td>
<td width="33%" valign="top"><img src="art/readme/icons/validation.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#validation"><b>Validation</b></a><br>A subset of Laravel's rules, with its messages.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/resources.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#resources-and-pagination"><b>Resources and pagination</b></a><br>Laravel-shaped <code>data</code>, <code>links</code> and <code>meta</code>.</td>
<td valign="top"><img src="art/readme/icons/storage.svg" width="28" alt=""> <a href="docs/data.md#storage"><b>Storage and broadcasting</b></a><br>Local and S3 disks; Reverb/Pusher events.</td>
<td></td>
</tr>
</table>

### Frameworks

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/dev.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#inertia"><b>Inertia</b></a><br>Rust and Go lanes can answer Inertia pages.</td>
<td width="33%" valign="top"><img src="art/readme/icons/helper-php.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#livewire"><b>Livewire stays on PHP</b></a><br>The proxy pins Livewire traffic to PHP.</td>
<td width="33%" valign="top"><img src="art/readme/icons/export-config.svg" width="28" alt=""> <a href="docs/reference/laravel-features.md#contracts"><b>Contracts and attributes</b></a><br><code>#[Lane]</code> on controllers; typed DTOs to OpenAPI, Rust, Go.</td>
</tr>
</table>

## Try the demo

A small Laravel shop with a Rust lane and a Go lane, plus the docs and site, on one origin.

**Needs:** PHP 8.2+ with the `redis` extension, Composer, Go 1.26.2+, Rust (`cargo`), Node and npm, and `redis-server` (on macOS, DBngin's is found automatically).

```bash
git clone https://github.com/dply-io/laneshift
cd laneshift
./run.sh
```

Then open `http://localhost:8080/demo/home` and log in with `demo@example.com` / `password`. The first run installs dependencies and compiles the lanes, so give it a few minutes. It starts a private Redis on port 6390. Ctrl-C stops everything.

Ports in use? `PORT=9090 PHP_PORT=8123 RUST_PORT=7101 GO_PORT=7102 REDIS_PORT=6395 ./run.sh`

Verified from a clean clone on macOS 27 (arm64) with PHP 8.5, Go 1.26.4, Rust 1.100, Node 26 and Redis 7.0. Linux and Windows have not been tried. There is no hosted demo.

<p><img src="art/readme/shots/console.png" width="100%" alt="The proxy's live console showing request rate and latency for the PHP, Rust and Go lanes"></p>

<table>
<tr>
<td width="50%"><img src="art/readme/shots/demo-home.png" alt="Demo home page"><br><sub>Demo home</sub></td>
<td width="50%"><img src="art/readme/shots/demo-shadow.png" alt="Shadow requests demo page"><br><sub>Shadow requests demo</sub></td>
</tr>
<tr>
<td><img src="art/readme/shots/docs-feature.png" alt="Documentation page for shadow requests"><br><sub>Docs</sub></td>
<td><img src="art/readme/shots/site.png" alt="Marketing site home page"><br><sub>Site</sub></td>
</tr>
</table>

## Add it to your app

**Needs:** Laravel 11, 12 or 13. On a new Laravel 13 app, lanes that read sessions need [two settings changed](docs/reference/compatibility.md). The package is not on Packagist, so point Composer at this repository:

```bash
composer config repositories.laneshift git https://github.com/dply-io/laneshift
composer require dply-io/laneshift:dev-main
php artisan laneshift:install        # config/laneshift.php, lanes/rust, lanes/go
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)   # any directory on your PATH
```

Add one rule per lane to `config/laneshift.php` (`doctor` and the health check expect every configured lane to be running):

```php
['path' => '/search*',  'lane' => 'rust'],
['path' => '/export/*', 'lane' => 'go'],
```

Run PHP, the lanes you use and the proxy together:

```bash
php artisan laneshift:dev            # http://127.0.0.1:8080
curl http://127.0.0.1:8080/search    # Hello from Rust! path=/search
curl http://127.0.0.1:8080/export/a  # Hello from Go! path=/export/a
php artisan laneshift:doctor         # in a second terminal
```

The scaffolded lanes are hello-world servers with no dependencies. Add the [Rust crate](docs/reference/rust.md) or [Go module](docs/reference/go.md) when a handler needs sessions, cache or queues. [`laneshift:make:lane`](docs/move-a-route.md#start-a-lane) creates a fuller one.

## Status and limitations

Early. The only release is `v0.1.0`, nothing is published to Packagist or crates.io, and there is no CI. Treat it as something to evaluate, not to put in front of production traffic without your own testing.

- **Laravel middleware does not run on lane routes.** Auth, throttling, policies and logging must be done in the lane. Helpers exist for some of these.
- **Sessions:** `redis` and `database` stores, PHP or JSON serialization. See [compatibility](docs/reference/compatibility.md).
- **Shadowing** covers GET and HEAD only.
- **Generated Caddy, Nginx and Traefik rules** cannot shadow, and approximate non-prefix globs. Canary, response cache and the console are part of `laneshift-proxy`.
- **Livewire** components always run on PHP.
- **Inertia:** no scroll or live props, `rescue` or SSR; session writes need the Redis driver.
- **Storage and broadcasting:** S3 is tested against an in-process fake and event signing against `pusher-php-server`; not tried against MinIO or a real Reverb.
- **Demo and site:** the demo serves PHP with `artisan serve` and has a switch that makes a lane fail on purpose to show rollback. The route animation on the marketing site is simulated.
- **Benchmarks** in [`docs/bench/results.json`](docs/bench/results.json) come from one machine running PHP's development server. Do not read them as production numbers.
- **License:** MIT, see [LICENSE](LICENSE).

## Repository

| Path | What |
|---|---|
| `src/` | Laravel package (`laneshift:*` commands) |
| `proxy/` | `laneshift-proxy` (Go) |
| `crates/laneshift/` | Rust helper crate |
| `go/` | Go helper module |
| `demo/`, `docs/`, `site/` | demo app and lanes, documentation, marketing site |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | the contracts every part follows |

Tests:

```bash
composer install && vendor/bin/pest
(cd go && go test ./...)                                  # needs redis-server on PATH
(cd proxy && go test ./...)
(cd crates/laneshift && cargo test --features axum)       # set REDIS_URL to a throwaway Redis
```

README graphics are generated by `node scripts/art/readme.mjs`.
