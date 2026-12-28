# Shared sessions, auth, CSRF

<ArtHero section />

Your users log in once in PHP, and your Rust and Go routes know who they are.

::: info At a glance
- **Does:** lets Rust and Go routes read the login that PHP created, including the CSRF check.
- **Need it when:** a route that needs a logged-in user moves to a lane.
- **Start with:** add the route to `'routes'`, then `php artisan laneshift:export-config`.
:::

## Set it up in 5 minutes

You need the starter lanes (`php artisan laneshift:install`) and a `redis`, `database`, `file` or `cookie` session driver.

1. Preview, which writes nothing: `php artisan laneshift:add sessions --dry-run`
2. Apply it: `php artisan laneshift:add sessions`. It adds one rule to `routes` in `config/laneshift.php` and runs `laneshift:export-config`:

   ```text
   ['path' => '/lane-demo/sessions/*', 'lane' => 'rust']
   ```

   Use `--route=/account` to send your real page to a lane instead. It also writes `lanes/<lane>/feature_sessions.go` or `lanes/<lane>/src/feature_sessions.rs`, registers it at the lane's `// laneshift:features` marker and adds the `laneshift` module or crate (see [`laneshift:add`](/features/add#lane-code)). The generated route answers who is logged in; it reads `redis`, `file` and `cookie` stores in Go and Rust. For `database`, Laravel's default, the lane needs its own connection, and the command says so: in Rust set `DATABASE_URL` (`mysql://`, `postgres://` or `sqlite://`) in the lane's environment; in Go open a `*sql.DB` with your driver at `var db *sql.DB` in the file. Until then a Go lane answers `503` and a Rust lane `500` for a logged-in request, each saying what is missing.
3. Check it: `php artisan laneshift:routes` prints

   ```text
   +---+-----------------------+---------+------+---------+--------+
   | # | path                  | methods | lane | options | source |
   +---+-----------------------+---------+------+---------+--------+
   | 1 | /lane-demo/sessions/* | *       | rust |         | config |
   +---+-----------------------+---------+------+---------+--------+
   ```

   `php artisan laneshift:doctor` prints a line per check (`session driver 'database' supported`) and starts a line with `!` or a cross for anything to fix.
4. See it working: `curl -s http://127.0.0.1:8080/lane-demo/sessions/x`. Run as a guest on a generated Go and a generated Rust lane, the answers were `{"authenticated":false,"lane":"go"}` and `{"lane":"rust","authenticated":false,"user_id":null,"has_csrf_token":false}`. A logged-in answer (`user_id` filled) was not tried: send your browser's session cookie to see yours.
5. Undo: delete the lane file and the registration line it added (the command prints them), delete the route line and run `php artisan laneshift:export-config`.

## Do this

::: code-group
```php [PHP]
// config/laneshift.php: add to 'routes', then run `php artisan laneshift:export-config`
['path' => '/account', 'lane' => 'rust'],   // or 'go'

// Login stays as it is.
```
```rust [Rust]
use axum::{extract::State, http::{HeaderMap, StatusCode}, response::{IntoResponse, Response}, Json};
use laneshift::{verify_csrf, Laneshift, Session};
use serde_json::json;

async fn update(State(ls): State<Laneshift>, headers: HeaderMap) -> Response {
    let session = match Session::load(&ls, &headers).await {   // id, user_id: Option<String>, csrf_token, get(key)
        Ok(s) => s,
        Err(e) => return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response(),
    };
    // second argument: the `_token` form field, when the body carries one
    if !verify_csrf(&ls, &headers, None, &session) {
        return StatusCode::from_u16(419).unwrap().into_response();
    }
    Json(json!({ "user_id": session.user_id })).into_response()   // None for a guest
}
```
```go [Go]
import (
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

// sessions, _ := laneshift.NewSessionManager(cfg, rdb, nil)   // once, in main
// http.ListenAndServe(addr, sessions.Middleware(mux))          // loads the session into the context
func update(sessions *laneshift.SessionManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := laneshift.FromContext(r.Context()) // nil for a guest; ID, UserID, CSRFToken, Get(key)
		if s == nil || !sessions.VerifyCSRF(r, s) {
			http.Error(w, "CSRF token mismatch", 419)
			return
		}
		w.Write([]byte("user " + s.UserID))
	}
}
```
:::

See [Before you start](/quick-start#before-you-start) for the shared keys and the export. The `database` session store also needs `DATABASE_URL`. What is not supported: [Limits](/reference/limits#shared-sessions-auth-csrf).

## Which session stores work

`redis`, `database`, `file` and `cookie`, with or without `SESSION_ENCRYPT`. After changing `SESSION_DRIVER`, run `export-config` again.

::: warning File sessions need a shared filesystem
With `SESSION_DRIVER=file` the session is a file on the machine that runs PHP. Every lane must **read and write that same directory**: the same machine, or a shared mount (NFS, a shared volume). A lane on its own disk cannot see anyone's login. If the lane mounts the directory somewhere else, set `LANESHIFT_SESSION_FILES`. The lane also needs the permission to write the files PHP creates. If lanes run on separate machines, use `redis` or `database` instead.
:::

- **`file`**: a lane answers with an error, not a guest, when the directory is not there. It runs Laravel's garbage collection lottery, so expired files go away even when PHP gets little traffic. It locks files the way PHP does (Unix only).
- **`cookie`**: nothing to share, the session travels in the request. A browser drops a cookie over about 4 KB. A copy of an old cookie stays valid until it expires, even after logout: that is how Laravel's cookie store works.

With the cookie store, a change to the session has to go back to the browser on the response. Inertia lanes use `flash_to` and `commit_to` in Rust, or `SessionState.WriteFlash` and `Commit` in Go. These work for every store that can be written. [Inertia](/features/inertia#session-flash-and-errors)

If the app uses `AuthenticateSession` (the `auth.session` middleware), the export says so and lanes check `password_hash_web` against the user's password, so "log out other devices" works on them too. That is one query per logged-in request and needs `DATABASE_URL`; a mismatch, a missing user or a custom user provider reads as a guest. Lanes never end the session or log anyone in or out.

Sanctum's own `sanctum.middleware.authenticate_session` is separate, as in Laravel: the export writes your `sanctum.stateful` list, and on the lanes' API surfaces (Go's `Sanctum` and `Api()`, Rust's `authenticate()` and `web_api`) the session cookie then counts only for requests whose `Referer` or `Origin` is on it, as PHP starts no session for the others. Those are checked: a session with no stored hash passes, a changed password answers 401. A lane route that stands in for a `web` route with `auth:sanctum` must use the web group or plain session loading, not these. Web routes are not affected.

## Check it works

You need a lane with the `/account` handler above (the `update` function, registered as a `POST /account` route), the `/account` rule in `routes`, and a logged-in browser or a script that holds the session cookie. The lane handler is the only code for `/account`: remove a PHP route of the same path.

Log in on a PHP page. Then run this in the browser console on the same site:

```js
const token = decodeURIComponent(document.cookie.match(/XSRF-TOKEN=([^;]+)/)[1])
await fetch('/account', { method: 'POST', headers: { 'X-XSRF-TOKEN': token } }).then(r => r.text())
```

You see your user id: Rust answers `{"user_id":"1"}`, Go `user 1`. Without the header you get `419` (Rust sends no body, Go sends `CSRF token mismatch`), and a request with no session cookie at all gets `419` too. Still a guest, or a `500`? Check `APP_KEY`, the key prefixes, and that you ran `export-config` since changing the session settings.

No browser? A script does the same. Save this as `account.mjs` (Node 20 or newer) and run `node account.mjs http://127.0.0.1:8080 /login-test /account`, where `/login-test` is any PHP route that logs a user in (see the throwaway `/php/login` in [Lane files](/send-lane-files)):

```js
const [base, login, path] = process.argv.slice(2)
const jar = {}
const keep = (r) => r.headers.getSetCookie().forEach((c) => { const [kv] = c.split(';'); jar[kv.split('=')[0]] = kv.slice(kv.indexOf('=') + 1) })
const cookies = () => Object.entries(jar).map(([k, v]) => `${k}=${v}`).join('; ')
keep(await fetch(base + login, { headers: { Cookie: cookies() } }))
const post = async (headers) => { const r = await fetch(base + path, { method: 'POST', headers: { Cookie: cookies(), ...headers } }); return `${r.status} ${await r.text()}` }
console.log('with the token:   ', await post({ 'X-XSRF-TOKEN': decodeURIComponent(jar['XSRF-TOKEN']) }))
console.log('without the token:', await post({}))
```

For a lane `/account` it prints `with the token:    200 {"user_id":"1"}` and `without the token: 419`.

::: warning Common mistakes
- **Lane sees no user** — `APP_KEY` mismatch, wrong session store, or a config exported before you changed session settings. [Compatibility](/compatibility#sessions)
- **Everyone is logged out of the lane** — keys were rotated in one place only. Match `APP_KEY` and `APP_PREVIOUS_KEYS`. [Compatibility](/compatibility#sessions)
- **`419` on every POST** — the request carries no `X-XSRF-TOKEN` or `X-CSRF-TOKEN` header (or `_token` field, in Go), or no session cookie. A browser sends the cookie; a script has to send both. In Rust, pass the `_token` form field as the second argument of `verify_csrf` when the body has one.
- **A login or logout route goes to a lane** — it never does. Those routes always stay in Laravel. [Login and logout](#login-and-logout-stay-in-laravel)
:::

## Try it

Encrypt a Laravel cookie, watch a lane read it, then break the CSRF token.

<TryIt>

<SessionCookieLab/>

</TryIt>

## Login and logout stay in Laravel

Lanes built on the laneshift crate or Go module do not log anyone in or out, and never change a password (a [Laravel Rust or Go lane](/features/laravel-frameworks) can log users in and out): that is Laravel's code (hooks, listeners, 2FA, lockout), and a lane would skip it. So login, logout, registration and password routes always go to Laravel, even if a route rule, the fallback lane, a canary or `X-Laneshift-Force-Lane` says otherwise. The proxy answers them with `X-Laneshift-Pinned: auth`.

- The usual Laravel paths are built into the proxy.
- The export adds your app's own: in Laravel by route name (`login`, `logout`, `register`, `password.*`, ...) or auth controller.
- Anything else, list in `pins` with `'reason' => 'auth'` (`config/laneshift.php`).

The Caddy, nginx and Traefik snippets from `laneshift:proxy` keep these paths and `#[PinnedToPhp]` actions on PHP too (other pins work only in `laneshift-proxy`).

A logout ends the session in every lane, and a copy of the old cookie is a guest, wherever the session is stored on the server (`redis`, `database` or `file`). With the `cookie` store the session lives in the browser, so a saved copy of the old cookies still works until it expires, in PHP and in lanes alike.

:::: details How it matches Laravel

Lanes read the Laravel session directly, so there is no second login.

- **Cookie**: Laravel's encrypted cookie (AES-256-CBC or GCM, per `APP_KEY`). The `base64:` prefix is handled and `APP_PREVIOUS_KEYS` are tried. The decrypted value is the `session_id`, including the HMAC cookie-value prefix used by Laravel 11/12 `EncryptCookies`.
- **Stores**: `redis`, `database` (the `sessions` table), `file` (`<session.files>/<id>`) and `cookie` (a second cookie named after the session id).
- **Expiry**: as in Laravel, by the row's `last_activity`, the file's modification time, or the cookie's `expires`. A lane that only reads does not extend a session.
- **Payload**: PHP `serialize` or JSON (`'serialization' => 'json'`, the Laravel 13 default). `login_web_<hash>` holds the user id, `_token` the CSRF token. A lane that flashes validation errors writes them in the format it read.
- **CSRF**: a `_token` field, else the `X-CSRF-TOKEN` header, else `X-XSRF-TOKEN`, compared to the session's `_token` (in Rust you pass the field yourself). On Laravel 13, `Sec-Fetch-Site: same-origin` passes without a token, as in PHP, when the export says the `web` group runs `PreventRequestForgery`. That trusts the browser: a script injected anywhere on the origin could already read a token, but other apps on the same origin (and, with `allowSameSite`, sibling subdomains) can then write without one.
- **Deleted users**: with a database configured, the lane checks the user row (and `deleted_at`), as the guard does.
- <a id="remember-me"></a>**Remember me**: when the session names no user, PHP's `remember_web_<hash>` cookie logs one in for that request, as `SessionGuard::user()` does: the id, the `remember_token` column and the HMAC of the password must all match. A rotated token (logout), a changed password, a missing token, a user without a password and a deleted user are guests, and a session whose login no longer counts is not revived. The lane writes nothing, so PHP does the real login on its next request. It needs `users` in the export (with the `remember_token` column) and a database. Go: `SessionManager.Recall`; Rust: `session::recall`.

In PHP there is nothing to do: it is the reference implementation (`$request->session()->get('_token')`).

Cookie name, driver, table, lifetime, serialization, encryption and the file or cookie settings come from the exported `session` section. Without it (no export), Go reads `SESSION_COOKIE` or builds `<app>_session`, and Rust defaults to `laravel_session` and `redis`.

See [Compatibility](/compatibility) for formats that are not supported.

::::
