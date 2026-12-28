# Feature flags and maintenance mode

Take the app down or turn a feature on from PHP, and your Rust and Go routes follow.

::: info At a glance
- **Does:** makes `php artisan down` and your feature flags apply to Rust and Go routes too.
- **Need it when:** you take the app down for work, or roll a feature out to a share of users.
- **Start with:** `php artisan laneshift:flags set new-checkout 25`, see [Feature flags](#feature-flags).
:::

## Set it up in 5 minutes

1. Preview, which writes nothing: `php artisan laneshift:add flags-maintenance --dry-run`. Flags live in the cache, so it needs `CACHE_STORE=redis`. A new Laravel app has `CACHE_STORE=database`, and the command never changes a value you set, so it says `.env has CACHE_STORE=database; it needs CACHE_STORE=redis. Left as it is (--force changes it).`
2. Apply it: `php artisan laneshift:add flags-maintenance --force` changes that line to `CACHE_STORE=redis` (Redis must be running). With no `CACHE_STORE` in `.env` it adds the line without `--force`.
3. The same run adds the route `/lane-demo/flags-maintenance/*` and writes `lanes/<lane>/feature_flags_maintenance.go` or `lanes/<lane>/src/feature_flags_maintenance.rs`, registered at the lane's `// laneshift:features` marker (see [`laneshift:add`](/features/add#lane-code)). It adds no dependency: it calls the flag reader already in a `laneshift:make:lane` lane (`laneshift.go` / `src/laneshift.rs`). The lanes `laneshift:install` writes have no flag reader, so there the command writes nothing and says to use `make:lane`. The route answers `?flag=<name>&user=<id>`.
4. Set a flag: `php artisan laneshift:flags set new-checkout on`. The starter lanes read the flag `example` by default.
5. Check it: `php artisan laneshift:flags list` prints `No flags set.` until you set one. `curl -s "http://127.0.0.1:8080/lane-demo/flags-maintenance/x?flag=new-checkout&user=42"` answered `"enabled":false` on a generated Go and a generated Rust lane while the flag was unset, and `"enabled":true` on both after `flags set new-checkout on`. During `php artisan down --retry=60` both answered `503` with `Retry-After: 60`. (The route goes to one lane; the other was asked on its own port.) [Check it works](#check-it-works) shows what a flag and `php artisan down` do on a lane.
6. Undo: set `CACHE_STORE=database` in `.env` again, `php artisan laneshift:flags forget new-checkout`, delete the lane file, the registration line and the route line the command printed.

## Do this

::: code-group
```php [PHP]
// in your terminal:
//   php artisan down --retry=60          (php artisan up to bring it back)
//   php artisan laneshift:flags set new-checkout 25

// or in code
app(\Laneshift\Flags::class)->enabled('new-checkout', user: $request->user()?->id);
```
```rust [Rust]
// in a `make:lane` project: `artisan down` already works, and flags are one call ("" = guest)
let on = laneshift::flag_enabled(&cfg, "new-checkout", "42").unwrap_or(false);
```
```go [Go]
m := &laneshift.Maintenance{File: "/var/www/app/storage/framework/down"}
handler := m.Middleware(mux)

features := laneshift.NewFeatures(cache, "go")
on := features.Enabled(r.Context(), "new-checkout", laneshift.Who{UserID: "42"})
```
:::

Flags need a Redis cache store: set `CACHE_STORE=redis` in `.env` (the Laravel default is `database`). For `REDIS_URL` and the export, see [Before you start](/quick-start#before-you-start).

Steps for flags:

1. `CACHE_STORE=redis`, and start the lanes with the same Redis and `APP_KEY` as Laravel (`php artisan laneshift:dev` does: it passes your `REDIS_URL`, or gives the lanes one built from `REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD` and `REDIS_DB`).
2. Set the flag: `php artisan laneshift:flags set new-checkout 25`. `25` means 25% of users, `on` means everyone, `off` means nobody. `--users=1,2` always includes those users and `--lanes=rust,go` limits the flag to those lanes.
3. Ask for it where you branch, with the code above. A guest (no user id) is only ever on when the flag is at 100%.

Steps for maintenance: there is nothing to set up. `php artisan down` writes `storage/framework/down` and the lanes read that file. `laneshift:dev` tells every lane where it is; when you start a lane yourself, set `LANESHIFT_DOWN_FILE=/path/to/storage/framework/down`.

## Check it works

**Flags.**

```bash
php artisan laneshift:flags set new-checkout 25 --users=1,2 --lanes=rust,go
php artisan laneshift:flags list
```

```text
set new-checkout 25
+--------------+-------+---------+-------+---------+
| flag         | state | rollout | users | lanes   |
+--------------+-------+---------+-------+---------+
| new-checkout | on    | 25%     | 1,2   | rust,go |
+--------------+-------+---------+-------+---------+
```

Then ask a lane. With `set new-checkout on` (no percentage), a Rust route that returns `{"guest": active("new-checkout"), "user42": active_for("new-checkout", 42)}` answers:

```text
{"lane":"rust","guest":true,"user42":true}
```

and with the `25` flag above the same route answers `{"lane":"rust","guest":false,"user42":false}`: user 42 falls outside the 25% bucket, and a guest is off below 100%. PHP agrees: `Flags::enabled('new-checkout', user: 42)` is `true` once the flag is `on`.

**Maintenance.**

```bash
php artisan down --retry=60
curl -si http://127.0.0.1:8080/reports/x | grep -iE '^(HTTP|retry-after|service)'   # a lane route
php artisan up
```

```text
HTTP/1.1 503 Service Unavailable
Retry-After: 60
Service Unavailable
```

The same `503` and `Retry-After` come from a PHP route. `php artisan up` brings the lane routes back at once. The proxy's own `/__laneshift/health` stays up while the app is down.

::: warning Common mistakes
- **`laneshift flags need the Redis cache store`** — `laneshift:flags set` and `forget` refuse when `CACHE_STORE` is `file` or `database`, because the lanes would never see the flag. Set `CACHE_STORE=redis`. `laneshift:doctor` warns about it too.
- **A lane flag never turns on** — the cache prefix differs between PHP and the lane. Fix it, then run `export-config`. [Flags](#feature-flags)
- **`Unknown lane ruby; use php, rust, go.`** — `--lanes=` takes `php` or a lane named in `config/laneshift.php`.
- **`Usage: set <name> [on|off|0-100] …`** — the value is `on`, `off` or a number from 0 to 100, not `150` or `maybe`.
- **`php artisan down` and a lane route still answers `200`** — the lane cannot see the down file. Start it with `LANESHIFT_DOWN_FILE` pointing at `storage/framework/down` (or let `laneshift:dev` do it), or use `APP_MAINTENANCE_DRIVER=cache` with a Redis cache.
- **A guest never gets a percentage flag** — percentages need a user id; a guest is only on at 100%.
:::

## Try it

Roll a flag out to some users and put the app in maintenance.

<TryIt>

<FlagsMaintenance/>

</TryIt>

:::: details How it matches Laravel

Two pieces of state that Laravel owns and every lane honours.

### Maintenance mode

`php artisan down` already decides when the app is down. Lanes read the same state, so a Rust or Go route is down exactly when PHP is.

| Source | Where |
|---|---|
| File driver | `storage/framework/down` (JSON written by `php artisan down`). |
| Cache driver | key `<cache_prefix>illuminate:foundation:down`, PHP-serialized (`APP_MAINTENANCE_DRIVER=cache`). |

Lanes answer the way `PreventRequestsDuringMaintenance` does:

1. `except` paths (and any you configure) pass. They are matched against the canonical path only, `*` matches anything.
2. `/<secret>` sets the `laravel_maintenance` cookie (12 hours) and redirects to `/`; a valid cookie passes.
3. Otherwise: `redirect`, the pre-rendered `template`, or `503` with `Retry-After` and `Refresh` from `--retry` and `--refresh`.
4. An unreadable payload **fails closed** (503). The Rust `decide`, the Go middleware and the scaffolded lanes always let `/__laneshift/health` through, with no `Except` entry needed; the Rust and scaffolded answers carry `"maintenance": true|false`.

While the app is down the proxy neither serves nor stores response cache entries. It looks for
`storage/framework/down` beside the exported config (`LANESHIFT_DOWN_FILE` overrides it) and for the cache-driver key.

Lane queue workers take no jobs while the app is down, as `queue:work` does, and stop for `queue:pause`. To work
anyway (`--force`), set `queue.Force = true` in Go or call `.force()` on the Rust queue.

### Maintenance in your own server

The reference implementation of the rules is `Laneshift\Maintenance::decide()`. `php artisan down` also takes `--refresh=15` and `--secret=letmein`.

```rust
use axum::{middleware, routing::get, Router};
use laneshift::Laneshift;

// Down only for the routes it wraps; leave health, status pages and your lab outside.
fn guarded(ls: Laneshift) -> Router {
    Router::new()
        .route("/search", get(|| async { "results" }))
        .layer(middleware::from_fn_with_state(ls, laneshift::axum_support::maintenance_layer))
}
```

```go
import (
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

func guarded(cache *laneshift.Cache, mux *http.ServeMux) http.Handler {
	m := &laneshift.Maintenance{
		File:   "/var/www/app/storage/framework/down", // empty disables the file driver
		Cache:  cache,                                  // nil disables the cache driver
		Except: []string{"/status*"},                    // health always passes; plus whatever the payload's `except` lists
	}
	return m.Middleware(mux)
}
```

Rust config (`config.json`): `"maintenance": {"driver": "file", "file": "/abs/storage/framework/down"}` or `"driver": "cache"`; `LANESHIFT_DOWN_FILE` overrides the file path. The hello lanes from `laneshift:install` check only the down file (no `except`, secret or cache driver). The `secret` bypass is **off by default in the Rust crate** (`"bypass": true` turns it on); the Go middleware has it always on. The Rust 503 body is JSON `{"message":"Service Unavailable"}` for `Accept: ...json`. Scaffolded lanes read the down file (`LANESHIFT_DOWN_FILE`) and, with `APP_MAINTENANCE_DRIVER=cache`, the cache key; they have no secret bypass. `laneshift:export-config` rewrites `config.json`, so a `maintenance` block you add by hand is lost on the next export; `LANESHIFT_DOWN_FILE` is not.

### Feature flags

One flag, one cache entry that PHP and the lanes all read and write:

```
<cache_prefix>laneshift:feature:<name>   stored forever, PHP-serialized
['enabled' => bool, 'percentage' => 0..100, 'users' => string[], 'lanes' => string[]]
```

A bare boolean is shorthand for `enabled` at 100%. A missing flag is off. Evaluation, in order:

| Rule | Result |
|---|---|
| not `enabled` | off |
| user id is in `users` | on |
| `lanes` is not empty and the current lane is not in it | off |
| `percentage >= 100` | on |
| `percentage <= 0`, or a guest | off |
| otherwise | on when `crc32("<name>:<user id>") % 100 < percentage` |

The bucket is the same expression in PHP, Go and Rust, so a user lands on the same side in every lane.

```bash
php artisan laneshift:flags set new-checkout 25 --users=1,2 --lanes=rust,go
php artisan laneshift:flags list
php artisan laneshift:flags forget new-checkout
```

`value` is `on`, `off` or a percentage. Flags live in the Laravel cache store named by `laneshift.flags.store` (default store when unset); it **must be Redis** for lanes to see them.

### Flags in code

```php
use Laneshift\Flags;

$flags = app(Flags::class);
$flags->set('new-checkout', ['percentage' => 25, 'users' => ['1', '2'], 'lanes' => ['rust', 'go']]);

if ($flags->enabled('new-checkout', user: $request->user()?->id)) { /* ... */ }   // lane defaults to 'php'
```

```go
import (
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

func checkout(cache *laneshift.Cache) http.Handler {
	features := laneshift.NewFeatures(cache, "go")
	who := func(r *http.Request) laneshift.Who {
		if s := laneshift.FromContext(r.Context()); s != nil && s.Authenticated() {
			return laneshift.Who{UserID: s.UserID}
		}
		return laneshift.Who{}
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		on := features.Enabled(r.Context(), "new-checkout", who(r)) // errors read as off
		w.Write([]byte(map[bool]string{true: "new", false: "old"}[on]))
	})
	return features.Require("new-checkout", who)(next) // 404 while the flag is off for this caller
}
```

With the Rust crate (not a `make:lane` project, which has `laneshift::flag_enabled`):

```rust
let on = ls.flags()?.active("new-checkout").await?;             // as a guest
let on = ls.flags()?.active_for("new-checkout", 42).await?;     // as user 42
```

::: warning Other gotchas
- The cache prefix must match. Lanes read `<redis connection prefix><cache.prefix>laneshift:feature:<name>`; see the prefix note in [rate limiting](/features/rate-limit#at-the-edge-in-the-proxy).
- Guests are only ever on at 100%. Percentage rollouts need a user id.
- `laneshift:flags` keeps an index of names in the cache so it can list them (`laneshift:feature-index`); lanes never read it. Flags written by hand are valid but do not show in `list`.
- Go's `Require` answers `404` on purpose, so an unreleased route looks like it does not exist. Laravel and the Rust crate have no flag gate to match; in Rust, call `flag_enabled` and return what you like.
:::

::::
