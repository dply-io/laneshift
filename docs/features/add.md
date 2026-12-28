# Set up a feature with `laneshift:add`

One command sets up one feature: it writes the config, adds the starter route, writes the lane code for the features that have it (see [Lane code](#lane-code)), tells you what to run to see it work, and tells you how to undo it.

::: info At a glance
- **Does:** writes the `config/laneshift.php` rule and the `.env` line a feature needs, then prints how to check it and how to undo it.
- **Need it when:** you want a feature from this site working without reading all of its page first.
- **Start with:** `php artisan laneshift:add` (lists the features), then `php artisan laneshift:add <feature> --dry-run`.
:::

## Do this

```bash
php artisan laneshift:add                          # every feature, and whether it is set up here
php artisan laneshift:add rate-limit --dry-run     # print exactly what would change; write nothing
php artisan laneshift:add rate-limit               # do it
```

Every run ends with the same three parts:

- **Changed** (or **Would change** under `--dry-run`): the config line, the `.env` line, the commands it ran.
- **See it working:** real commands and a URL to try.
- **Undo:** how to take every change back.

Running it twice changes nothing the second time. It never replaces a route entry or an `.env` value you already set: it says what it found and leaves it.

| Option | What it does |
|---|---|
| `--dry-run` | Print what would change and write nothing. |
| `--lane=<name>` | The lane project under `lanes/` that gets the route. Default: the project `laneshift:dev` runs (`dev.lanes.<kind>.cwd` in `config/laneshift.php`), Rust first; `rust` or `go` picks that language's. If `dev.lanes` names none and there are several projects, you are asked for `--lane`. The run prints `Lane: lanes/<name> (rust\|go)`. |
| `--route=<path>` | The path for the feature's route (or the page for a Livewire pin). Default: a demo path under `/lane-demo/`, so none of your pages moves. |
| `--force` | Also change an `.env` key that is set to another value, such as `CACHE_STORE=database`, and overwrite a lane file you changed. Route entries you edited are never replaced. |
| `--no-tidy` | Write the Go `require` line but do not run `go mod tidy` (it needs network). |

A bad feature name, a bad `--lane` (lowercase letters, digits, `-`, `_`, and a project that exists under `lanes/`) or a bad `--route` stops with a message and changes nothing. So does a feature with lane code that cannot be written, so no route is left without a handler: a `--route` that is neither a path nor a `/prefix/*`, a path the lane's own file already answers, a feature file that answers another path (`--force` rewrites it and moves the route), or `flags-maintenance` on a lane without the flag reader.

Running a feature a second time for the other language writes that lane's code but leaves the route where it is. The command says which line to change to switch. If another route already points at that language, it also prints the lane's own URL so you can try it meanwhile; if none does, `laneshift:dev` does not start that lane until you switch.

### What it does and does not do

It changes `config/laneshift.php` (a `routes` or `pins` entry), `.env` (`CACHE_STORE=redis` where a feature needs it), for `make-lane` the files `laneshift:install` writes, and, for the features below, the lane project. After a config change it runs `laneshift:export-config`. If there is no lane yet, it skips the route and points you to `php artisan laneshift:install`.

### Lane code

For these features it writes working starter code into the lane (`--lane=`, see the default above), in Rust and in Go:

| Feature | The lane answers | Needs the laneshift crate / module |
|---|---|---|
| `rate-limit` | 5 requests a minute per client address, in Laravel's keys | yes |
| `sessions` | who is logged in, from the session cookie PHP set | yes |
| `cache` | a hit counter and a remembered value in Laravel's cache | yes |
| `signed-urls` | a link signed for ten minutes, and the check of one | yes |
| `validation` | Laravel validation rules on a JSON body, `422` on failure | yes |
| `tracing` | the request id the proxy made, and a JSON log line | yes |
| `streaming` | five server-sent events, 200 ms apart | no (standard library) |
| `flags-maintenance` | whether a flag is on for a user | no (needs a `make:lane` lane: it calls the flag reader there) |

Per feature and lane it does four things, each a file or a line you can see and delete:

- **A feature file**, `lanes/<lane>/feature_<name>.go` or `lanes/<lane>/src/feature_<name>.rs`, small, commented, using only calls from the [Go](/reference/go) or [Rust](/reference/rust) API. It answers the feature's route (`/lane-demo/<name>/*`, or your `--route`). It is yours to edit. It never overwrites a file that is not byte-for-byte what it would write (you changed it, or it came from another `--route`): it says so and leaves it; `--force` overwrites.
- **A registration line** at a marker comment that lanes from `laneshift:make:lane` and `laneshift:install` now contain. Go: `handler = featureRateLimit(mux, handler)` above `// laneshift:features` in `main.go`. Rust: `mod feature_rate_limit;` above `// laneshift:features:mods` and `if feature_rate_limit::serve(&mut stream, &req, &path) { return; }` above `// laneshift:features:calls` in `src/main.rs`. A lane made before this change has no marker: the command still writes the file and prints the lines to add (in a Go lane also the `var handler http.Handler = mux` line and the change to `ListenAndServe` it needs) instead of guessing where they go.
- **The dependency**, for the features marked "yes", at the installed laneshift version (Composer's release, else the crate version shipped with the package), never a `path` or `replace`. Go: `require github.com/dply-io/laneshift/go v<version>` in `go.mod`, then `go mod tidy` in the lane (needs network; `--no-tidy` skips it and prints the command to run, because the lane does not build until then). Rust: whichever of `laneshift_lib = { package = "laneshift", version = "<version>" }`, `serde_json`, `tokio` and `http` the generated file uses and the lane lacks, under `[dependencies]` (the crate is renamed because the starter has its own `mod laneshift;`). A dependency the lane already has is left alone. An empty `go.mod` or `Cargo.toml` is not edited: the command prints what to run.
- **The route** in `config/laneshift.php`, as for any feature.

`--dry-run` prints every file it would write in full and every edit, and writes nothing. To undo, delete the feature file and the one or two registration lines; the command prints each, plus the dependency lines.

The generated routes answer with the reason, not a crash, when `storage/laneshift/config.json` is missing or the lane's environment lacks `APP_KEY` or (for Redis features) `REDIS_URL`: `503`, or `500` for some Redis and database errors. `php artisan laneshift:dev` provides them. When `REDIS_URL` is not set, it builds one for the lanes from Laravel's `default` Redis connection (`REDIS_HOST`, `REDIS_PORT`, `REDIS_PASSWORD`, `REDIS_DB`; a unix socket is not converted). It does not set `DATABASE_URL`, which a lane needs to read a `database` session. Features that call the Laravel Rust or Go apps or need their own app code are not generated: `sanctum`, `inertia`, `resources`, `laravel-frameworks`, `contracts`, `models`, `storage`. They still print the steps. `sanctum` needs `php artisan install:api` and a users table, `inertia` and `resources` need your own pages and models, `laravel-frameworks` is a whole app, and the rest are generated by their own commands, so a canned starter file would not be correct for your app.

`php artisan down` reaches the feature routes too: they answer `503` in lanes from `laneshift:install` and `laneshift:make:lane`. A lane written by an earlier laneshift version may still answer them while the app is down (the `laneshift:install` starters checked the down file only on their catch-all route).

## Which feature do I want?

| You want to... | Run | Changes |
|---|---|---|
| Start from nothing: config and starter lanes | `laneshift:add make-lane` | config, `lanes/` |
| Send a path to a Rust or Go lane | `laneshift:add route-map` | one route |
| Keep a login working on a moved route | `laneshift:add sessions` | one route, lane code |
| Accept Sanctum API tokens in a lane | `laneshift:add sanctum` | one route |
| Share one rate limit with the lanes | `laneshift:add rate-limit` | one route, lane code, `.env` |
| Stream events or exports from a lane | `laneshift:add streaming` | one route, lane code |
| Compare a lane with PHP on real traffic | `laneshift:add shadow` | one route |
| Send 10% of a route to a lane first | `laneshift:add canary` | one route, `.env` |
| Let the proxy cache a public page | `laneshift:add response-cache` | one route, `.env` |
| Share cache, locks and queues | `laneshift:add cache` | one route, lane code, `.env` |
| Check a request with Laravel rules | `laneshift:add validation` | one route, lane code |
| Make and check signed links | `laneshift:add signed-urls` | one route, lane code |
| Follow one request id through the lanes | `laneshift:add tracing` | one route, lane code |
| Find the PHP code a moved route [no longer needs](/features/retire) | `laneshift:add retire` | nothing: prints the steps |
| Flip every unlisted route to a lane | `laneshift:add fallback` | `.env` (and prints the flip) |
| Make `artisan down` and flags reach the lanes | `laneshift:add flags-maintenance` | one route, lane code, `.env` |
| Keep a Livewire page on PHP | `laneshift:add livewire --route=/dashboard` | one pin |
| Everything else (models, contracts, resources, inertia, storage, Laravel Rust and Go, dev, proxy, doctor, console, compose, bench) | `laneshift:add <feature>` | nothing: prints the steps |

## Check it works

```bash
php artisan laneshift:add rate-limit --dry-run
```

```text
# --- lanes/reports/src/feature_rate_limit.rs
//! Written by `php artisan laneshift:add rate-limit`. Yours to edit.
... (the whole file, 61 lines)
Lane: lanes/reports (rust)

laneshift:add rate-limit  (dry run: nothing written)
Would change:
  + lanes/reports/src/feature_rate_limit.rs: new file (61 lines)
  + lanes/reports/src/main.rs: add `mod feature_rate_limit;` above the `// laneshift:features:mods` line
  + lanes/reports/src/main.rs: add `if feature_rate_limit::serve(&mut stream, &req, &path) { return; }` above the `// laneshift:features:calls` line
  + lanes/reports/Cargo.toml: add under [dependencies]: laneshift_lib; tokio
  ! Route /lane-demo/rate-limit/* is already in config/laneshift.php (line 14); left as it is.
  ! The lane needs storage/laneshift/config.json (php artisan laneshift:export-config) and APP_KEY and REDIS_URL in its environment; laneshift:dev provides all of them. Started by hand, it needs them from you.
  ! .env has CACHE_STORE=database; it needs CACHE_STORE=redis. Left as it is (--force changes it).
See it working:
  $ php artisan laneshift:dev
  $ for i in 1 2 3 4 5 6; do curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8080/lane-demo/rate-limit/x; done   (five 200, then 429)
Docs: /docs/features/rate-limit
Undo:
  delete lanes/reports/src/feature_rate_limit.rs
  delete the `mod feature_rate_limit;` line from lanes/reports/src/main.rs
  delete the `if feature_rate_limit::serve(&mut stream, &req, &path) { return; }` line from lanes/reports/src/main.rs
  delete laneshift_lib, tokio from [dependencies] in lanes/reports/Cargo.toml (keep any your other files use)
```

(Shown for a Rust lane made with `laneshift:make:lane rust reports`, the route already in `config/laneshift.php`; the file's full text is elided, and the route and `.env` lines depend on your project.) Run it again without `--dry-run`, and a third time: the third run prints `Nothing changed.`

Every feature in the Lane code table is built (`cargo check`, `go vet`, `go build`) in Go and Rust lanes from both `laneshift:install` and `laneshift:make:lane`, except `flags-maintenance` in `install` lanes, which the command refuses. Each feature's page says what a running lane answered.

After the real run, `php artisan laneshift:routes` lists the route:

```text
+---+-------------------------+---------+------+---------+--------+
| # | path                    | methods | lane | options | source |
+---+-------------------------+---------+------+---------+--------+
| 1 | /lane-demo/rate-limit/* | *       | rust |         | config |
+---+-------------------------+---------+------+---------+--------+
```

For a feature without lane code, the starter lane answers every path it is sent: `Hello from Rust! path=/lane-demo/rate-limit/x` (`Hello from Go! ...` for a Go lane).

## Troubleshooting

- **`No lane project yet ... so no route was added`** — there is no `lanes/rust` or `lanes/go`. Run `php artisan laneshift:install` (or `laneshift:add make-lane`), then the command again.
- **`config/laneshift.php not found`** — same fix. The command edits the published file; it does not create one on its own.
- **`.env has CACHE_STORE=database; it needs CACHE_STORE=redis`** — a new Laravel app ships with `database`. Start Redis and run the command again with `--force`.
- **`config/laneshift.php has no 'routes' => [ line`** — the file was reshaped, so the command prints the entry for you to add by hand.
- **`Route ... is already in config/laneshift.php (line N)`** — nothing to do; the route is there, and the command leaves your version.
