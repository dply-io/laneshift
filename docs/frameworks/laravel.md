---
app: laravel
---

# Laravel

What laneshift needs from a Laravel app, and what does not carry over to a lane.

## Requirements

- PHP 8.2+, Laravel 11, 12 or 13, and Go to build the proxy.
- To share login: sessions in `redis` or `database`.
- To share cache and jobs: Redis, and the PHP `redis` extension or Predis.

Set up with the [Quick start](/quick-start).

## Share your app's state

Lanes that use the helper libraries need the same `APP_KEY` and Redis as your app. In `.env`:

```ini
SESSION_DRIVER=redis
CACHE_STORE=redis
QUEUE_CONNECTION=redis
REDIS_URL=redis://127.0.0.1:6379
# only if a lane reads your database
DATABASE_URL=sqlite:///full/path/to/database/database.sqlite
```

Then export the settings the lanes read, and add the library to your lane:

```bash
php artisan laneshift:export-config
```

<div data-for-lane="rust">

```bash
cd lanes/rust
cargo add --path ../../vendor/dply-io/laneshift/crates/laneshift
cargo add axum serde_json
cargo add tokio --features rt-multi-thread,macros
```

</div>
<div data-for-lane="go">

```bash
cd lanes/go
go mod edit -require=github.com/dply-io/laneshift/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/go=../../vendor/dply-io/laneshift/go
# after your code imports it:
go mod tidy
```

</div>

**Check:** `php artisan laneshift:doctor` ends with `All good` while everything runs.

## What does not carry over

- Laravel middleware does not run on lane routes. Do auth, throttling, policies and logging in the lane.
- Lanes read sessions. They never write them.

Rails or AdonisJS can also be a lane next to a Laravel app: see their adapter READMEs for [Rails](https://github.com/dply-io/laneshift/blob/main/adapters/rails/DESIGN.md#rails-as-a-lane-next-to-a-laravel-origin) and [AdonisJS](https://github.com/dply-io/laneshift/blob/main/adapters/adonis/README.md#adonisjs-as-a-lane-laravel-origin).
