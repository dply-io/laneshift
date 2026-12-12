# Changelog

## Unreleased

Re-run `php artisan laneshift:export-config` (Rails and AdonisJS adapters need no new export) and redeploy the proxy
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

Where the app uses `AuthenticateSession` (exported as `session.authenticate_session`), Rust, Go and Ruby lanes now
compare the session's `password_hash_web` with the user's password on every request that reads a logged-in session:
one query on the users table. A mismatch reads as a guest; the lane does not touch the session.

- Those lanes need the database (`DATABASE_URL`), also with Redis sessions. Go on PostgreSQL without the helpers: set
  `Sessions.Placeholder = laneshift.PgPlaceholder`.
- With a custom user provider the export cannot name the table, and logged-in users read as guests.
- A session made before its password hash was stored reads as a guest until the origin serves it once.

### AdonisJS `createLaravel` (breaking)

- Pass `readPassword` (the user's row), or `authenticateSession: false` if the app does not use `AuthenticateSession`.
  Without one of them it now throws.
- New `cacheRedis` for Laravel's cache database; defaults to `redis`.

### Go lanes and JSON sessions

Validation errors are read and written in JSON-serialized sessions (Laravel 13's default), as in Rust.
