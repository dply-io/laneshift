# Laravel Rust and Go lanes

A lane can be a [Laravel Rust](https://github.com/laravel/rust) or [Laravel Go](https://github.com/laravel/go) app.
An adapter gives it PHP's sessions: your users stay logged in, forms keep their CSRF token, and login and logout
work from either side. Tested with version 0.4.0 of both. Released in 0.6.0.

You need Rust 1.99 (what `laravel-rust` 0.4 needs) or Go 1.27. A complete lane you can run is in
[`crates/laneshift-laravel/examples/lane.rs`](https://github.com/dply-io/laneshift/blob/main/crates/laneshift-laravel/examples/lane.rs) and
[`go/laravelgo/example/lane`](https://github.com/dply-io/laneshift/tree/main/go/laravelgo/example/lane).

On their own, these frameworks cannot read a PHP session. One request to such a lane replaces the session cookie and
logs the user out of PHP.

## Set it up in 5 minutes

The adapter is code in the lane, so `laneshift:add` generates nothing for it. It prints the step and changes no file.

1. Preview: `php artisan laneshift:add laravel-frameworks --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and the one step: follow [Set up](#set-up) below.
2. Do that, then run the complete lane from [Run the example](#run-the-example).
3. Check it: [Run the example](#run-the-example) shows the answers to expect, and `php artisan laneshift:doctor` checks the session settings.
4. Undo: there is nothing to undo; remove the adapter from the lane.

## Set up

1. Give the lane PHP's `APP_KEY`, `SESSION_DRIVER` and `SESSION_COOKIE`, its public `APP_URL`, and
   `SESSION_ENCRYPT=false`. If PHP changes `SESSION_LIFETIME`, `SESSION_PATH`, `SESSION_DOMAIN`,
   `SESSION_SECURE_COOKIE` or `SESSION_SAME_SITE`, set the same values on the lane.
2. Register the store under PHP's driver name (`redis` or `database`). You pass it one function: the user's stored
   password hash, which the framework needs to accept the login. Rust: `None` for no such user, `Some("")` for a user
   without a password (a NULL `password` column). Go: `""` for both, and the user type's `AuthPassword` must cope
   with NULL (a `*string` column).
3. Replace the framework's session middleware with the adapter's, for [PHP's "remember me"](#remember-me) and for
   users without a password.

::: code-group
<!-- not-checked: needs go.laravel.com; the full program is go/laravelgo/example/lane -->
```go [Go]
// module github.com/dply-io/laneshift/go/laravelgo
manager, err := laneshift.NewSessionManager(config, redisClient, database)
store, err := laravelgo.New(manager, passwordHash) // func(ctx, userID) (string, error)

laravel.Run(laravel.Options{
    SessionStores: map[string]session.Store{"redis": store},
    Middleware: func(m *laravel.Middleware, _ *config.Config) {
        m.Web.Append(laravelgo.Session[User]{Store: store}) // instead of auth.Session[User]{}
    },
    // drivers and routes as usual
})
```
<!-- not-checked: needs laravel-rust; the full program is crates/laneshift-laravel/examples/lane.rs -->
```rust [Rust]
// crate laneshift-laravel
app.sessions().extend("redis", |_| php_sessions()); // PhpSessions::new(shift, |user_id| password_hash(user_id))
app.singleton(|_| php_sessions());                   // what the middleware reads
// ... and in with_middleware:
middleware.web(|web| { web.append(laneshift_laravel::PhpGuard::<User>::default()); });
```
:::

4. Keep the framework's own "remember me" off: your user type returns no remember token (`AuthRememberToken` returns
   `""`, `remember_token` returns `None`), and you never pass `remember: true` to its login (that would also rotate
   the user's token and end their PHP remember cookies). The framework's remember cookie is one PHP can neither read
   nor end. Keep writing the token when the framework asks (`UpdateRememberToken`, `update_remember_token`): that is
   how a logout on the lane ends PHP's remember cookies. To remember a user, see [below](#remember-me).
5. Add the health route the proxy asks for. The frameworks' own health page is HTML, and the proxy needs JSON:
   `GET /__laneshift/health` answering `{"ok": true}`.

`laneshift:dev` sets `SERVER_HOST` and `SERVER_PORT`, which these frameworks listen on.

## Run the example

The example lanes are the quickest way to see it work. They add `/lane/me`, `/lane/login`, `/lane/logout`, `/lane/put` and `/lane/flash`. Needed first: a Laravel app with `SESSION_DRIVER=redis` (or `database`), a user whose password is hashed with bcrypt, and a `GET /whoami` route in PHP that returns `Auth::id()` as JSON, so you can see the login from the PHP side.

1. Put these in the app's `.env`. The first group is what the adapter needs; the rest is what these frameworks read themselves, and they stop at boot when it does not fit them.

```bash
SESSION_COOKIE=ls_session              # PHP's cookie name, spelled out (a new app derives it from APP_NAME)
SESSION_ENCRYPT=false                  # the adapter refuses to start otherwise
LOG_CHANNEL=stderr                     # "stack" stops Laravel Go at boot: LOG_CHANNEL is set to "stack", which isn't a list of the log channels stderr, stdout, daily, and laravel-cloud-socket
LANE_DB_DRIVER=sqlite                  # Go example only: sqlite, mysql or pgx
LANE_DB_DSN=/abs/path/database.sqlite  # Go example only: without the pair, sql: unknown driver "" (forgotten import?)
```

`DB_CONNECTION=sqlite` also stops Laravel Go (`laravel: DB_CONNECTION is set to "sqlite", which isn't a connection in config.Database.Connections`), so start that lane without it, for example `env -u DB_CONNECTION go run .`. The Rust example reads `users` with `deleted_at is null`: Laravel's default `users` table has no `deleted_at`, and without it the login answers `500 no such column: deleted_at`. Add the column, or take that condition out of the example's query.

2. Send `/lane/*` to the lane and tell `laneshift:dev` how to start it (the dev command runs in the example's folder):

```php
'lanes' => ['go' => ['url' => env('LANESHIFT_GO_URL', 'http://127.0.0.1:7002')]],
'routes' => [['path' => '/lane/*', 'lane' => 'go']],
'dev' => ['lanes' => ['go' => ['command' => 'env -u DB_CONNECTION go run .', 'cwd' => '/path/to/laneshift/go/laravelgo/example/lane']]], // your checkout of the repository
```

For the Rust example use `cargo run --example lane` in `/path/to/laneshift/crates/laneshift-laravel`. Run `php artisan laneshift:export-config`, then `php artisan laneshift:dev`.

3. Log in on the lane and ask PHP who you are. The lane's POST routes need the CSRF token that `/lane/me` returns, sent as `X-CSRF-TOKEN` (without it: `403 {"message":"CSRF token mismatch."}`). Run in order, with one cookie jar (`-c jar -b jar` in curl):

```text
GET  /whoami                                                    -> 200 php  {"id":null}
GET  /lane/me                                                   -> 200 go   {"user":null,"token":"…","session":{},"errors":{}}
POST /lane/login?email=ann@example.com&password=secret          -> 200 go   {"ok":true}
GET  /whoami                                                    -> 200 php  {"id":1}
POST /lane/logout                                               -> 200 go   {"ok":true}
GET  /whoami                                                    -> 200 php  {"id":null}
```

PHP sees the user logged in after the lane's login and a guest after its logout. That is the whole check: both examples gave this output in a fresh app.

## What a lane writes

The lane writes PHP's own format, for both `session.serialization` values:

- Login gives the session a new id, removes the old one, and stores the user under PHP's key with the password hash
  `AuthenticateSession` checks. PHP sees the user logged in.
- Logout removes the session. PHP sees a guest, and PHP's remember cookies stop working.
- Only the keys a request changed are rewritten. Other values, PHP objects included, are left byte for byte. A value
  the lane changes is stored as plain arrays, numbers and strings.
- Flash messages and validation errors reach the next request, on PHP or on the lane.
- A session PHP destroyed while the lane was working on it is not created again.
- Writing a session key never changes who is logged in: the adapter ignores `login_*`, `password_hash_*` and
  `_laneshift*`, and takes a login from `_auth` only when the framework's own login made it.
- A user without a password logs in as `SessionGuard::login()` does it: PHP gets the user's id and no
  `password_hash_web`. All such users share one framework fingerprint, so the fingerprint cannot prove who logged in.
  The adapter's middleware proves it instead: after the handler it signs the id of the user the framework's guard
  holds (the guard sets that only by its own load or login), and a login for a user without a password counts only
  with that signature. Without the middleware, such a login is still ignored.

As in Laravel, two requests that change the same session at once do not merge: the later write of a key wins.

## Remember me

The adapter's middleware (`laravelgo.Session`, `PhpGuard`) honours PHP's `remember_web_<hash>` cookie as
`SessionGuard::user()` does, on lanes and on the [base lanes](/features/sessions#remember-me).

- When the session names no user, a remember cookie that decrypts with `APP_KEY`, whose token equals the user's
  `remember_token` and whose password part is the HMAC of the user's password (or the hash itself, as older Laravel
  wrote it) logs that user in: the session gets a new id and the login, in PHP's format. PHP then sees the same login.
- A user without a password, a missing or empty (or `"0"`) token, a changed password, a rotated token and a deleted or
  soft-deleted user are all guests.
- A session whose login no longer counts (a changed password, with `AuthenticateSession`) is never brought back by a
  remember cookie that is still good.
- A logout, or a login the framework drops, removes the cookie from that browser, as `logoutCurrentDevice` does. A
  logout also writes a new token, which ends every copy. A copy of the cookie kept elsewhere survives
  `logoutCurrentDevice`, as it does in PHP.
- To remember a user at login, log in with the framework's `remember` flag off and then call
  `laravelgo.Remember(req)` (Go) or take the `Remember` extractor and call `remember.me()` (Rust). The cookie is
  PHP's own format, lasts 400 days, and is set only for a user with a password; a user without a remember token gets
  one. After a password change on the lane, the current browser's cookie is not set again: it stops working, and
  the next login with "remember me" sets a new one.
- The lane needs `users` in the export with the `remember_token` column (`php artisan laneshift:export-config`) and
  a database. Without them nobody is remembered. A custom provider or a global scope on the user model is not
  known to the lane: only `deleted_at` is checked.
- A lane marked `read_only_session` honours the cookie but never sets or removes it.

## A lane that only reads

To keep every session change on PHP, make the adapter read-only (`store.ReadOnly = true` in Go,
`PhpSessions::new(..)?.read_only()` in Rust) and mark the lane, then run `php artisan laneshift:export-config`. The
proxy then drops the session and `XSRF-TOKEN` cookies that lane sets.

The nginx, Apache, Caddy and Traefik rules that `laneshift:proxy` writes drop them too, but they drop **every** cookie
the marked lane sets, not only those two. Generate the rules again after you mark a lane.

```php
<?php
// config/laneshift.php
return [
    'lanes' => ['go' => ['url' => 'http://127.0.0.1:7002', 'read_only_session' => true]],
    'routes' => [['path' => '/account', 'lane' => 'go']],
];
```

Do not mark a lane that writes: its users could not log in through it.

## Limits

- `SESSION_ENCRYPT` must be off. The adapter refuses to start otherwise.
- Only the `redis` and `database` session drivers.
- The framework's own "remember me" is off: use [the adapter's](#remember-me).
- "Log out other devices" on the lane deletes the other sessions with the `database` driver. With `redis`, only
  `AuthenticateSession` ends them.
- A request without a valid token is refused with 403.
- Rust: every `sqlx` in your app must be 0.9.
