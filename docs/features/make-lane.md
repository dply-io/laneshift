# make:lane and suggest

Find the routes worth moving first, and create a named lane for them.

## Do this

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

## Check it works

For the Rust example:

```bash
curl -s -D - -o /dev/null "http://127.0.0.1:8080/reports/x"
```

The response says `X-Laneshift-Lane: rust`.

## Try it

<LaneScaffoldSuggest/>

:::: details How it matches Laravel

Two commands that answer "where do I start?" and "how do I start?".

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
- The port read from the exported config, and the Redis URL, Redis prefix and cache prefix from the environment (`REDIS_URL`, `REDIS_PREFIX`, `CACHE_PREFIX`, falling back to `APP_NAME`'s default). `PORT`, `HOST` and `LANESHIFT_CONFIG` override.

::: warning Set the environment
`laneshift:export-config` writes the Redis database numbers, not the server or key prefixes. Start the lane with `REDIS_URL` (and `CACHE_PREFIX`, `REDIS_PREFIX` if Laravel sets them) in its environment, or flags and a cache-driver maintenance mode report `no redis url`. `laneshift:dev` passes only `PORT`, `LANESHIFT_CONFIG`, `LANESHIFT_LANE` and `LANESHIFT_DOWN_FILE` on top of the environment it runs in, so export the rest in your shell or `.env`.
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

Rules the command enforces: `kind` is `rust` or `go`; `name` is lowercase letters, digits, `-` or `_`; `--route` is a prefix ending in `/*` (default `/<name>/*`). The command edits `config/laneshift.php` (adds the route, points `dev.lanes.<kind>.cwd` at the new project) only while the file still has the published `'routes' => [` shape and the route text is not already in it, comments included. Otherwise it prints the line to add by hand.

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

Options: `--limit=N` (default 15), `--json` (machine-readable), `--file=` (another shadow report). Skip routes with `'suggest' => ['ignore' => ['^admin/']]` in `config/laneshift.php` (regexes against the path without the leading `/`). Routes already in a lane, framework routes (`_`, `up`, `sanctum`, `livewire`, `storage`...) and `/__laneshift` are never listed.

::: tip
It is a heuristic, not a verdict. Without shadow data every read-only route looks about the same; shadow the top candidates first, run some traffic, then ask again. See the [migration guide](/migration).
:::

::::
