# Quick start

Requirements: PHP 8.3+, Laravel 12 or 13 (PHP 8.6 with Laravel 13 only; see [compatibility](compatibility.md#a-new-laravel-13-app) for what a new 13 app needs), a `redis`, `database`, `file` or `cookie` session driver, Go (to build the proxy)
and Rust 1.94 or newer if you use a Rust lane.
Coming from an earlier version? See [Upgrading](/upgrade).

Limits: see [Limits](/reference/limits).

## Before you start {#before-you-start}

Lanes that use sessions, the cache, queues or flags need these:

- **Same keys.** Start each lane with the same `APP_KEY` and `REDIS_URL` as Laravel. `export-config` does not write them. `laneshift:dev` passes its own environment on to the lanes, so set them in your shell or `.env`.
- **Export.** `php artisan laneshift:export-config` writes `storage/laneshift/config.json`: the route map, the session settings, which Redis database holds what (by default sessions, locks and queues on 0, the cache on 1, so `REDIS_URL` only has to name the server) and Laravel's key prefixes (`redis.prefix`, `cache.prefix`). Re-run it after changing a route, `REDIS_DB`, `REDIS_CACHE_DB`, a Redis connection or the session settings. `laneshift:dev` runs it for you. Without an export, lanes read `REDIS_PREFIX` and `CACHE_PREFIX`.
- **Sessions.** Lanes read the `redis`, `database`, `file` and `cookie` stores (`database` also needs `DATABASE_URL`; `file` needs a filesystem shared with PHP). See [Compatibility](/compatibility#sessions).
- **Proxy.** Build `laneshift-proxy` and put it on your `PATH` ([step 1](#_1-install)).

## 1. Install

No app yet? Make one first:

```bash
composer create-project laravel/laravel shop
cd shop
```

Install the package:

```bash
composer require dply-io/laneshift
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)   # any directory on your PATH
# or without vendor/: `go install` names the binary `proxy`, so rename it
#   go install github.com/dply-io/laneshift/proxy@latest && mv "$(go env GOPATH)/bin/proxy" "$(go env GOPATH)/bin/laneshift-proxy"
```

`laneshift:install` writes `config/laneshift.php` and scaffolds `lanes/rust` and `lanes/go`. Export the route
map once you have declared a route (step 2): `php artisan laneshift:export-config` writes `storage/laneshift/config.json`.
See [New lanes](/features/make-lane), or start a lane with health, maintenance mode and flags already wired
using [`laneshift:make:lane`](/features/make-lane).

## 2. Declare routes

```php
// config/laneshift.php
'routes' => [
    ['path' => '/search*',  'lane' => 'rust'],
    ['path' => '/export/*', 'lane' => 'go'],
],
```

Add a rule for each lane: `doctor` and the health check expect every configured lane to be running, and
`laneshift:dev` only starts lanes that a route uses. Using one lane? Remove the other from `lanes`.

## 3. Run it

One command starts PHP, the lanes you use and the proxy with a single multiplexed log:

```bash
php artisan laneshift:dev     # exports the config, then runs artisan serve, the lanes and the proxy
```

The proxy starts once PHP and the lanes accept connections. After `dev.wait` seconds (60) it starts anyway and says which one is slow.

Or start each piece in its own terminal:

```bash
php artisan serve                      # PHP on 127.0.0.1:8000
(cd lanes/rust && cargo run)           # Rust lane on 127.0.0.1:7001
(cd lanes/go && go run .)              # Go lane on 127.0.0.1:7002
laneshift-proxy --listen 127.0.0.1:8080 --config storage/laneshift/config.json --php http://127.0.0.1:8000
```

Open `http://127.0.0.1:8080`. `/search` is answered by Rust, `/export/...` by Go, everything else by Laravel.

## 4. Check

```bash
php artisan laneshift:doctor
curl http://127.0.0.1:8080/search   # answered by the lane that has the /search* rule
curl http://127.0.0.1:8080/__laneshift/health
```

`laneshift:doctor` should print:

```text
✔ config valid
✔ APP_KEY present
✔ session driver 'redis' supported
✔ table failed_jobs
✔ table migrations
✔ lane rust health (http://127.0.0.1:7001)
✔ lane go health (http://127.0.0.1:7002)
✔ exported config.json in sync
All good
```

An app with contracts or Livewire prints one more line for each.

The proxy's health endpoint aggregates every lane and returns 503 if any is down.

## Production proxy

If you would rather keep Caddy, Nginx or Traefik, generate rules instead of running the binary:

```bash
php artisan laneshift:proxy caddy      # or nginx, traefik; add --write to save under storage/laneshift/proxy/
```

See [Proxy rules](/features/proxy).

Options for every command are in [Commands](/reference/commands); `php artisan laneshift:<command> --help` prints the same.
