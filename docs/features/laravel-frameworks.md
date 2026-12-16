# Laravel Rust and Go lanes

A lane can be a [Laravel Rust](https://github.com/laravel/rust) or [Laravel Go](https://github.com/laravel/go) app.
An adapter gives it PHP's sessions: your users stay logged in, forms keep their CSRF token, and login and logout
work from either side. Tested with version 0.4.0 of both. Not in a release yet: use it from the repository.

You need Rust 1.99 (what `laravel-rust` 0.4 needs) or Go 1.27. A complete lane you can run is in
[`crates/laneshift-laravel/examples/lane.rs`](https://github.com/dply-io/laneshift/blob/main/crates/laneshift-laravel/examples/lane.rs) and
[`go/laravelgo/example/lane`](https://github.com/dply-io/laneshift/tree/main/go/laravelgo/example/lane).

On their own, these frameworks cannot read a PHP session. One request to such a lane replaces the session cookie and
logs the user out of PHP.

## Set up

1. Give the lane PHP's `APP_KEY`, `SESSION_DRIVER` and `SESSION_COOKIE`, its public `APP_URL`, and
   `SESSION_ENCRYPT=false`. If PHP changes `SESSION_LIFETIME`, `SESSION_PATH`, `SESSION_DOMAIN`,
   `SESSION_SECURE_COOKIE` or `SESSION_SAME_SITE`, set the same values on the lane.
2. Register the store under PHP's driver name (`redis` or `database`). You pass it one function: the user's stored
   password hash, which the framework needs to accept the login.

::: code-group
<!-- not-checked: needs go.laravel.com; the full program is go/laravelgo/example/lane -->
```go [Go]
// module github.com/dply-io/laneshift/go/laravelgo
manager, err := laneshift.NewSessionManager(config, redisClient, database)
store, err := laravelgo.New(manager, passwordHash) // func(ctx, userID) (string, error)

laravel.Run(laravel.Options{
    SessionStores: map[string]session.Store{"redis": store},
    // drivers, middleware and routes as usual
})
```
<!-- not-checked: needs laravel-rust; the full program is crates/laneshift-laravel/examples/lane.rs -->
```rust [Rust]
// crate laneshift-laravel
app.sessions().extend("redis", |_| async {
    PhpSessions::new(shift().await?, |user_id| password_hash(user_id))
});
```
:::

3. Turn "remember me" off on the lane: your user type returns no remember token (`AuthRememberToken` returns `""`,
   `remember_token` returns `None`). PHP's `logoutCurrentDevice` cannot end a lane's remember cookie. Keep writing
   the token when the framework asks (`UpdateRememberToken`, `update_remember_token`): that is how a logout on the
   lane ends PHP's remember cookies.
4. Add the health route the proxy asks for. The frameworks' own health page is HTML, and the proxy needs JSON:
   `GET /__laneshift/health` answering `{"ok": true}`.

`laneshift:dev` sets `SERVER_HOST` and `SERVER_PORT`, which these frameworks listen on.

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
  `_laneshift`, and takes a login from `_auth` only when the framework's own login made it. So a user without a
  password cannot be logged in from the lane.

As in Laravel, two requests that change the same session at once do not merge: the later write of a key wins.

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
- Only the `redis` and `database` session drivers. A user who is logged in only through "remember me" is a guest.
- "Log out other devices" on the lane deletes the other sessions with the `database` driver. With `redis`, only
  `AuthenticateSession` ends them.
- A request without a valid token is refused with 403.
- Rust: user ids that are not numbers work only when the app does not use `AuthenticateSession`.
- Rust: every `sqlx` in your app must be 0.9.
