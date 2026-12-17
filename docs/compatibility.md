# Compatibility and gotchas

## Sessions
- Supported stores: `redis`, `database`, `file`, `cookie`. `array`, `dynamodb` and `memcached` are not. `SESSION_ENCRYPT` works with all four.
- `file` sessions need a filesystem shared by PHP and every lane. [Sessions](/features/sessions#which-session-stores-work)
- `cookie` sessions are limited to what a browser keeps (about 4 KB).
- Payload: PHP `serialize` or JSON. Both lanes flash validation errors into either format.
- The lane needs the same `APP_KEY` and any `APP_PREVIOUS_KEYS`; rotating keys in only one place logs everyone out of the lane.
- `SESSION_PATH` and `SESSION_DOMAIN` must cover the lane routes. The cookie name comes from `laneshift:export-config`.
- Lanes read sessions; let PHP write them (login, logout, flash data) to avoid format drift. [Laravel Rust and Go lanes](/features/laravel-frameworks) are the exception: their adapters write PHP's format.

### A new Laravel 13 app
It names the cookie `<app>-session`, serializes sessions as `json` and keeps the cache on Redis database 1. Lanes handle all three once you have run `laneshift:export-config`. The key prefixes still come from the lane's environment.

## The lane's environment
- `laneshift:dev` starts lanes with the environment Laravel loaded from `.env` (`APP_KEY`, `REDIS_URL`, `DATABASE_URL`, `SESSION_*`). A lane started by hand has only your shell's: load it first (`set -a; . ./.env; set +a`). A Rust lane without `APP_KEY` stops at start with `APP_KEY must be 16 or 32 bytes, got 0`.
- `DATABASE_URL` is a URL the lane's driver reads (Rust `sqlx`: `sqlite:///abs/path/database.sqlite`, `mysql://…`, `postgres://…`). Laravel's own `DB_*` keys are not read by the base lanes (Go also accepts `DB_URL`).
- [Laravel Rust and Go lanes](/features/laravel-frameworks) also read the app's `.env` for their own settings, and stop at boot on values that suit Laravel and not them: `LOG_CHANNEL=stack` and `DB_CONNECTION=sqlite` (start those lanes with `LOG_CHANNEL=stderr` and without `DB_CONNECTION`).

## Cache
- The Redis database and key prefixes come from `export-config`. A `CACHE_PREFIX` or `REDIS_PREFIX` override must match Laravel's.
- Values are PHP-serialized. Caching a PHP object that a lane cannot decode is an error; cache scalars and arrays when sharing.

## Queue and `failed_jobs`
`failed_jobs` must have: `uuid, connection, queue, payload, exception, failed_at`. Tables created before Laravel 8 lack `uuid`; add it with `queue:failed-table` migration or `doctor` will fail. Payloads are Laravel's JSON, and lane jobs are tagged `data.lane`; a plain `queue:work` will not know how to run them, so run a lane worker for them.

## Other
- Only `GET`/`HEAD` are shadowed.
- Glob `*` crosses `/`: `/api*` also matches `/apiary`. Use `/api/*`.
- The proxy sets `X-Forwarded-*`; configure Laravel's trusted proxies so URL generation uses the public host.
- Middleware does not run for lane routes. Auth, throttling and logging you rely on must be reimplemented in the lane. laneshift ships [Sanctum tokens](/features/sanctum), [rate limiting](/features/rate-limit), [tracing](/features/tracing) and [maintenance mode](/features/flags-maintenance) for exactly that; anything else (policies, custom middleware) is yours.
- Redis keys are `<connection prefix><cache prefix><key>`. Rust adds both; Go and the proxy use the single prefix you give them, so include the connection prefix (`database.redis.options.prefix`) or set it empty in Laravel.
- Sanctum expiry is compared in UTC. Keep `app.timezone` at UTC, or configure the lane.
