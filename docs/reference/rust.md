# Rust API

Crate [`laneshift`](https://crates.io/crates/laneshift) (`crates/laneshift`). Turn on `axum` for the health router, the `Session` extractor and the tracing and maintenance layers.

Needs Rust 1.94 or newer. Your app's `sqlx` must be 0.9.

```toml
[dependencies]
laneshift = { version = "0.6", features = ["axum"] }
```

Everything hangs off one cheap-to-clone handle:

```rust
let cfg = laneshift::Config::load_from_root("/var/www/app")?;   // storage/laneshift/config.json + env fallbacks
let ls = laneshift::Laneshift::connect(cfg).await?;              // Redis and the database, if the config names them
```

### A smallest lane

A whole program: it answers the proxy's health check and one route. The `lanes/rust` that `laneshift:install` writes uses none of the crate; start from this when a feature page says "link the library". Run it from `lanes/<name>` inside the Laravel app.

```toml
[dependencies]
laneshift = { version = "0.6", features = ["axum"] }
axum = "0.8"
tokio = { version = "1", features = ["rt-multi-thread", "macros"] }
serde_json = "1"
serde = { version = "1", features = ["derive"] }   # for generated contracts and your own structs
sqlx = { version = "0.9", default-features = false, features = ["runtime-tokio", "sqlite", "any"] }   # only for your own queries: pick your driver
```

```rust
use axum::{extract::State, routing::get, Json, Router};
use laneshift::{axum_support::health_router, Config, Laneshift};
use serde_json::{json, Value};

async fn hello(State(ls): State<Laneshift>) -> Json<Value> {
    Json(json!({ "lane": "rust", "has_db": ls.db().is_some() }))
}

#[tokio::main]
async fn main() {
    let ls = Laneshift::connect(Config::load_from_root("../..").unwrap()).await.unwrap();
    let app = Router::new().route("/rust/hello", get(hello)).merge(health_router()).with_state(ls);
    let port = std::env::var("PORT").unwrap_or("7001".into());
    axum::serve(tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await.unwrap(), app).await.unwrap();
}
```

Add `['path' => '/rust/*', 'lane' => 'rust']` to the route map, run `php artisan laneshift:export-config` and `php artisan laneshift:dev`. `laneshift:dev` gives the lane `PORT` and Laravel's environment from `.env` (`APP_KEY`, `REDIS_URL`, `DATABASE_URL`). Started by hand, the lane needs those in its own environment (`set -a; . ../../.env; set +a`); without `APP_KEY` it stops at start with `Config("APP_KEY must be 16 or 32 bytes, got 0")`. `DATABASE_URL` is an `sqlx` URL, for SQLite `sqlite:///abs/path/database.sqlite`.

`cargo doc --open -p laneshift` prints the full signatures; the tables below list what each feature page uses.

## Laneshift

| Item | Description |
|---|---|
| `Laneshift::connect(config)` | Async. Connects Redis (`redis.url`, `REDIS_URL`, on the databases `export-config` wrote) and the database (`database.url`, `DATABASE_URL`) when set. |
| `.config()`, `.encrypter()`, `.db()` | Config, the Laravel-compatible `Encrypter` (AES-128/256-CBC or GCM, `APP_PREVIOUS_KEYS`), the `sqlx::AnyPool`. |
| `.cache()`, `.queue()`, `.rate_limiter()`, `.flags()` | Sub-handles, each `Result`. |
| `.authenticate(&method, &headers)` | Sanctum guard: session cookie (with a CSRF header on unsafe methods) first, then bearer token. Returns `Auth`. |
| `health_json()` | The body for `GET /__laneshift/health` (`ok`, `lane`, `maintenance`). |

## Sessions and CSRF

| Item | Signature |
|---|---|
| `Session::load` | `async (&Laneshift, &HeaderMap) -> Result<Session>`; a missing or invalid cookie is a guest, not an error. |
| `Session` | `id`, `exists`, `user_id: Option<String>`, `csrf_token: Option<String>`, `get(key) -> Option<&Value>`. |
| `Session::load_by_id`, `raw`, `data` | Read a session by id; the stored payload; everything in it. `session::LOGIN_KEY` is PHP's login key. |
| `session_write::{write, destroy, destroy_others}` | Change or delete a `redis` or `database` session (`SessionWrite`). Never pass key names from a request. |
| `verify_csrf` | `(&Laneshift, &HeaderMap, form_token: Option<&str>, &Session) -> bool`. |

## Cache, locks, queue

| Item | Signature |
|---|---|
| `Cache::get / put / add / increment / forget` | `get(key) -> Option<Value>`, `put(key, &Value, Duration)`, `add(...) -> bool`, `increment(key, by) -> i64`, `forget(key) -> bool`. `forever(key, &Value)` keeps a value; `put` with a zero ttl removes the key. |
| `Cache::remember` | `(key, Duration, \|\| async { Value }) -> Value`. |
| `Lock::acquire` | `async (&Cache, name, Duration) -> Result<Option<Guard>>`; `Guard::release()` compares the owner token. |
| `Queue::push` / `push_to` | `(queue, display_name, handler, &serde_json::Value, Option<Duration>) -> job id`; `push_to` names the lane. |
| `Queue::work` / `work_once` | `(queue, \|Job\| async { Result<(), String> })`. Needs `database.url` for `failed_jobs`. `.force()` works in maintenance mode or on a paused queue. |

`Value` is the PHP value type (`Null`, `Bool`, `Int`, `Float`, `Str`, `Array`, `Object`) from `laneshift::php`.

## Sanctum ([page](/features/sanctum))

| Item | Description |
|---|---|
| `Auth` | `Session(Session)`, `Token(AccessToken)`, `Guest`; `user_id()`, `can(ability)`. |
| `AccessToken` | `id`, `tokenable_type`, `tokenable_id`, `user_id: Option<i64>`, `name`, `abilities`, `can(ability)`. |
| `sanctum::{bearer_token, hash_token, find_token, create_token, revoke, revoke_all}` | Header parsing, `sha256` hex, row lookup with Sanctum's expiry rules, minting and deleting tokens. |

`ls.create_token(type, id, name, abilities, expires_at)` returns `("<id>|<plain>", AccessToken)`; `ls.revoke_token(id)` and `ls.revoke_all_tokens(type, id)` delete rows. `id` is anything that implements `Display` (integer, UUID, ULID); `AccessToken.tokenable_id` and `user_id` are strings. Config section `sanctum`: `expiration` (minutes or `null`), `track_last_used_at`, `table`, `user_model`, `users_table`, `token_prefix`.

## Rate limiting ([page](/features/rate-limit))

`ls.rate_limiter()` returns a `RateLimiter` over the cache Redis store.

| Item | Description |
|---|---|
| `hit(key, decay)`, `attempts(key)`, `too_many_attempts(key, max)`, `remaining(key, max)`, `available_in(key)`, `clear(key)`, `reset_attempts(key)`, `increment(...)` | Same sequence as Laravel's `RateLimiter`. |
| `throttle(key, max, decay) -> Throttle` | One `ThrottleRequests` step. `Throttle { allowed, limit, remaining, retry_after }` and `headers()` for `X-RateLimit-*` / `Retry-After`. |
| `ratelimit::{clean_key, named_key(limiter, key)}` | `htmlentities` cleaning; `md5(name . key)`. |

## Tracing ([page](/features/tracing))

| Item | Description |
|---|---|
| `trace::TraceContext` | `request_id`, `trace_id`, `span_id`, `parent_span_id`, `flags`. `from_headers`, `traceparent()`, `inject(&mut HeaderMap)`, `child()`. |
| `trace::log(level, &ctx, msg, fields)` | Prints one JSON line and keeps it in a 200-line ring; `recent_logs(Option<&str>)` reads it. |
| `trace::exporter()` | OTLP/HTTP JSON exporter from `OTEL_EXPORTER_OTLP_*` env (`http://` or `https://`, headers via `OTEL_EXPORTER_OTLP_HEADERS`). Sampled traces only. |
| `axum_support::trace_layer` | `middleware::from_fn(trace_layer)`; handlers read `Extension<TraceContext>`. |

## Maintenance and flags ([page](/features/flags-maintenance))

| Item | Description |
|---|---|
| `axum_support::maintenance_layer` | `from_fn_with_state(ls, maintenance_layer)`. |
| `maintenance::{load, decide, check, Decision}` | The rules without axum. Config `maintenance.driver` is `file` (default `storage/framework/down`) or `cache`; `maintenance.bypass` turns on the `secret` cookie. |
| `Flags::{value, active, all}` | Reads the flags PHP writes. `active` answers for a guest in this lane; see [flags](/features/flags-maintenance#feature-flags). |

## axum helpers

`axum_support::health_router()` serves `/__laneshift/health`; `Session` implements `FromRequestParts` when your state is (or converts with `FromRef` to) `Laneshift`.

Generated models live in `lanes/<name>/src/models.rs`.
