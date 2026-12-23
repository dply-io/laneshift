# New lanes: scaffold and suggest

Get a starter Rust and Go server inside your app, find the routes worth moving first, and create a named lane for them.

::: info At a glance
- **Does:** adds starter Rust and Go servers, suggests which routes to move first, and makes a named lane.
- **Need it when:** you have no lanes yet, or want a new lane for a few routes.
- **Start with:** `php artisan laneshift:install`, see [Starter lanes](#starter-lanes).
:::

## Set it up in 5 minutes

1. Preview, which writes nothing: `php artisan laneshift:add make-lane --dry-run`. It prints ``run `php artisan laneshift:install` (it skips files that already exist)``.
2. Apply it: `php artisan laneshift:add make-lane`. It runs `laneshift:install`, which writes `config/laneshift.php`, `lanes/rust/Cargo.toml`, `lanes/rust/src/main.rs`, `lanes/go/go.mod` and `lanes/go/main.go`, each printed as `wrote <path>`. If they are already there it says `config/laneshift.php and the starter lanes are already here; nothing to install.`
3. Check it: `ls lanes config/laneshift.php` lists `go`, `rust` and the config. Then name a lane for a few routes with `php artisan laneshift:make:lane go reports --dry-run`.
4. Undo: delete `config/laneshift.php` and `lanes/rust`, `lanes/go` (only if you have not edited them).

## Do this

### Starter lanes

<ArtHero icon="scaffold" hero="scaffolding" />

::: code-group
```bash [PHP]
# in your terminal
php artisan laneshift:install
```
```bash [Rust]
cd lanes/rust && cargo run
```
```bash [Go]
cd lanes/go && go run .
```
:::

::::: details Other options

### Pick routes and make a named lane

`suggest` ranks the PHP routes; `make:lane` creates a lane with health, maintenance mode and a feature flag wired.

::: code-group
```bash [PHP]
# which PHP routes to move first
php artisan laneshift:suggest --limit=5
```
```bash [Rust]
php artisan laneshift:make:lane rust reports --route='/reports/*'
php artisan laneshift:export-config && php artisan laneshift:dev
```
```bash [Go]
php artisan laneshift:make:lane go export --route='/export/*'
php artisan laneshift:export-config && php artisan laneshift:dev
```
:::

:::::

## Check it works

The starter lanes:

```bash
curl http://127.0.0.1:7001/   # Hello from Rust! path=/
curl http://127.0.0.1:7002/   # Hello from Go! path=/
```

A named lane, for the Rust example:

```bash
curl -s -D - -o /dev/null "http://127.0.0.1:8080/reports/x"
```

The response says `X-Laneshift-Lane: rust`.

::: warning Common mistakes
- **Flags or maintenance report `no redis url`** — set `REDIS_URL` in the lane's environment. [Before you start](/quick-start#before-you-start)
- **A new lane has no tracing** — the scaffolds do not include it. Add the layer or middleware. [Tracing](/features/tracing)
:::

## Try it

Preview the `make:lane` files and rank which routes to move first.

<TryIt>

<LaneScaffoldSuggest/>

</TryIt>

:::: details How it matches Laravel

`php artisan laneshift:install` creates a runnable starting point for each lane.

```bash
php artisan laneshift:install            # config + both lanes
```

It produces:

```
config/laneshift.php
lanes/rust/   Cargo.toml, src/main.rs      (std-only hello-world server on $PORT, default 7001)
lanes/go/     go.mod, main.go              (net/http hello-world server on $PORT, default 7002)
storage/laneshift/                         (empty; run laneshift:export-config to fill it)
```

These are deliberately dependency-free. Add a route, then move to the helper libraries when the handler needs shared state. `laneshift:make:lane` (below) starts a lane with more already wired.

### Next step: share the user's session

Once a handler needs the Laravel session, depend on the `laneshift` crate (with `axum`) or the Go module.

::: code-group
```rust [Rust]
use axum::{extract::State, http::HeaderMap, Json};
use laneshift::{Laneshift, Session};
use serde_json::json;

// handler: read the Laravel session, respond as JSON
async fn whoami(State(ls): State<Laneshift>, headers: HeaderMap) -> Json<serde_json::Value> {
    let user_id = Session::load(&ls, &headers).await.ok().and_then(|s| s.user_id);
    Json(json!({ "user_id": user_id }))
}
```
```go [Go]
import (
	"encoding/json"
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

// once, in main: sessions, _ := laneshift.NewSessionManager(cfg, rdb, nil); handler := sessions.Middleware(mux)
func whoami(w http.ResponseWriter, r *http.Request) {
	s := laneshift.FromContext(r.Context())
	if s == nil || !s.Authenticated() {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"user_id": s.UserID})
}
```
```php [PHP]
// nothing to write: PHP keeps serving unclaimed routes.
// Declare the route in config/laneshift.php, then re-export.
```
:::

### `laneshift:make:lane`

```bash
php artisan laneshift:make:lane rust reports --route='/reports/*'
php artisan laneshift:make:lane go export --route='/export/*'
```

Scaffolds a runnable project at `lanes/<name>/`. Output from a real run:

```
wrote lanes/reports/Cargo.toml
wrote lanes/reports/src/main.rs
wrote lanes/reports/src/laneshift.rs
wired config/laneshift.php: ['path' => '/reports/*', 'lane' => 'rust'], dev.lanes.rust.cwd -> lanes/reports
Models: none found; run `php artisan laneshift:models` later (it writes config laneshift.models.rust)
Next: `php artisan laneshift:export-config && php artisan laneshift:dev`, then GET /reports/x and /__laneshift/health
```

| Kind | Files |
|---|---|
| `rust` | `Cargo.toml`, `src/main.rs`, `src/laneshift.rs`, and `src/models.rs` when models are found |
| `go` | `go.mod`, `main.go`, `laneshift.go`, `models/models.go` |

What you get:

- `GET /__laneshift/health` answering `{"ok":true,"lane":"rust","maintenance":false}`.
- [Maintenance mode](/features/flags-maintenance) honoured on every other path, 503 while `php artisan down` is active (under `laneshift:dev` and Docker compose; elsewhere set `LANESHIFT_DOWN_FILE`).
- A [shared feature flag](/features/flags-maintenance) example (`example`, with `?user=` standing in for your session user) on the `--route` prefix.
- Your Eloquent models as structs (the same output as [`laneshift:models`](/features/models)). Models whose table is not migrated yet are skipped.
- The port, Redis prefix and cache prefix read from the exported config, and the Redis URL from the environment (`REDIS_URL`). `REDIS_PREFIX`, `CACHE_PREFIX`, `PORT`, `HOST` and `LANESHIFT_CONFIG` override.

::: warning Set the environment
Without `REDIS_URL` in the lane's environment, flags and a cache-driver maintenance mode report `no redis url`. See [Before you start](/quick-start#before-you-start).
:::

::: code-group
```rust [Rust]
// lanes/reports/src/main.rs (generated, abridged)
let cfg = laneshift::Config::load();
let addr = cfg.listen_addr();
let listener = TcpListener::bind(&addr).expect("bind");
```
```go [Go]
// lanes/export/main.go (generated, abridged)
cfg := loadConfig()
mux := http.NewServeMux()
mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) { /* ... */ })
http.ListenAndServe(listenAddr(cfg), maintenance(cfg, mux))
```
```php [PHP]
// config/laneshift.php: added for you when the file still has the published shape
['path' => '/reports/*', 'lane' => 'rust'],
```
:::

The scaffolds depend only on the standard library (and `serde_json` for Rust), with a hand-rolled HTTP loop. They are a starting point: when you need sessions, queues or an async server, switch to the `laneshift` crate (with `axum`) or the Go module and keep the same routes. Existing files are skipped unless `--force`.

The name is only the directory. The app still has one `rust` and one `go` lane, so `make:lane rust reports` makes `laneshift:dev` (and `laneshift:compose`) run `lanes/reports` **instead of** the starter in `lanes/rust`; the starter stays on disk, unused. To go back, set `dev.lanes.rust.cwd` to `base_path('lanes/rust')`. Output when the route is already in the config (nothing is wrong: it was not added a second time), from a real run:

```
wrote lanes/export/go.mod
wrote lanes/export/main.go
wrote lanes/export/laneshift.go
wrote lanes/export/models/models.go
Route /export/* is already in config/laneshift.php (line 31), so nothing was added to routes. Make sure dev.lanes.go.cwd is base_path('lanes/export') so laneshift:dev runs this project.
Models: 1 model(s) written
Next: `php artisan laneshift:export-config && php artisan laneshift:dev`, then GET /export/x and /__laneshift/health
```

Errors it prints (and the command exits 1):

```
kind must be rust or go
name must be lowercase letters, digits, - or _
--route must look like /reports/* (a path prefix ending in /*, without quotes, spaces, \, $ or braces)
```

Rules the command enforces: `kind` is `rust` or `go`; `name` is lowercase letters, digits, `-` or `_`; `--route` is a prefix ending in `/*` (default `/<name>/*`), without quotes, spaces, backslashes, `$` or braces. The command edits `config/laneshift.php` (adds the route, points `dev.lanes.<kind>.cwd` at the new project) only while the file still has the published `'routes' => [` shape and no uncommented line already has the route. If the route is already there, it says so and where (nothing to do except check `dev.lanes.<kind>.cwd`). If the file was reshaped, it prints the line to add by hand.

**Markers for `laneshift:add`.** The lanes from `laneshift:make:lane` and `laneshift:install` contain one comment line `laneshift:add` writes registrations above: `// laneshift:features` in `main.go`; `// laneshift:features:mods` and `// laneshift:features:calls` in `src/main.rs`. They change nothing until a feature is added (`php artisan laneshift:add rate-limit --lane=<name>`, see [Lane code](/features/add#lane-code)). Go lanes keep the handler in a `handler` variable that `ListenAndServe` serves, so a feature can wrap it. A lane made before the markers existed is still supported: the command writes the feature file and prints the line to add.

### `laneshift:suggest`

```bash
php artisan laneshift:suggest --limit=5
```

```
+-------+------+-------+-------------------+-------------------------+
| score | safe | value | route             | why                     |
+-------+------+-------+-------------------+-------------------------+
| 42    | 70   | 0     | GET /             | read-only, session/csrf |
| 42    | 70   | 0     | GET /cart         | read-only, session/csrf |
| 42    | 70   | 0     | GET /shop         | read-only, session/csrf |
+-------+------+-------+-------------------+-------------------------+
Next: add a route to config/laneshift.php with `shadow => true`, then re-run after traffic.
```

It reads `route:list --json` and the [shadow report](/features/shadow) and ranks the routes still served by PHP:

| Score | Meaning |
|---|---|
| `safe` (0 to 100) | Starts at 50. Read-only +25, writes -40, needs auth -10, session or CSRF middleware -5 (stateless +10), a shadow diff -30. |
| `value` (0 to 100) | From shadowed traffic: PHP p95 latency and request count. With no data, a name hint (`search`, `export`, `report`, `feed`, `csv`, `api/`...) gives 30. |
| `score` | `0.6 * safe + 0.4 * value`. |

Options: `--limit=N` (default 15), `--json` (machine-readable), `--file=` (another shadow report). Skip routes with `'suggest' => ['ignore' => ['#^admin/#']]` in `config/laneshift.php` (PHP regexes, with delimiters, against the path without the leading `/`). Routes already in a lane, framework routes (`_`, `up`, `sanctum`, `livewire`, `storage`...) and `/__laneshift` are never listed.

::: tip
It is a heuristic, not a verdict. Without shadow data every read-only route looks about the same; shadow the top candidates first, run some traffic, then ask again. See [Move a route](/move-a-route).
:::

::::
