# Feature flags and maintenance mode

Take the app down or turn a feature on from PHP, and your Rust and Go routes follow.

::: info At a glance
- **Does:** makes `php artisan down` and your feature flags apply to Rust and Go routes too.
- **Need it when:** you take the app down for work, or roll a feature out to a share of users.
- **Start with:** `php artisan laneshift:flags set new-checkout 25`, see [Feature flags](#feature-flags).
:::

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

Flags need a Redis cache store. For `REDIS_URL` and the export, see [Before you start](/quick-start#before-you-start).

## Check it works

```bash
php artisan down
curl -i http://127.0.0.1:8080/search   # a lane route: 503
php artisan up
```

::: warning Common mistakes
- **A lane flag never turns on** — the flag store is not Redis, or the cache prefix differs. Fix both, then run `export-config`. [Flags](#feature-flags)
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
