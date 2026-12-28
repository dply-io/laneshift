# Changelog

## Unreleased

## 0.9.0 - 2026-12-29

### Fixed

- `laneshift:add` on a Rust lane from `laneshift:install`: the lane stopped compiling (`unresolved import serde_json`).
  The starter now depends on `serde_json`, and `add` adds whatever crate a generated file uses to older lanes.
- `laneshift:add` without `--lane` after `make:lane`: the code went into `lanes/rust`, which `laneshift:dev` no
  longer runs, and the URL answered 404. It now picks the lane `dev` runs, asks when it cannot tell, and prints it.
- `add flags-maintenance` on an `install` lane: a route was added with no code behind it, with a garbled message.
  It now writes nothing and says which lane to use.
- Generated Rust cache route: `"remembered_for_a_minute": null` on a cache hit.
- `laneshift:dev` with no `REDIS_URL` in `.env`: lane routes failed with `redis.url (or REDIS_URL) not set`. `dev`
  now builds it from Laravel's Redis settings.
- Sessions with the `database` driver: the Go route answered `session store error` even with `DATABASE_URL`. Both
  lanes now say what they need, and `add` warns.
- `add --no-tidy`: the Go build failed with `missing go.sum entry` and nothing said to run `go mod tidy`.
- Lanes made before the `// laneshift:features` markers: the printed Go lines did not compile.
- `add <feature> --lane=go` after adding it for Rust: the printed URL still reached the Rust lane, with no word on
  how to switch.
- `add` with another `--route` on a feature already set up: a route was added that nothing served, or `--force`
  left the old one behind. A `--route` such as `/x*` added a route and no code.
- The warning to point `dev.lanes.<kind>.cwd` at the lane appeared when it already did.
- `laneshift:install` lanes answered feature routes during `php artisan down`; new ones answer 503.

### Security

- Test and development dependencies in the two lockfiles: `egulias/email-validator` 4.0.7, `league/commonmark` 2.12.0,
  `nesbot/carbon` 3.17.0 and `nette/utils` 4.1.7 (six advisories published 2026-12-26 to 2026-12-28). None is a
  dependency of the package itself; they come in through `laravel/framework`.

### Added

- `php artisan laneshift:retire`: a read-only report of the PHP code that routes moved to a lane no longer
  need. Each lane-served route is SAFE TO REMOVE, KEEP or UNKNOWN with the reason, the file and lines, and a
  best-effort list of controllers, classes, form requests, middleware and views that would be unused.
  `--json`, `--lane=`, `--only=`, `--no-live`, `--min-requests=`, `--accept-failover`. See
  [Retire PHP code](https://github.com/dply-io/laneshift/blob/main/docs/features/retire.md).

## 0.8.0 - 2026-12-23

### Security

- Test and development dependencies: `league/commonmark` 2.10.12 to 2.11.1 in the two lockfiles (advisory
  PKSA-pfdn-kcbw-n4m7, published 2026-12-22). It is not a dependency of the package itself.

### Added

- `laneshift:add` now writes the lane code, in Rust and Go, for `rate-limit`, `sessions`, `cache`, `signed-urls`,
  `validation`, `streaming`, `tracing` and `flags-maintenance`: a small commented file in the lane
  (`feature_<name>.go` or `src/feature_<name>.rs`), one registration line at a marker comment, and the laneshift
  dependency in `go.mod` / `Cargo.toml` at the installed version (`go mod tidy` runs unless `--no-tidy`). It never
  overwrites a file you changed (`--force` does), a second run changes nothing, and `--dry-run` prints every file and
  edit. Lanes from `make:lane` and `laneshift:install` now carry the markers (`// laneshift:features` in Go,
  `// laneshift:features:mods` and `:calls` in Rust); an older lane gets the exact line printed. `sanctum`, `inertia`,
  `resources`, `laravel-frameworks`, `contracts`, `models` and `storage` still print steps. Each feature was built
  (`go vet`/`go build`, `cargo check`) and run on a Go and a Rust lane.

## 0.7.0 - 2026-12-21

### Added

- `php artisan laneshift:add <feature>` sets up one feature in one command: it adds the route (or pin) to
  `config/laneshift.php` and the `CACHE_STORE=redis` line to `.env` where the feature needs them, runs
  `laneshift:export-config`, and ends by printing what changed, how to see it working and how to undo it. With no
  argument it lists the features and whether each is set up. `--dry-run` prints the change and writes nothing;
  `--lane=` and `--route=` pick the lane project and the path; `--force` also changes an `.env` key set to another
  value. It never replaces a route entry or value you set, and a second run changes nothing. The table of features is
  `Laneshift\Features`. It writes no lane code: for features that are lane code it prints the steps. Every page under
  `docs/features` now starts with a "Set it up in 5 minutes" section, and `docs/features/add.md` describes the command.

- Canary `sticky` accepts `header:<Name>` and `cookie:<name>` (for example `header:X-Tenant-Id`): the lane is chosen by
  `crc32(value) % 100`, so `percent` is a share of tenants rather than sessions. A missing or empty value falls back to
  `session`. Bad values are refused by route-map validation and by the proxy at load. `laneshift:canary list` shows the
  sticky mode. A `user` mode was left out: the session cookie is encrypted, so the proxy cannot read the user id.

### Behaviour change

- A request that failed over to PHP (`fallback_failover: php`) now counts as an error for the lane that failed. Before,
  the failed lane's stats recorded PHP's 200 and the failure was visible only in the failover count. Now `errors` in
  `GET /__laneshift/stats`, the console (including its red error flag) and `laneshift:top` go up for that lane, so an
  alert on lane errors will fire for a lane that only fails over. The visitor still gets the page. Canary rollback and
  ramp are unchanged: they read the canary's own counters and failover never applies to a canaried route.

### Fixed

- A forced lane (`X-Laneshift-Force-Lane`) on a route that matched, failing over to PHP, no longer panics the
  proxy.

- `laneshift:contracts:test` marks a cell as failed when the proxy failed that forced lane over to PHP
  (`X-Laneshift-Failover`). Before, PHP's answer was compared as the lane's own and could pass.

### Added

- Docs: a test snippet for asserting a forced-lane failover, and the error count, on the Shadow, Contracts, Console and
  Limits pages and in the proxy README.
- Tests that a failover (fallback lane or forced lane) answers with `X-Laneshift-Lane: php` and
  `X-Laneshift-Failover: <failed lane>` and raises the failed lane's error count. The docs describe both.

### Docs

- Benchmarks: the `ping` route re-measured on v0.6.0 (median of 3 runs, load average 23 to 43 on 10 CPUs, so still
  a busy machine). The chart, the table and the ratios on the Benchmark results page and the site follow
  `docs/bench/ping.json`. The v0.2.0 against v0.3.0 proxy comparison and the `products` run stay as measured on those
  versions.

## 0.6.0 - 2026-12-17

### Upgrade notes

Read these before upgrading; several are behaviour changes.

1. Re-run `laneshift:export-config`, `laneshift:proxy` and `laneshift:compose`. Upgrade the lanes and the export
   together: Sanctum's stateful frontends and password check are exported under new keys.
2. **Rust:** the crate is on `sqlx` 0.9 and needs Rust 1.94 or newer. `ls.db()` returns a 0.9 `AnyPool`: move your app
   to `sqlx` 0.9 and wrap built SQL strings in `sqlx::AssertSqlSafe`. The
   `laneshift-laravel` adapter needs what `laravel-rust` 0.4 needs, currently Rust 1.99.
3. **Rust:** user ids are strings, so UUIDs and ULIDs work. `Session.user_id`, `Auth::user_id()` and `Ctx::user_id()`
   are `Option<String>`, the axum `Auth.id` is `String` (`id()` is `&str`), `on_for` takes a `UserId` and
   `Flags::active_for` any `Display` value. JSON built from them now has a string id. `AccessToken.tokenable_id` and
   `user_id` are strings, and `create_token` and `revoke_all_tokens` take any `Display` id.
4. With Sanctum installed, the lanes' API surfaces (Go `Sanctum` and `Api()`, Rust `authenticate()` and `web_api`)
   accept the session cookie only from a `sanctum.stateful` `Referer` or `Origin`, and not at all without
   `statefulApi()`, as Laravel's `api` group does. A lane route that stands in for a `web` route and reads the
   session (with or without `auth:sanctum`) must use the web group.
5. Cache `put` with a ttl of zero removes the key (Go `Put`/`Add` with `ttl <= 0` too); use `forever` (Go
   `Cache.Forever`, new).
6. Queue workers now honour tries, `backoff`, `retryUntil`, `queue:pause` and maintenance mode (below). To work a
   paused queue: Go `queue.Force = true`, Rust `.force()`.
7. A canary on a route with several methods uses a new Redis key: run `laneshift:canary set` again for such a route.
8. The response cache is skipped for more requests (any cookie, or a credential-looking header). Expect a lower hit
   rate where browsers send cookies.
9. `export-config`, `make:lane`, `contracts:test` and `contracts:generate` now refuse input they used to ignore.
10. **Laravel Rust and Laravel Go lanes:** re-run `laneshift:export-config` (`users` now carries the `remember_token`
    column). Go: replace `auth.Session[User]{}` in the web middleware with
    `laravelgo.Session[User]{Store: store}`. Rust: register `PhpSessions` as a singleton and add
    `PhpGuard::<User>::default()` to the web group. Without the middleware nothing breaks, but a user without a
    password cannot log in from a lane and nobody is remembered. The password lookup must tolerate a NULL password
    (Go `*string` column; Rust returns `Some("")`). Keep the framework's own "remember me" off and use
    `laravelgo.Remember(req)` / the Rust `Remember` extractor to remember a user.

### Security

Proxy:

- The console and `/__laneshift/fallback` are closed without a token, also to local requests. `--console-local` (or
  `LANESHIFT_CONSOLE_LOCAL=1`) lets local requests in; `laneshift:dev` sets it. `/__laneshift/fallback` now needs the
  same access as the console.
- Request headers with `_` in the name are no longer forwarded to any lane (nginx's default).
- The response cache is skipped for a `GET`/`HEAD` with a body, and for a request with any cookie (analytics cookies
  too) or a header whose name contains `auth`, `token`, `key`, `secret`, `session`, `credential`, `cookie`,
  `signature`, `jwt`, `assertion`, `client-cert`, `remote-user`, `remote-email`, `forwarded-user` or
  `forwarded-email`, unless the route's `vary` lists that header.
- A route or pin for `GET` also matches `HEAD`, and `*` also matches a newline, in the proxy and in the generated
  nginx, Apache, Caddy and Traefik files. A `GET` lane route must answer `HEAD`.
- `CONNECT` answers 405 (it answered 502). A request line over 64 KB answers 414, and a request line plus headers
  over 64 KB answers 431 (PHP's built-in server dropped these, which showed as 502).
- The connection closes after a chunked request, so bytes a front counted by `Content-Length` are not served as a
  second request.
- A client's `X-Laneshift-Trace-Id` no longer reaches a lane.

Go and Rust:

- `LANESHIFT_TRUSTED_PROXIES` (comma separated addresses or CIDRs, or `*` for the direct peer) names the proxies whose
  `X-Forwarded-For` is read; it replaces the loopback default. `laneshift:compose` sets `*` on the lane services.
- A session whose user is deleted or soft-deleted is a guest (lanes with a database; needs the new export).
- Go `Api()`: on an unsafe method a session cookie counts only with CSRF proof.
- Go CSRF check: `_token` (body, then query) is compared before the headers, so a wrong one is refused even with a right
  `X-CSRF-TOKEN`. A form or JSON body is now read (up to 8MiB) before the handler runs.
- Go `BearerToken`: `bearer` in any case, cut at the first comma, as Laravel. A token with an unreadable `expires_at`
  is expired.
- Rust: a token whose model is not `sanctum.user_model` no longer authenticates (`authenticate`, `router.web`).
- Rust maintenance mode: a path with dot segments or an encoded slash never matches an `except` entry, and an error
  reading the maintenance state answers 503 without the error text.
- With Sanctum installed, a session cookie on an API request counts only from a stateful frontend, whether or not
  Sanctum's `authenticate_session` is on. A cookie no longer beats a bearer key from any origin, and a stolen session
  cannot outlive a password change by leaving out `Origin` and `Referer`.
- A user without a password can be logged in from a Laravel Rust or Go lane only with the adapter middleware's
  id-bound signature (all such users share one framework fingerprint, so the fingerprint alone proves nothing). A
  forged `_auth` id, fingerprint or marker never logs one in, or turns one into another user.
- A remember cookie never revives a session whose login was ended by a changed password. Remember cookies fail
  closed: a bad token, a password-less user, a deleted or soft-deleted user and a changed password are all guests.
- Rust: a lock with a zero ttl has no expiry, as in Laravel (it expired after 1 ms).
- Validation is as strict as Laravel where it was looser (blank and required, including Unicode-only whitespace,
  numeric, integer, regex, email including Go's, URL, UUID, dates). `validated()` no longer returns unlisted keys of
  an array that has child rules.
- Decryption and signed URLs accept only what Laravel accepts; odd `expires` values no longer mean "never expires".
- Go `VerifyRelative` signs over `'/'.$request->path()`, as Laravel: it accepted a relative signature for the root
  URL, and for a path with a trailing slash, that Laravel refuses.

### Added

- Demo: every demo page has a "Code used" panel with PHP, Rust and Go tabs: the real handlers, cut from the source files
  when the page loads (`demo/config/demo-code.php`), with file and line range and the route-map rule that sent the
  request to that lane. `tests/Feature/DemoCodeTest.php` fails if a snippet goes missing or empty. `/demo` and `/demo/`
  now redirect to the demo home (they answered 404 under `php artisan serve`), and the lane pickers no longer cut
  "rust" to "rus". The protected-route and export panels showed `&lt;lane&gt;` literally; fixed.
- Docs for AI tools: every docs page has a **Markdown** button that opens its source (`/docs/<page>.md`, plain text,
  no Vue tags, links under `/docs`), `/docs/llms.txt` lists every page and `/docs/llms-full.txt` is all of them in one
  file. Both are also served at the demo's root (`/llms.txt`, `/llms-full.txt`), where tools look for them. Add the
  two root routes to your own host if you serve the docs elsewhere. There is a **Changelog** page under Reference.
- Lanes can be Laravel Rust or Laravel Go apps (tested with 0.4.0 of both): session adapters in the new
  `laneshift-laravel` crate and `go/laravelgo` module. A lane sees PHP's login, and login, logout and session changes
  made on the lane are written in PHP's format. A session write by name cannot change who is logged in.
  [Docs](https://github.com/dply-io/laneshift/blob/main/docs/features/laravel-frameworks.md).
- A write API for the `redis` and `database` session drivers. Go: `SessionManager.Write`, `Destroy`, `DestroyOthers`,
  `Session.Raw` and `ParseErrors`. Rust: `session_write`, `Session::raw` and `SessionCfg::serialization`.
- A lane marked `'read_only_session' => true` cannot set the session or `XSRF-TOKEN` cookie through the proxy. The
  generated nginx, Apache, Caddy and Traefik rules drop all of that lane's cookies.
- "Remember me" on lanes, matching Laravel 13's `SessionGuard` (token, password HMAC, deleted users, logout). The Go
  and Rust base libraries read PHP's `remember_web_<hash>` cookie (Go `SessionManager.Recall`/`Recaller`,
  `Session.ViaRemember`; Rust `session::recall`/`recaller`, `Session::via_remember`); the Laravel Rust and Go adapters
  log the user in, end the cookie on logout and issue it (`laravelgo.Remember`, Rust `Remember`). Tested against real
  PHP. [Docs](https://github.com/dply-io/laneshift/blob/main/docs/features/laravel-frameworks.md#remember-me).
- Users without a password can log in from a Laravel Rust or Go lane (with the adapter middleware).
- Rust: `Session::load_by_id`, `Session::data` and `session::LOGIN_KEY`.
- `laneshift-laravel` ships its MIT licence and README, and depends on the 0.6 `laneshift` crate; `go/laravelgo`
  requires the new `go/` module version. Version numbers are 0.6.0 (`RELEASING.md` has the release steps).
- CI runs the Laravel lanes against SQLite, MySQL, MariaDB and PostgreSQL.

### Fixed: matching Laravel

Most were found by differential tests against Laravel 13 (`tests/parity`).

- Sanctum's `authenticate_session` no longer turns the password check on for every request. It applies to stateful
  API requests only, as in Laravel, so a password change no longer signs web sessions out of lanes while PHP keeps
  them.
- A user whose password is NULL is never remembered, as in Laravel 13 (12 accepts or throws). A user model's global
  scopes are not known to the lane: only `deleted_at` is checked.
- Of two uploaded files with the same field name, Go and Rust keep the last, as PHP does.
- On Laravel 13 an unsafe request with `Sec-Fetch-Site: same-origin` needs no CSRF token, as in PHP; `allowSameSite`
  and `originOnly` are honoured. This trusts the browser's header: any page or script on the same origin (and, with
  `allowSameSite`, any sibling subdomain) can send writes without the token.
- Cache numbers are stored and read as Laravel does; only numeric values are stored unserialized.
- A feature flag that is neither a bool nor an array (a bare number or string) is off.
- Go rate limiter: a decay of zero or less is kept as zero.
- Go and Rust `remaining` (and `RetriesLeft`, and the remaining count of Rust's `throttle`) clean the key twice, as
  Laravel's `RateLimiter::remaining` does: for a key that changes when cleaned (`é`, `<`, `&`, `'`), it read the wrong
  counter.
- Signed URLs are built byte for byte as Laravel builds them: the path is decoded and re-encoded (`%2F` becomes `/`),
  and the query is read as `parse_str` reads it (`a[]=1` becomes `a[0]=1`, the last duplicate wins, `.` becomes `_`),
  sorted as `ksort` sorts, with numeric keys written as bare values after the signature. Links already issued still
  verify.
- Validation `same`, `different` and `confirmed` compare as PHP's `===`: the order of an object's keys counts, and
  `{"0":"a"}` equals `["a"]`. In Go this needs the request's JSON (`ValidateRequest`, `ValidatorMakeJSON`); a Go map
  passed to `ValidatorMake` has no order.
- Rust: a session whose user id is a float, bool, empty string or array logs in the user PHP would find in the users
  table, and nobody when there is no users table to ask. A JSON session's large floats are read exactly, and `-0` as
  the int 0.
- Rust: `Crypt::decrypt_string_bytes` (new) reads a payload that is not UTF-8; `decrypt_string` still refuses it.
- Pagination: the path's trailing slash is trimmed, a `page`/`cursor` key in the query is not carried over (the page
  comes last), and cursors are encoded and decoded as Laravel does.
- Rust: using a Sanctum token also sets `updated_at`.
- Rust: Sanctum tokens work for UUID and ULID users.

Queue workers (Go and Rust) follow `queue:work`:

- The job's `backoff` (or `delay`) and `retryUntil` are honoured, and `maxTries: 0` means unlimited.
- A job already past its tries or its `retryUntil` is failed without running (Go used to run it, for example after a
  worker crash with the default of one try).
- A paused queue (`queue:pause`) is not worked, and no job is taken during maintenance. New Go fields: `Queue.Cache`,
  `Queue.Maintenance` (set by `NewQueue`).
- Pushed payloads carry `argsJson`, so empty arrays and big integers survive Redis; Rust also pushes `:notify`.

Proxy and PHP:

- The proxy does not serve or store response cache entries during maintenance.
- A canary on a route with several methods uses the proxy's Redis key (methods sorted).
- `Laneshift\Bridge\RunLaneJob` properties are `mixed`: a lane's job data may be a scalar or null. An app with its own
  copy of the class should widen it too.
- The proxy health check sends the host of `app.url`, so a lane that checks the host accepts it.

### Fixed: developer tooling

- `export-config` refuses what it ignored or crashed on: unknown keys in a route (`method`, `shadows`), `{param}` in a
  config path or pin (use `*`), and wrong types (`routes`, `lanes`, `methods`, `lane`).
- `laneshift:proxy caddy` writes `path_regexp` instead of `path`: matching is case-sensitive and `*` crosses `/`, as
  everywhere else. Run `php artisan laneshift:proxy caddy --write` again.
- `export-config --path=` refuses a directory (it used to `chmod 0600` it) and says when the file cannot be written.
- `contracts:test` fails on an unknown `--op` and when no case runs. `contracts:generate` refuses a validation rule
  the Rust and Go lanes do not know (they panicked on it).
- `make:lane`: `--route` takes letters, digits, `. _ ~ % ! & ( ) + , ; = : @ - /` only; new Go lanes are module
  `laneshift.local/lane-<name>`, so names such as `go` or `log` build (`--force` over an old lane changes its import
  path). It now wires a route whose example is commented out in the config.
- The `install` hello lanes answer 503 during `php artisan down` (file driver; no `except` or secret). Existing lanes
  are not rewritten.
- `models` names an unknown class or a missing table instead of crashing. `suggest` refuses a `--limit` below 1, a
  missing `--file` and a broken `suggest.ignore` regex; `flags --lanes=` refuses unknown lanes; `canary` takes the
  short key `list` prints; `LANESHIFT_HTTPS_HOSTS` may have spaces; `compose` prints the `LANESHIFT_PORT` URL.
- `laneshift:dev` also gives lanes `SERVER_HOST` and `SERVER_PORT`.
- `laneshift:dev` starts every lane the config can send traffic to: a route's lane, a canary lane and the
  `fallback_lane`. A lane used only as a canary target or fallback was not started (`502 laneshift: lane go unavailable`).
- `laneshift:flags set` and `forget` refuse when the cache store is not Redis (they printed success and the lanes never
  saw the flag). `canary`, `fallback` and `cache:forget` already refused; `laneshift:doctor` now warns too.
- `laneshift-proxy` binds its address before it logs `listening on`, and a taken address now names it and says to use
  `-listen` (or `LANESHIFT_LISTEN` under `laneshift:dev`).
- `make:lane` says that a route is already in `config/laneshift.php`, and on which line, instead of asking you to wire
  it by hand.
- The console page's stats link sends the token in a header, and no longer has a URL that a new tab could open
  without it (which answered 401).
- Docs: the Rust Inertia sample sends a full `X-Inertia-Location`, and the `suggest.ignore` example has the regex
  delimiters the command requires.
- Docs: Send work, Jobs/events/cache, Lane files, Sessions, Sanctum, Cache, Models, Storage, Signed URLs and Rate
  limiting say what to have first, show the output of a real run and the errors you can meet. Sanctum lists the
  missing `abilities` middleware alias, and the Lane files have a login route and a PHP job listener.
- Docs: the shadow, canary, fallback, flags and maintenance, benchmark, tracing, response cache, console and streaming
  pages now list what to set first (`CACHE_STORE=redis`, a cacheable PHP route, the PHP middleware), give the steps in
  PHP, Rust and Go, and show real command output and error messages.- Docs: the validation, resources, Inertia, contracts, Livewire and Laravel Rust and Go pages and the Rust API, Go API
  and commands references now have runnable steps with the output of a real run (whole lane programs, routes,
  environment, the errors you get when a step is missed). The Inertia samples use `../../public` as the public folder,
  as seen from `lanes/<name>` where `laneshift:dev` runs a lane.
- Livewire 4's `/livewire-<hash>/js/{component}.js`, `css/{component}.css` and `css/{component}.global.css` routes
  (and `livewire.csp.min.js.map`) are pinned to PHP like the rest of Livewire's routes: exported from your route list,
  built into the proxy, and now in the generated nginx, Apache, Caddy and Traefik rules (which had no Livewire pins).
  With `fallback_lane` set to `rust` or `go` they used to go to the lane and answer `404`. Re-run
  `laneshift:export-config` and `laneshift:proxy`; the `'/livewire*/js/*'` pins you added by hand can go.

### Performance

Figures were measured while the speed work sat on 0.5.0 alone (Mac mini), each against the commit before it. They have
not been re-measured with the fixes above merged in.

- Proxy: route and pin matching no longer allocates (12 allocations a request to 0), the `Server-Timing` header and
  Redis replies are not copied (cache hit of 4 KiB: 38.4 to 12.5 KiB allocated; of 256 KiB: 1669 to 609 KiB).
- Go: PHP serialization without `fmt` (a session payload: 54% faster), no value copy on a cache read, and cheaper
  plain rate limit keys.
- Rust: PHP serialization without a `String` per item (38% faster).
- Go and Rust: `RateLimiter::hit` takes one Redis round trip instead of three (a throttled request on loopback Redis:
  Go 37% faster, Rust 43% faster).
- Request-path benchmarks for the proxy, Go and Rust.

## 0.5.0 - 2026-12-16

- **Breaking, security (Rust):** `authenticate` now takes the request method: `ls.authenticate(&method, &headers)`.
  It accepted the session cookie on any method without a CSRF check. On anything but `GET`, `HEAD` and `OPTIONS` the
  cookie now counts only with a matching `X-CSRF-TOKEN` or `X-XSRF-TOKEN` header; otherwise the bearer token is tried,
  then `Guest`. A `_token` form field is not read, so send the header. `router.web` and `Ctx` are not affected.
- Security (Go): `Disk.ServeHTTP` sends `X-Content-Type-Options: nosniff`, and serves a file with no known extension as
  `application/octet-stream` instead of guessing from its contents.
- Go `VerifyCSRF` reads the request body only when no header or query token matches, so a handler's size limit applies
  first for requests that send `X-CSRF-TOKEN` or `X-XSRF-TOKEN`.
- Rust signs a local disk link over its path and query, as Laravel and Go do; with an absolute disk `url` Go refused
  Rust's links. Rust links already issued for such a disk, and URLs signed over the full URL (Laravel's
  `temporarySignedRoute` default), no longer verify with `verify_signed_url`.
- Upgrading: nothing to re-export on the PHP side (no PHP, config or scaffold changes). Rust lanes run
  `cargo update -p laneshift` and pass the method to `authenticate`; Go lanes `go get` the new module version.

## 0.4.1 - 2026-12-16

- The Rust crate is on crates.io, now with a README, the license file and a link to the repository. No code changes.

## 0.4.0 - 2026-12-16

**Breaking: PHP 8.2 and Laravel 11 are dropped.** Laneshift now requires PHP 8.3+ and Laravel 12 or 13; Go 1.26.12+.

- Security: `#[PinnedToPhp]` now exports a pin (reason `attribute`), so a broader lane rule or the force-lane header
  cannot move the action; the generated nginx, Apache, Caddy and Traefik rules honour it and `laneshift:doctor` warns.
  Re-run `laneshift:export-config` and `laneshift:proxy`.
- Security: Rust and Go `not_in` check every element of lists and objects and match numerically equal strings (`01` is
  `1`); Rust `in` compares strings and takes a list only next to an `array` rule. Go `array|in` accepts an object.
- Security: Rust and Go `exists` / `unique` bind numbers and bools as strings, as Laravel does, so on MySQL and MariaDB
  `0` or `false` no longer match any non-numeric string.
- Rust `exists` / `unique` on Postgres read each value as its column's type, so a string id matches an integer column
  and a number matches a text column.
- Security: Symfony updated in the composer locks (25 advisories); `golang.org/x/crypto` 0.62.0.
- `laneshift:dev` starts the proxy once PHP and the lanes accept connections, or after `dev.wait` seconds (60), naming
  the slow one. The demo's `run.sh` waits the same way.
- CI adds PHP 8.6 with Laravel 13, and Go 1.27.
- Generated models decode on `ls.db()` and on SQLite in Rust and Go, and print dates, decimals, booleans and JSON as
  Eloquent does. Field types changed: regenerate, and select `Model::COLUMNS` through `sqlx::Any`.
- Compose: the `laneshift:install` lanes listen on `HOST`, so the stack gets healthy; the port is published on
  `127.0.0.1`; lanes get `APP_KEY` and `DATABASE_URL`; a Reverb service when installed; the proxy version is pinned.
- `Laneshift\Bridge\RunLaneJob` ships in the package. `laneshift:install` names config keys an old file is missing.
  Rust: `flags().active_for(name, user_id)`.
- Generated nginx, Apache and Caddy rules keep the listen host.
- Docs: safer rate limit and channel auth samples, what a front must do with `X-Forwarded-For`, `go install`.
- Go and Rust Inertia: a failed SSR render logs the status only, not the response body (it can hold user data).
- CI on GitHub Actions: PHP, Go and Rust tests, docs and site builds, and dependency audits.
- Docs: the proxy config widget also generates Apache, and its in-browser Caddy, nginx and Traefik output matches
  `laneshift:proxy` again.
- Docs and site: benchmarks re-run on v0.3.0 (median of 3 runs, busy machine). The proxy speed fix showed no measurable
  difference from v0.2.0 in that setup.

### Added

- Rust and Go lanes read and write Laravel's `file` and `cookie` session stores, and honour `SESSION_ENCRYPT`.
  File sessions need a filesystem shared by PHP and every lane. Re-run `laneshift:export-config`.
- `export-config` writes the cipher, so AES-GCM apps no longer need `APP_CIPHER` set on lanes.
- Inertia on Rust and Go lanes: scroll props, live props, `rescue` on deferred props, `preserveBigIntegers`, the
  previous-url store and server-side rendering through the Node SSR server (Rust: `render_ssr`). Not DevTools.
- `laneshift:middleware` lists the middleware of routes moved to a lane and what covers each (`--fail-on-uncovered` for CI); `laneshift:doctor` warns about uncovered ones.

### Changed

- A lane's Inertia page `url` now has its query sorted and re-encoded, and `Sec-Purpose` / `X-Moz` count as
  prefetch, both as Laravel does. Rust struct literals of `InertiaConfig`, `InertiaRequest`,
  `InertiaResponse` or `Page` need the new fields (use `..Default::default()` or `new()`).

### Security

- **Behaviour change (demo):** outside a local stack (`APP_ENV=local`), the demo asks you to sign in before it uses the
  cache, makes a signed link, encrypts or decrypts, stores a file, presigns S3 with its own keys or broadcasts an
  event, in all three lanes. The docs widgets then use their in-browser copy and offer a sign-in link. The demo
  password is public, so this stops only drive-by use.
- The Go signed-URL check (and the Rust demo) ignore an `X-Forwarded-Host` that Laravel would refuse.

### Fixed

- Apache `https_hosts` now matches a host with a port or other letter case, like Caddy, nginx and Traefik.
- Docs: the Crypt and Hash widget now reaches the Go lane.

## v0.3.0 (2026-12-15)

**Upgrading:** re-run `php artisan laneshift:export-config` (it now writes `app.timezone`) and redeploy the proxy and
lanes together. Rust apps using `throttle` must serve with `into_make_service_with_connect_info::<SocketAddr>()`.
Read the **Behaviour change** lines under Security.

### Added

- `laneshift:proxy apache`, and `scripts/servers.mjs` to run Caddy, nginx, Traefik and Apache in Docker against the demo.

### Fixed

- Generated Caddy, nginx and Traefik configs: client forwarding headers no longer reach lanes, responses carry
  `X-Laneshift-Lane`, Caddy keeps route order, Traefik defines the PHP lane, nginx passes websockets.

### Performance

- The proxy reuses its response copy buffers, and the access log is flushed every 100 ms (and on shutdown, which now
  waits for requests in flight) instead of once per line.
- Docs: widgets load only on the pages that embed them (theme chunk 826 KB to 336 KB), and the playground
  screenshots are 640x400 WebP (5.7 MB to 0.6 MB).
- Shadow replays reuse connections, pin checks skip repeated matches, and two Go validation patterns compile once.

### Security

- Rust: `exists` and `unique` apply their extra where clauses (`exists:projects,id,team_id,5`) instead of dropping them.
- Go: uploads are named from the file's content, never the client's extension. **Behaviour change:** types outside
  png, jpg, gif, webp, pdf, zip and plain text are stored with no extension as `application/octet-stream`, and
  `AllowedExtensions` is checked against the derived extension.
- Go: `Upload.MaxSize` 0 now means 2 MiB. **Behaviour change:** set a negative value for no limit.
- Rust: `web_api` no longer logs a session cookie in on POST/PUT/PATCH/DELETE without a CSRF token.
- Rust: the login is read from the `web` guard's exact session key, not any `login_web_*` key.
- Go: Sanctum accepts only `App\Models\User` tokens by default (`Sanctum.TokenableType`), and only while the user row
  exists and is not soft-deleted. **Behaviour change:** set `TokenableType` and `UsersTable` for another model.
- Rust: Sanctum refuses tokens of soft-deleted users.
- Go and Rust: local temporary URLs are signed with `APP_KEY` as written, as Laravel signs them. URLs the lanes made
  before the upgrade stop verifying.
- Go and Rust: Sanctum timestamps use `app.timezone`, now in the export. Run `php artisan laneshift:export-config`.
- Rust: `throttle` believes `X-Forwarded-For` only from a loopback peer. **Behaviour change:** serve with
  `into_make_service_with_connect_info::<SocketAddr>()`, or all guests share one limit.
- Rust: argon2id parameters read from a stored hash are capped, as in Go.
- Rust: multipart boundaries longer than 70 characters are refused.
- Rust: the helper layer's 500 responses say `Server Error` and log the cause.
- Go: exported client spans drop the query string from `url.full`.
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

## v0.1.0 (2026-12-12)

The first release.

- One route map in `config/laneshift.php` sends Laravel routes to Rust or Go lanes, with `laneshift-proxy` or generated
  Caddy, Nginx and Traefik rules.
- Lanes share sessions, auth, CSRF, cache, locks and queues with Laravel (`redis` and `database` session stores, PHP
  serialization only).
- Shadow requests, canary rollout, fallback lane, feature flags, rate limiting, response cache, console, tracing and
  benchmarks.
- Sanctum tokens, Inertia, Livewire pinned to PHP, model import, typed contracts, signed URLs, Crypt and Hash,
  validation, storage and broadcasting.
- Also had Rails and AdonisJS adapters, removed in 0.2.0.
