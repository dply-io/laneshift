# Upgrading

Versions 0.6.0, 0.7.0 and 0.9.0 change some behaviour. 0.8.0 needs nothing from you. Do these in order. The full list of changes is in [CHANGELOG.md](https://github.com/dply-io/laneshift/blob/main/CHANGELOG.md).

## From 0.8.0 to 0.9.0 {#from-0-8}

0.9.0 fixes `laneshift:add` and adds `laneshift:retire`. Upgrade the package, then check these:

1. **Rust lanes from `laneshift:install`:** if you ran `laneshift:add` on one with 0.8.0 and it stopped compiling (`unresolved import serde_json`), run `php artisan laneshift:add <feature>` again: it now adds the missing crate. Or add `serde_json = "1"` to the lane's `Cargo.toml`.
2. **`laneshift:add` without `--lane`** now picks the lane `laneshift:dev` runs and prints it. If you have several lanes of one kind it asks you to pass `--lane=`.
3. **`laneshift:dev` now sets `REDIS_URL` for the lanes** from `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` and `REDIS_DB` when you have not set it.
4. **Lanes from `laneshift:install` now answer 503 while `artisan down` is on**, like `make:lane` lanes. Before, their feature routes kept answering.
5. `add flags-maintenance` is refused on an `install` lane and writes nothing; use a `make:lane` lane.
6. New and optional: [`laneshift:retire`](/features/retire), a read-only report of the PHP code that moved routes no longer need.

## From 0.7.0 to 0.8.0 {#from-0-7}

Nothing is required. `laneshift:add` now also writes the lane code for eight features. A lane made before 0.8.0 has no marker comments, so `laneshift:add` prints the lines to add instead of editing `main.go` or `main.rs`. New lanes from `laneshift:make:lane` and `laneshift:install` carry the markers.

## From 0.6.0 to 0.7.0 {#from-0-6}

Upgrade the package, the proxy and the lanes together, then check these:

1. **Lane error counts go up after a failover.** A request that failed over to PHP (`fallback_failover: php`) now counts as an error for the lane that failed, in `GET /__laneshift/stats`, the console and `laneshift:top`. Visitors still get the page. If an alert or a dashboard reads lane errors, expect a lane that only fails over to start showing errors. Canary rollback is unchanged.
2. **Forced-lane tests.** A test that forces a lane (`X-Laneshift-Force-Lane`) can be answered by PHP after a failover. The response then carries `X-Laneshift-Failover: <lane>`; assert that it is absent. `laneshift:contracts:test` now fails a cell that PHP answered after a failover. See [Failover in tests and in the numbers](/features/shadow#failover-in-tests-and-in-the-numbers).
3. Nothing else is required. Sticky canaries by `header:<Name>` or `cookie:<name>` and `laneshift:add` are new and optional.

## From 0.5.0 to 0.6.0 {#from-0-5}

## Do this

1. Upgrade the package and the lanes together: Sanctum's password check is exported under a new key.
2. Re-export and regenerate:

```bash
php artisan laneshift:export-config
php artisan laneshift:proxy caddy --write   # or nginx, apache, traefik: whichever you use
php artisan laneshift:compose --force       # if you use it; --force replaces your edits
```

Without `--force`, `laneshift:compose` keeps your files; add `LANESHIFT_TRUSTED_PROXIES=*` to the lane services by hand.

3. Rust lanes: see [Rust](#rust) below. Laravel Rust and Go lanes: see [Laravel Rust and Go lanes](#laravel-lanes).
4. If you run a canary on a route with several methods, run `laneshift:canary set` again for that route. It uses a new Redis key.

## Laravel Rust and Go lanes {#laravel-lanes}

Remember-me and users without a password now work on these lanes, through the adapter's middleware. Without it nothing breaks, but a user without a password cannot log in from a lane and nobody is remembered.

- Re-run `php artisan laneshift:export-config`: `users` now carries the `remember_token` column.
- Go: replace `auth.Session[User]{}` in the web middleware with `laravelgo.Session[User]{Store: store}`.
- Rust: register `PhpSessions` as a singleton and add `PhpGuard::<User>::default()` to the web group.
- The password lookup must tolerate a NULL password (Go: a `*string` column; Rust: return `Some("")`).
- Keep the framework's own "remember me" off, and remember a user with `laravelgo.Remember(req)` (Go) or the `Remember` extractor (Rust). See [Remember me](/features/laravel-frameworks#remember-me).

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
