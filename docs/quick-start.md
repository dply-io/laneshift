# Quick start

Requirements: PHP 8.3+, Laravel 12 or 13 (PHP 8.6 with Laravel 13 only; see [compatibility](compatibility.md#a-new-laravel-13-app) for what a new 13 app needs), a `redis`, `database`, `file` or `cookie` session driver, Go (to build the proxy)
and Rust 1.94 or newer if you use a Rust lane.
Coming from an earlier version? See [Upgrading](/upgrade).

You do not need Redis for this first run: the starter lanes only say hello. Redis comes in when a lane reads sessions, cache or queues (see [Before you start](#before-you-start)).

Limits: see [Limits](/reference/limits).

## Before you start {#before-you-start}

Lanes that use sessions, the cache, queues or flags need these:

- **Same keys.** Start each lane with the same `APP_KEY` and `REDIS_URL` as Laravel. `export-config` does not write them. `laneshift:dev` passes its own environment on to the lanes, so set them in your shell or `.env`; with no `REDIS_URL` it gives the lanes one built from `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` and `REDIS_DB`.
- **Export.** `php artisan laneshift:export-config` writes `storage/laneshift/config.json`: the route map, the session settings, which Redis database holds what (by default sessions, locks and queues on 0, the cache on 1, so `REDIS_URL` only has to name the server) and Laravel's key prefixes (`redis.prefix`, `cache.prefix`). Re-run it after changing a route, `REDIS_DB`, `REDIS_CACHE_DB`, a Redis connection or the session settings. `laneshift:dev` runs it for you. Without an export, lanes read `REDIS_PREFIX` and `CACHE_PREFIX`.
- **Sessions.** Lanes read the `redis`, `database`, `file` and `cookie` stores (`database` also needs `DATABASE_URL`; `file` needs a filesystem shared with PHP). See [Compatibility](/compatibility#sessions).
- **Cache store.** The canary, fallback, flags and response cache keep their state in Laravel's cache, so set `CACHE_STORE=redis`. With another store `laneshift:flags set`, `laneshift:canary` and `laneshift:fallback` refuse with `need the Redis cache store`, and `laneshift:doctor` warns.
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

`laneshift:install` writes `config/laneshift.php` and scaffolds `lanes/rust` and `lanes/go`. It prints each file it wrote, then:

```text
Next: add routes to config/laneshift.php, then `php artisan laneshift:dev`.
```

Check that the proxy is on your `PATH`: `command -v laneshift-proxy` prints its path. If it prints nothing, `laneshift:dev` shows `[proxy] sh: line 0: exec: laneshift-proxy: not found` and nothing answers on port 8080.

Export the route
map once you have declared a route (step 2): `php artisan laneshift:export-config` writes `storage/laneshift/config.json` (`laneshift:dev` does this for you).
See [New lanes](/features/make-lane), or start a lane with health, maintenance mode and flags already wired
using [`laneshift:make:lane`](/features/make-lane).

## 2. Declare routes

Or let `laneshift:add` write a first rule and print how to check it: `php artisan laneshift:add route-map --dry-run`, then without `--dry-run` ([Set up a feature](/features/add)). Every other feature has the same one command.

```php
// config/laneshift.php
'routes' => [
    ['path' => '/search*',  'lane' => 'rust'],
    ['path' => '/export/*', 'lane' => 'go'],
],
```

Add a rule for each lane: `doctor` and the health check expect every configured lane to be running, and
`laneshift:dev` only starts lanes that the config sends traffic to (a route's lane, a canary lane or the fallback lane). Using one lane? Remove the other from `lanes`.

## 3. Run it

One command starts PHP, the lanes you use and the proxy with a single multiplexed log:

```bash
php artisan laneshift:dev     # exports the config, then runs artisan serve, the lanes and the proxy
```

The proxy starts once PHP and the lanes accept connections. After `dev.wait` seconds (60) it starts anyway and says which one is slow. The first run compiles the Rust lane, so allow a minute. You should see:

```text
laneshift dev: http://127.0.0.1:8080 (Ctrl-C to stop)
[rust] Compiling lane-rust v0.1.0 (/path/to/shop/lanes/rust)
[rust] Finished `dev` profile [unoptimized + debuginfo] target(s) in 0.55s
[rust] Running `target/debug/lane-rust`
[rust] rust lane listening on 127.0.0.1:7001
[go] 2026/12/17 07:37:31 go lane listening on 127.0.0.1:7002
[php] INFO Server running on [http://127.0.0.1:8000].
[proxy] 2026/12/17 07:37:32 laneshift-proxy listening on 127.0.0.1:8080 (2 routes)
```

The ports shown are the defaults; yours are whatever `lanes.*.url`, `php.url` and `proxy.listen` say. When one is taken the lane prints `listen tcp 127.0.0.1:7002: bind: address already in use` (PHP: `Failed to listen on 127.0.0.1:8000 (reason: Address already in use)`): stop the other program or change the URL or `LANESHIFT_LISTEN`. A lane that crashes does not stop the others; Ctrl-C stops everything.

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
curl -i http://127.0.0.1:8080/search   # answered by the lane that has the /search* rule
curl -i http://127.0.0.1:8080/export/a
curl http://127.0.0.1:8080/__laneshift/health
```

`X-Laneshift-Lane` names the lane that answered. The starter lanes say hello:

```text
HTTP/1.1 200 OK
Content-Length: 30
Content-Type: text/plain
Server-Timing: lane;desc="rust"
X-Laneshift-Lane: rust
X-Laneshift-Request-Id: 84d84bec8c5260c02da4ba3b99180a6f
X-Laneshift-Trace-Id: 562fe550f0d4cbfbfef7d839bfc47fb1

Hello from Rust! path=/search
```

`/export/a` answers `Hello from Go! path=/export/a` with `X-Laneshift-Lane: go`, and `/` is Laravel's welcome page with `X-Laneshift-Lane: php`.

`laneshift:doctor` (run it with `laneshift:dev` still going, in a second terminal) prints this on a new Laravel app, whose session driver is `database`:

```text
✔ config valid
✔ APP_KEY present
✔ session driver 'database' supported
✔ table failed_jobs
✔ table migrations
✔ table jobs
✔ table sessions
✔ lane rust health (http://127.0.0.1:7001)
✔ lane go health (http://127.0.0.1:7002)
✔ exported config.json in sync
All good
```

With the `redis` driver the session line says `'redis'` and the `jobs` and `sessions` tables are not checked. An app with contracts or Livewire prints one more line for each.

The proxy's health endpoint aggregates every lane and returns 503 if any is down:

```text
{"lane":"proxy","lanes":{"go":{"ok":true,"status":200},"php":{"ok":true,"status":200},"rust":{"ok":true,"status":200}},"ok":true}
```

### When it does not work

| You see | Why and the fix |
|---|---|
| `[proxy] sh: line 0: exec: laneshift-proxy: not found` | The proxy binary is not on `PATH`. Do [step 1](#_1-install) again. |
| `502` and `laneshift: lane rust unavailable` from the proxy | The lane is not running or listens on another port than `lanes.rust.url`. Look for its `[rust]` lines in the `laneshift:dev` log. |
| `/search` shows Laravel's 404 page | No route claims it. Check `routes` in `config/laneshift.php`; `laneshift:dev` exports again on start, so restart it after an edit. |
| `routes.2.lane: 'node' is not a configured lane` (from `dev`, `export-config`, `doctor`) | A route names a lane that is not in `lanes`. Use `rust` or `go`. |
| `routes.2.path: {id} is Laravel route syntax and matches literally here; use * instead` | Write `/report/*`, not `/report/{id}`. |
| doctor: `✘ lane rust health … unreachable: cURL error 7` | Nothing is listening there. Start `laneshift:dev` first; doctor does not start lanes. |
| doctor: `✘ exported config.json in sync — stale or missing` | Run `php artisan laneshift:export-config`. |

When a route has moved for good, [`laneshift:retire`](/features/retire) lists the PHP code that is safe to delete and what is not.

## Production proxy

If you would rather keep Caddy, Nginx, Apache or Traefik, generate rules instead of running the binary:

```bash
php artisan laneshift:proxy caddy      # or nginx, apache, traefik; add --write to save under storage/laneshift/proxy/
```

See [Proxy rules](/features/proxy).

Options for every command are in [Commands](/reference/commands); `php artisan laneshift:<command> --help` prints the same.
