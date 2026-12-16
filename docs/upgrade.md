# Upgrading

The next version (unreleased) changes some behaviour. Do these in order. The full list of changes is in [CHANGELOG.md](https://github.com/dply-io/laneshift/blob/main/CHANGELOG.md).

## Do this

1. Upgrade the package and the lanes together: Sanctum's password check is exported under a new key.
2. Re-export and regenerate:

```bash
php artisan laneshift:export-config
php artisan laneshift:proxy caddy --write   # or nginx, apache, traefik: whichever you use
php artisan laneshift:compose --force       # if you use it; --force replaces your edits
```

Without `--force`, `laneshift:compose` keeps your files; add `LANESHIFT_TRUSTED_PROXIES=*` to the lane services by hand.

3. Rust lanes: see [Rust](#rust) below.
4. If you run a canary on a route with several methods, run `laneshift:canary set` again for that route. It uses a new Redis key.

## Rust {#rust}

- The `laneshift` crate is on `sqlx` 0.9 and needs Rust 1.94 or newer. The Laravel Rust adapter needs Rust 1.99.
- `ls.db()` returns a 0.9 `AnyPool`. Move your app to `sqlx` 0.9 and wrap built SQL strings in `sqlx::AssertSqlSafe`.
- User ids are strings, so UUIDs and ULIDs work. `Session.user_id`, `Auth::user_id()` and `Ctx::user_id()` are `Option<String>`. The axum `Auth.id` is a `String` (`id()` is `&str`), `on_for` takes a `UserId` and `Flags::active_for` takes any `Display` value. JSON built from them now has a string id.

## Behaviour that changed

| What | Before you upgrade, check |
|---|---|
| Console | `/__laneshift/console` and `/__laneshift/fallback` are closed without a token, also to local requests. Set a token, or run with `--console-local` ([Console](/features/console#access-rules-in-detail)). |
| Response cache | Skipped for any cookie or a credential-looking header. Expect a lower hit rate where browsers send cookies ([Response cache](/features/response-cache#gotchas)). |
| Headers with `_` | No longer forwarded to any lane. |
| `GET` routes and pins | Also match `HEAD`, so a `GET` lane route must answer `HEAD`. |
| Sanctum `authenticate_session` | If on, lane API routes accept the session cookie only from a `sanctum.stateful` `Referer` or `Origin`. A lane route that stands in for a `web` route with `auth:sanctum` must use the web group ([Sessions](/features/sessions)). |
| Cache `put` with a zero ttl | Removes the key (Go `Put` and `Add` with `ttl <= 0` too). Use `forever` (Go `Forever`). |
| Queue workers | Honour tries, `backoff`, `retryUntil`, `queue:pause` and maintenance mode. To work a paused queue: Go `queue.Force = true`, Rust `.force()`. |
| Your own copy of `Laneshift\Bridge\RunLaneJob` | Widen its `payload` and `args` properties to `mixed`: a lane's job data may be a scalar or null. |
| Stricter input | `export-config`, `make:lane`, `contracts:test` and `contracts:generate` now refuse input they used to ignore. |
