# Set up a feature with `laneshift:add`

One command sets up one feature: it writes the config, adds the starter route, tells you what to run to see it work, and tells you how to undo it.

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
| `--lane=<name>` | The lane project under `lanes/` that gets the route. Default: `lanes/rust`, else `lanes/go`. |
| `--route=<path>` | The path for the feature's route (or the page for a Livewire pin). Default: a demo path under `/lane-demo/`, so none of your pages moves. |
| `--force` | Also change an `.env` key that is set to another value, such as `CACHE_STORE=database`. Route entries you edited are never replaced. |

A bad feature name, a bad `--lane` (lowercase letters, digits, `-`, `_`, and a project that exists under `lanes/`) or a bad `--route` stops with a message and changes nothing.

### What it does and does not do

It changes only `config/laneshift.php` (a `routes` or `pins` entry), `.env` (`CACHE_STORE=redis` where a feature needs it) and, for `make-lane`, the files `laneshift:install` writes. After a config change it runs `laneshift:export-config`.

It does not write lane code. The Rust and Go code for a feature is in the tabs of its page, and needs the [Rust crate or Go module](/reference/rust) the starter lanes do not include. For those features the command prints the step and says so. If there is no lane yet, it skips the route and points you to `php artisan laneshift:install`.

## Which feature do I want?

| You want to... | Run | Changes |
|---|---|---|
| Start from nothing: config and starter lanes | `laneshift:add make-lane` | config, `lanes/` |
| Send a path to a Rust or Go lane | `laneshift:add route-map` | one route |
| Keep a login working on a moved route | `laneshift:add sessions` | one route |
| Accept Sanctum API tokens in a lane | `laneshift:add sanctum` | one route |
| Share one rate limit with the lanes | `laneshift:add rate-limit` | one route |
| Stream events or exports from a lane | `laneshift:add streaming` | one route |
| Compare a lane with PHP on real traffic | `laneshift:add shadow` | one route |
| Send 10% of a route to a lane first | `laneshift:add canary` | one route, `.env` |
| Let the proxy cache a public page | `laneshift:add response-cache` | one route, `.env` |
| Share cache, locks and queues | `laneshift:add cache` | `.env` |
| Flip every unlisted route to a lane | `laneshift:add fallback` | `.env` (and prints the flip) |
| Make `artisan down` and flags reach the lanes | `laneshift:add flags-maintenance` | `.env` |
| Keep a Livewire page on PHP | `laneshift:add livewire --route=/dashboard` | one pin |
| Everything else (models, contracts, validation, resources, inertia, signed URLs, storage, tracing, Laravel Rust and Go, dev, proxy, doctor, console, compose, bench) | `laneshift:add <feature>` | nothing: prints the steps |

## Check it works

```bash
php artisan laneshift:add rate-limit --dry-run
```

```text
laneshift:add rate-limit (dry run: nothing written)
Would change:
 + config/laneshift.php: add to routes: ['path' => '/lane-demo/rate-limit/*', 'lane' => 'rust'] (lane: lanes/rust)
 + run `php artisan laneshift:export-config` (writes storage/laneshift/config.json)
Do by hand:
 1. Lane code: copy it from the Rust or Go tab of the docs page (add the laneshift crate or Go module first: Rust API, Go API)
See it working:
 $ php artisan laneshift:routes
 $ php artisan laneshift:dev, then open http://127.0.0.1:8080/lane-demo/rate-limit/x  (the starter lane answers "Hello from Rust! path=/lane-demo/rate-limit/x")
Docs: /docs/features/rate-limit
Undo:
 delete that line from routes in config/laneshift.php, then `php artisan laneshift:export-config`
```

Run it again without `--dry-run`, then `php artisan laneshift:routes`:

```text
+---+-------------------------+---------+------+---------+--------+
| # | path                    | methods | lane | options | source |
+---+-------------------------+---------+------+---------+--------+
| 1 | /lane-demo/rate-limit/* | *       | rust |         | config |
+---+-------------------------+---------+------+---------+--------+
```

The starter lane answers every path it is sent: `Hello from Rust! path=/lane-demo/rate-limit/x` (`Hello from Go! ...` for a Go lane).

## Troubleshooting

- **`No lane project yet ... so no route was added`** — there is no `lanes/rust` or `lanes/go`. Run `php artisan laneshift:install` (or `laneshift:add make-lane`), then the command again.
- **`config/laneshift.php not found`** — same fix. The command edits the published file; it does not create one on its own.
- **`.env has CACHE_STORE=database; it needs CACHE_STORE=redis`** — a new Laravel app ships with `database`. Start Redis and run the command again with `--force`.
- **`config/laneshift.php has no 'routes' => [ line`** — the file was reshaped, so the command prints the entry for you to add by hand.
- **`Route ... is already in config/laneshift.php (line N)`** — nothing to do; the route is there, and the command leaves your version.
