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

## How a request flows

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="art/readme/flow-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="art/readme/flow-light.svg">
    <img alt="The client calls laneshift-proxy. The proxy matches the route map (first match wins), applies canary, rate limit and response cache where configured, forwards to the Rust, Go or PHP lane, and writes an access log line. Shadowed routes also replay GET and HEAD to PHP. All lanes share Redis and SQL state." src="art/readme/flow-dark.svg" width="100%">
  </picture>
</p>

A route no rule matches goes to PHP (or to a [fallback lane](docs/features/shadow.md) if you set one).

The pages in [`docs/`](docs/index.md) use interactive components that GitHub does not render; `./run.sh` serves them properly at `/docs/`.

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
            'percent' => 10, 'lane' => 'go', 'sticky' => 'ip', // or 'header:X-Tenant-Id' / 'cookie:tenant' to move whole tenants
            'rollback' => ['max_error_rate' => 0.05, 'min_requests' => 50, 'window_seconds' => 60],
        ]],

        // cache a PHP page at the proxy, forget it by tag
        ['path' => '/catalog', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['products']]],
    ],

    'shadow' => ['sample' => 0.1, 'report' => storage_path('laneshift/shadow.jsonl')],
];
```

`php artisan laneshift:export-config` writes it to `storage/laneshift/config.json`, which the proxy and the lanes read. Full options: [Route map](docs/features/route-map.md).

## Features

### Routing and lanes

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/route-map.svg" width="28" alt=""> <a href="docs/features/route-map.md"><b>Route map</b></a><br>One PHP config decides which lane answers which path.</td>
<td width="33%" valign="top"><img src="art/readme/icons/scaffold.svg" width="28" alt=""> <a href="docs/features/make-lane.md"><b>Lane scaffolding</b></a><br><code>laneshift:install</code> writes the config and starter lanes.</td>
<td width="33%" valign="top"><img src="art/readme/icons/proxy.svg" width="28" alt=""> <a href="docs/features/proxy.md"><b>Proxy</b></a><br><code>laneshift-proxy</code>, or generated Caddy, Nginx or Traefik rules.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/health.svg" width="28" alt=""> <a href="docs/features/doctor.md"><b>Health check</b></a><br>The proxy aggregates every lane's health check.</td>
<td valign="top"><img src="art/readme/icons/doctor.svg" width="28" alt=""> <a href="docs/features/doctor.md"><b>Doctor</b></a><br>One command that reports what is misconfigured.</td>
<td valign="top"><img src="art/readme/icons/suggest.svg" width="28" alt=""> <a href="docs/features/make-lane.md"><b>make:lane and suggest</b></a><br>Scaffold a lane; rank routes that look safe to move.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/logs.svg" width="28" alt=""> <a href="docs/features/shadow.md"><b>Fallback lane</b></a><br>Choose which lane takes unmatched requests.</td>
<td></td><td></td>
</tr>
</table>

### Auth and state

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/sessions.svg" width="28" alt=""> <a href="docs/features/sessions.md"><b>Sessions, auth, CSRF</b></a><br>Lanes read Laravel's cookie and session store.</td>
<td width="33%" valign="top"><img src="art/readme/icons/sanctum.svg" width="28" alt=""> <a href="docs/features/sanctum.md"><b>Sanctum tokens</b></a><br>Bearer tokens checked against <code>personal_access_tokens</code>.</td>
<td width="33%" valign="top"><img src="art/readme/icons/cache.svg" width="28" alt=""> <a href="docs/features/cache.md"><b>Cache and locks</b></a><br>Same Redis keys and value format as Laravel.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/queue.svg" width="28" alt=""> <a href="docs/features/cache.md"><b>Queue bridge</b></a><br>Push and consume Laravel's Redis job payloads.</td>
<td valign="top"><img src="art/readme/icons/models.svg" width="28" alt=""> <a href="docs/features/models.md"><b>Model import</b></a><br>Generate Rust and Go structs from Eloquent models.</td>
<td valign="top"><img src="art/readme/icons/rate-limit.svg" width="28" alt=""> <a href="docs/features/rate-limit.md"><b>Rate limiting</b></a><br>One Redis counter for PHP, lanes and proxy.</td>
</tr>
</table>

### Safety and migration

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/shadow.svg" width="28" alt=""> <a href="docs/features/shadow.md"><b>Shadow requests</b></a><br>Compare a lane with PHP on live GET traffic.</td>
<td width="33%" valign="top"><img src="art/readme/icons/canary.svg" width="28" alt=""> <a href="docs/features/shadow.md"><b>Canary rollout</b></a><br>Shift a percentage; roll back on errors or diffs.</td>
<td width="33%" valign="top"><img src="art/readme/icons/flags.svg" width="28" alt=""> <a href="docs/features/flags-maintenance.md"><b>Flags and maintenance</b></a><br>Shared flags; lanes honour <code>artisan down</code>.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/compose.svg" width="28" alt=""> <a href="docs/features/compose.md"><b>Docker compose</b></a><br>Generate compose and Dockerfiles for the stack.</td>
<td valign="top"><img src="art/readme/icons/shadow.svg" width="28" alt=""> <a href="docs/features/retire.md"><b>Retire PHP code</b></a><br>See which moved routes' PHP is safe to delete. Read-only.</td>
<td></td>
</tr>
</table>

### Performance and observability

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/bench.svg" width="28" alt=""> <a href="docs/features/bench.md"><b>Benchmarks</b></a><br>Measure the same endpoint in each lane.</td>
<td width="33%" valign="top"><img src="art/readme/icons/tracing.svg" width="28" alt=""> <a href="docs/features/tracing.md"><b>Tracing and JSON logs</b></a><br>Request id, W3C <code>traceparent</code>, optional OTLP.</td>
<td width="33%" valign="top"><img src="art/readme/icons/response-cache.svg" width="28" alt=""> <a href="docs/features/response-cache.md"><b>Response cache</b></a><br>Cache GET/HEAD at the proxy, invalidate by tag.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/console.svg" width="28" alt=""> <a href="docs/features/console.md"><b>Live console</b></a><br>Per-lane rate, latency and errors in the browser.</td>
<td valign="top"><img src="art/readme/icons/streaming.svg" width="28" alt=""> <a href="docs/features/streaming.md"><b>SSE and WebSocket</b></a><br>Streams flushed per write; upgrades tunnelled.</td>
<td></td>
</tr>
</table>

### Security and data

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/signed-urls.svg" width="28" alt=""> <a href="docs/features/signed-urls.md"><b>Signed URLs</b></a><br>Make and verify Laravel's signatures.</td>
<td width="33%" valign="top"><img src="art/readme/icons/crypt.svg" width="28" alt=""> <a href="docs/features/signed-urls.md"><b>Crypt and Hash</b></a><br><code>APP_KEY</code> encryption, bcrypt and argon2id.</td>
<td width="33%" valign="top"><img src="art/readme/icons/validation.svg" width="28" alt=""> <a href="docs/features/validation.md"><b>Validation</b></a><br>A subset of Laravel's rules, with its messages.</td>
</tr>
<tr>
<td valign="top"><img src="art/readme/icons/resources.svg" width="28" alt=""> <a href="docs/features/resources.md"><b>Resources and pagination</b></a><br>Laravel-shaped <code>data</code>, <code>links</code> and <code>meta</code>.</td>
<td valign="top"><img src="art/readme/icons/storage.svg" width="28" alt=""> <a href="docs/features/storage.md"><b>Storage and broadcasting</b></a><br>Local and S3 disks; Reverb/Pusher events.</td>
<td></td>
</tr>
</table>

### Frameworks

<table>
<tr>
<td width="33%" valign="top"><img src="art/readme/icons/dev.svg" width="28" alt=""> <a href="docs/features/inertia.md"><b>Inertia</b></a><br>Rust and Go lanes can answer Inertia pages.</td>
<td width="33%" valign="top"><img src="art/readme/icons/helper-php.svg" width="28" alt=""> <a href="docs/features/livewire.md"><b>Livewire stays on PHP</b></a><br>The proxy pins Livewire traffic to PHP.</td>
<td width="33%" valign="top"><img src="art/readme/icons/export-config.svg" width="28" alt=""> <a href="docs/features/contracts.md"><b>Typed endpoints and attributes</b></a><br><code>#[Lane]</code> on controllers; typed DTOs to OpenAPI, Rust, Go.</td>
</tr>
</table>

## Try the demo

A small Laravel shop with a Rust lane and a Go lane, plus the docs and site, behind one domain.

**Needs:** PHP 8.3+ with the `redis` extension, Composer, Go 1.26.12+, Rust (`cargo`), Node and npm, and `redis-server` (on macOS, DBngin's is found automatically).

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

**Needs:** PHP 8.3+ and Laravel 12 or 13 (PHP 8.6 with Laravel 13 only). On a new Laravel 13 app, lanes that read sessions need [`laneshift:export-config` run first](docs/compatibility.md#a-new-laravel-13-app). Install it from [Packagist](https://packagist.org/packages/dply-io/laneshift):

```bash
composer require dply-io/laneshift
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

The scaffolded lanes are hello-world servers with no dependencies. Add the [Rust crate](docs/reference/rust.md) or [Go module](docs/reference/go.md) when a handler needs sessions, cache or queues. [`laneshift:make:lane`](docs/features/make-lane.md) creates a fuller one.

Every feature has a one-command setup: `php artisan laneshift:add` lists them, `php artisan laneshift:add <feature> --dry-run` shows what would change, and each run ends with how to see it working and how to undo it. For rate-limit, sessions, cache, signed-urls, validation, streaming, tracing and flags-maintenance it also writes the starter lane code (Rust and Go) and registers it. See [`laneshift:add`](docs/features/add.md).

## Status and limitations

Early. The latest release is `v0.8.0`, with the Rust crates on [crates.io](https://crates.io/crates/laneshift) (`laneshift` and `laneshift-laravel`). Treat it as something to evaluate, not to put in front of production traffic without your own testing. Coming from `v0.6.0`? Read [Upgrading](docs/upgrade.md) first: some behaviour changed. [Laravel Rust and Laravel Go lanes](docs/features/laravel-frameworks.md) are new in this release.

- **Laravel middleware does not run on lane routes.** Auth, throttling, policies and logging must be done in the lane. Helpers exist for some of these.
- **Sessions:** `redis`, `database`, `file` (needs a filesystem shared with the lanes) and `cookie` stores, PHP or JSON serialization. See [compatibility](docs/compatibility.md).
- **Shadowing** covers GET and HEAD only.
- **Generated Caddy, Nginx, Apache and Traefik rules** cannot shadow. Canary, response cache and the console are part of `laneshift-proxy`.
- **Livewire** components always run on PHP.
- **Inertia:** scroll and live props take explicit page numbers and event names; session writes on a lane need the `redis`, `file` or `cookie` driver.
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
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | the rules every part follows |

Tests:

```bash
composer install && vendor/bin/pest
(cd go && go test ./...)                                  # needs redis-server on PATH
(cd proxy && go test ./...)
(cd crates/laneshift && cargo test --features axum)       # set REDIS_URL to a throwaway Redis
(cd crates/laneshift-laravel && cargo test)               # the Laravel Rust adapter; needs Rust 1.99
node scripts/check-samples.mjs                            # the code samples in this file and docs/
```

README graphics are generated by `node scripts/art/readme.mjs`.
