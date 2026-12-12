# Quick start

Requirements: PHP 8.2+, Laravel 11, 12 or 13 (for lanes that read sessions on 13, see [compatibility](compatibility.md#sessions-on-a-new-laravel-13-app)), Redis or the database session driver, Go (to build the proxy)
and a Rust toolchain if you use a Rust lane.

## 1. Install

The package is not on Packagist yet, so point Composer at the repository:

```bash
composer config repositories.laneshift vcs https://github.com/dply-io/laneshift
composer require dply-io/laneshift:dev-main
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)   # any directory on your PATH
```

`laneshift:install` writes `config/laneshift.php` and scaffolds `lanes/rust` and `lanes/go`. Export the route
map once you have declared a route (step 2): `php artisan laneshift:export-config` writes `storage/laneshift/config.json`.
See [Lane scaffolding](/features/scaffolding), or start a lane with health, maintenance mode and flags already wired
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
`laneshift:dev` only starts lanes that a route uses.

## 3. Run it

One command starts PHP, the lanes you use and the proxy with a single multiplexed log:

```bash
php artisan laneshift:dev     # exports the config, then runs artisan serve, the lanes and the proxy
```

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
curl http://127.0.0.1:8080/__laneshift/health
```

The proxy's health endpoint aggregates every lane and returns 503 if any is down.

## Production proxy

If you would rather keep Caddy, Nginx or Traefik, generate rules instead of running the binary:

```bash
php artisan laneshift:proxy caddy      # or nginx, traefik; add --write to save under storage/laneshift/proxy/
```

See [Proxy rules](/features/proxy).

Options for every command are in [Commands](/reference/commands); `php artisan laneshift:<command> --help` prints the same.
