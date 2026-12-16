# Changelog

## Unreleased

### Security

- `laneshift:export-config` writes `storage/laneshift/.gitignore`, so the secrets in `config.json` are not committed.
- Demo: `demo:export-config` keeps `config.json` owner-only (0600).
- Demo: the route map page shows only the routes, not the whole `config.json`.
- Demo: the console token defaults to `demo` only when `APP_ENV=local`.
- Demo: `/demo/edge/log` no longer returns visitors' IP, user agent or query string.
- Demo: `/lane/php/sse` streams at most 10 s; it and the artisan-running endpoints are throttled.
- Demo: taking the site down (PHP, Rust, Go) needs a signed-in visitor outside a local stack.
- Demo: minting a docs-widget Sanctum token needs a login.

### Security (proxy)

- The response cache is bypassed for the app's own session cookie name (`SESSION_COOKIE`), not only `*_session`.
- Behind a local TLS front, the rate limit and lanes see the visitor's address (last `X-Forwarded-For` hop), not 127.0.0.1.
- Every inbound `X-Forwarded-*` header is dropped, `-Port` and `-Prefix` included.
- A client that hangs up no longer counts as a canary error or a shadow diff.
- Cache keys include the lane and the path as sent (`%2F` is not `/`).
- `//export/x` and `/index.php/export/x` keep the route's rate limit, and pass the limit of the path PHP resolves too.
- The tokenless console and the forced lane also need a loopback `Host` (DNS rebinding).
- Shadow replays are capped at 64 in flight, and cache tag sets drop dead keys.

## v0.2.0 (2026-12-15)

### Added

- Rust: Sanctum token create and revoke, upload limits (size, allowed types), more validation rules (`present`,
  `filled`, `declined`, `digits_between`, `exists`, `unique`), AES-128 `APP_KEY`, and OTLP tracing over https with
  headers and a skip list.
- Docs: a Limits page, a Benchmarks page, and real command output on the Check it works sections.
- Demo: a shop whose pages are answered by PHP, Rust and Go.

### Fixed

- The proxy sends one `X-Laneshift-Request-Id` (and trace id and lane) when a lane echoes it.
- Go maintenance mode always lets the health check through, as Rust does.
- Rust caps the bcrypt cost it will check, as Go does.

### Removed (breaking): Rails, AdonisJS and "any to any"

laneshift is for Laravel with Rust, Go and PHP lanes. The removed code is kept on the `archive/rails-adonis` branch.

- The Rails and AdonisJS adapters (`adapters/`), the demo's Rails and AdonisJS lanes and their lane pills.
- The proxy's top-level `origin` setting: the app is always the `php` lane.
- One side of a canary must be `php` again (`laneshift:export-config` refuses a Rust/Go pair), and
  `fallback_failover` is `php` or off.
- The route option `shadow_lane` and the `laneshift:matrix` command.

Re-run `php artisan laneshift:export-config` and redeploy the proxy
and lanes together.

### Action needed: the Redis prefix in `CACHE_PREFIX`

If you put Laravel's Redis prefix (`database.redis.options.prefix`) into `CACHE_PREFIX`, `--cache-prefix` or
`rate_limit.prefix` so the proxy or a Go lane would find Laravel's keys, **take it out again**. `export-config` now
writes `redis.prefix` and `cache.prefix`, and the proxy and lanes join them themselves. Left as it was, the prefix is
applied twice: visitors read as guests, and cache, flags, canary state and rate-limit counters stop matching.

- `CACHE_PREFIX` is Laravel's `cache.prefix` only; `REDIS_PREFIX` is the Redis prefix. In the proxy and in
  `make:lane` scaffolds those variables win over the export; in the Go and Rust libraries the exported value wins
  (an exported `""` included) and they are read only when the export has no prefix.
- Go sessions, cache, locks and response-cache tags now include the Redis prefix. A Go lane run without an export and
  without `REDIS_PREFIX` assumes Laravel's default (`<app>-database-`); set `REDIS_PREFIX=` if yours is empty.
- `laneshift.NewCache` and `NewResponseCache` still take the whole key prefix (Redis prefix + cache prefix).
- The proxy now falls back to the exported `cache.prefix` when nothing else names one.

### "Log out other devices" reaches the lanes

Where the app uses `AuthenticateSession` (exported as `session.authenticate_session`), Rust and Go lanes now
compare the session's `password_hash_web` with the user's password on every request that reads a logged-in session:
one query on the users table. A mismatch reads as a guest; the lane does not touch the session.

- Those lanes need the database (`DATABASE_URL`), also with Redis sessions. Go on PostgreSQL without the helpers: set
  `Sessions.Placeholder = laneshift.PgPlaceholder`.
- With a custom user provider the export cannot name the table, and logged-in users read as guests.
- A session made before its password hash was stored reads as a guest until Laravel serves it once.

### Go lanes and JSON sessions

Validation errors are read and written in JSON-serialized sessions (Laravel 13's default), as in Rust.
