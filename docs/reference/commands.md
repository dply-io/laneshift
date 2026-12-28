# Command reference

<ArtHero section />

## Artisan

Verified against `php artisan list laneshift` and each command's `--help`.

| Command | Purpose | Page |
|---|---|---|
| `laneshift:install` | Publish `config/laneshift.php` and scaffold `lanes/rust` and `lanes/go`. | [Scaffolding](/features/make-lane) |
| `laneshift:add` | Set up one feature: its config, `.env` line, starter route and (for eight features) the Rust and Go lane code, then how to check it and undo it. No argument lists the features. | [Set up a feature](/features/add) |
| `laneshift:export-config` | Write `storage/laneshift/config.json`: the route map, plus the session settings and Redis database numbers the lanes need. | [Route map](/features/route-map) |
| `laneshift:dev` | Run `artisan serve`, the lane services and the proxy with one multiplexed log. | [below](#laneshift-dev) |
| `laneshift:routes` | Show the merged route map and where each rule comes from. | [Route map](/features/route-map) |
| `laneshift:proxy` | Generate Caddy, Nginx, Traefik or Apache rules from the route map. | [Proxy rules](/features/proxy) |
| `laneshift:models` | Generate Rust and Go structs from Eloquent models and the schema. | [Model import](/features/models) |
| `laneshift:shadow:report` | Summarize the shadow JSONL report. | [Shadow](/features/shadow#shadow-requests) |
| `laneshift:doctor` | Run checks; non-zero exit on failure. | [Doctor](/features/doctor) |
| `laneshift:middleware` | List the middleware of every moved route and mark what covers it on a lane. | [Move a route](/move-a-route#check-middleware) |
| `laneshift:retire` | List the PHP code moved routes no longer need, and what is not safe to delete (read-only). | [Retire PHP code](/features/retire) |
| `laneshift:make:lane` | Scaffold a Rust or Go lane project at `lanes/<name>`. | [make:lane](/features/make-lane) |
| `laneshift:suggest` | Rank routes by how safe and valuable they are to move. | [suggest](/features/make-lane#laneshift-suggest) |
| `laneshift:compose` | Write `docker-compose.laneshift.yml` and Dockerfiles. | [Compose](/features/compose) |
| `laneshift:flags` | List, set or forget shared feature flags. | [Flags](/features/flags-maintenance#feature-flags) |
| `laneshift:fallback` | Show or set the lane that serves every unmatched request (live, Redis override). | [Fallback](/features/shadow#fallback-lane) |
| `laneshift:canary` | Show or change the live canary of a route. | [Canary](/features/shadow#canary-rollout) |
| `laneshift:cache:forget` | Drop cached responses. | [Response cache](/features/response-cache) |
| `laneshift:top` | Terminal table of the proxy's `/__laneshift/stats`. | |
| `laneshift:contracts:generate` | Generate OpenAPI, Rust, Go and PHP request classes from the `#[Contract]` classes. | [Contracts](/features/contracts) |
| `laneshift:contracts:diff` | Report breaking changes between two schema versions; exit 1 when there are any. | [Contracts](/features/contracts) |
| `laneshift:contracts:test` | Run each contract's fixtures against PHP and every lane through the proxy. | [Contracts](/features/contracts) |

Arguments and options:

| Command | Arguments | Options |
|---|---|---|
| `laneshift:install` | | `--force` overwrite existing files |
| `laneshift:add` | `feature` (omit to list them) | `--lane=` project under `lanes/`; `--route=` path for the route or pin; `--force` change an `.env` key set to another value and overwrite a lane file you changed; `--no-tidy` skip `go mod tidy`; `--dry-run` print the change, write nothing |
| `laneshift:export-config` | | `--path=` output file (default `storage/laneshift/config.json`) |
| `laneshift:dev` | | `--no-serve` skip `artisan serve`; `--no-proxy` skip the proxy |
| `laneshift:routes` | | `--json` |
| `laneshift:proxy` | `target` = `caddy` (default), `nginx`, `traefik` or `apache` | `--write` save under `storage/laneshift/proxy/` instead of printing |
| `laneshift:models` | | `--model=*` full model class name (repeatable) instead of scanning `models.paths`; `--stdout` print instead of writing |
| `laneshift:shadow:report` | | `--file=` report file; `--json`; `--fail-on-diff` exit 1 on any diff |
| `laneshift:doctor` | | none |
| `laneshift:middleware` | | `--fail-on-uncovered` exit 1 if a moved route has middleware nothing covers |
| `laneshift:retire` | | `--lane=`; `--only=` `safe`, `keep` or `unknown`; `--no-live` skip proxy stats; `--url=` stats URL; `--min-requests=` clean comparisons needed (default 100); `--accept-failover`; `--json` |
| `laneshift:make:lane` | `kind` = `rust` or `go`; `name` = project name | `--route=` glob such as `/reports/*` (default `/<name>/*`); `--force`; `--dry-run` prints the files and config wiring without writing |
| `laneshift:suggest` | | `--limit=` 1 or more (default 15); `--json`; `--file=` shadow report (must exist); `--attributes` print `#[Lane]` lines |
| `laneshift:compose` | | `--force`; `--stdout` |
| `laneshift:flags` | `action` = `list` (default), `set` or `forget`; `name`; `value` = `on` (default), `off` or `0` to `100` | `--users=` comma-separated user ids; `--lanes=` comma-separated lanes (`php` or a configured one) |
| `laneshift:fallback` | `lane` = `php`, a configured lane, or `status` | `--clear` drop the live override |
| `laneshift:canary` | `action` = `list` (default), `set`, `promote` or `rollback`; `route` = path or key; `percent` for `set` | none |
| `laneshift:cache:forget` | | `--tag=` one tag; `--all` everything |
| `laneshift:top` | | `--once` print one snapshot; `--interval=` seconds (default 1); `--url=` stats URL; `--token=` bearer token |
| `laneshift:contracts:generate` | | `--check` write nothing, exit 1 when stale |
| `laneshift:contracts:diff` | `old`, `new` = `openapi.json` or its directory | `--git=` take `old` from a git ref; `--json` |
| `laneshift:contracts:test` | | `--base=` proxy URL; `--lanes=`; `--fixtures=` directory; `--op=` one operation id; `--record`; `--json` |

Every command also takes Laravel's standard options (`-q`, `-v`, `--env`, ...). Quote globs in your shell: `--route='/reports/*'`.

### What you see

Output from a real run, in an app with two lanes and one typed endpoint (your ports, names and numbers differ).

`laneshift:routes`, the merged map with where each rule comes from:

```text
+---+-----------------+---------+------+---------+-------------------------------------------+
| # | path            | methods | lane | options | source                                    |
+---+-----------------+---------+------+---------+-------------------------------------------+
| 1 | /rust/*         | *       | rust |         | config                                    |
| 2 | /go/*           | *       | go   |         | config                                    |
| 3 | /api/products/* | GET     | rust |         | contract app/Contracts/FindProduct.php:12 |
+---+-----------------+---------+------+---------+-------------------------------------------+
```

`laneshift:fallback go`, then `laneshift:fallback --clear` (the second line counts routes pinned to PHP):

```text
fallback lane: go (config php, live go)
1 route(s) pinned to php; failover: off
fallback lane: php (config php, live not set)
1 route(s) pinned to php; failover: off
```

`laneshift:top --once` is one snapshot of the proxy's stats: a row per lane, then a row per route.

```text
laneshift top http://127.0.0.1:8080/__laneshift/stats uptime 0h 01m 23s

+------+-----+---------+----------+----------+--------+----------+
| lane | rps | p50     | p95      | p99      | errors | inflight |
+------+-----+---------+----------+----------+--------+----------+
| go   | 0.0 | 3.4 ms  | 945.9 ms | 945.9 ms | 5      | 0        |
| php  | 0.0 | 11.9 ms | 39.3 ms  | 39.3 ms  | 0      | 0        |
| rust | 0.0 | 0.0 ms  | 0.0 ms   | 0.0 ms   | 0      | 0        |
+------+-----+---------+----------+----------+--------+----------+

+---------------+------+------+--------+-----------+-------------+
| route         | lane | hits | canary | cache hit | shadow diff |
+---------------+------+------+--------+-----------+-------------+
| /rust/*       | rust | 0    | -      | -         | -           |
| /lane/*       | go   | 12   | -      | -         | -           |
+---------------+------+------+--------+-----------+-------------+
```

`laneshift:dev` prints its address, then every process's lines with a prefix, and the proxy starts once PHP and the lanes answer:

```text
laneshift dev: http://127.0.0.1:8080 (Ctrl-C to stop)
[rust]      Running `target/debug/lane-rust`
[php]    INFO  Server running on [http://127.0.0.1:8000].
[proxy] 2026/12/17 07:40:56 laneshift-proxy listening on 127.0.0.1:8080 (2 routes)
```

If a lane's port is already taken (a lane left over from an earlier run), that lane prints `Address already in use`, and `laneshift:dev` stops everything and exits with code 1. Stop the old process, then start again.


### laneshift:dev

Validates the route map, writes `storage/laneshift/config.json`, then supervises: `php artisan serve` (host and port from the `php.url` in `config/laneshift.php`), every lane named in `dev.lanes` that a route, a canary or `fallback_lane` names (with `PORT`, `LANESHIFT_CONFIG`, `LANESHIFT_LANE` and `LANESHIFT_DOWN_FILE` set), and the proxy from `dev.proxy.command`. Ctrl-C stops all of them.

```php
// config/laneshift.php (published defaults)
'dev' => [
    'lanes' => [
        'rust' => ['command' => 'cargo run', 'cwd' => base_path('lanes/rust')],
        'go'   => ['command' => 'go run .',  'cwd' => base_path('lanes/go')],
    ],
    'proxy' => ['command' => 'laneshift-proxy -config {config} -listen {listen} -php {php}', 'cwd' => base_path()],
],
```

`laneshift-proxy` must be on your `PATH`; see [Before you start](/quick-start#before-you-start).

## laneshift-proxy

```bash
laneshift-proxy [flags]
```

Go's flag package accepts one or two dashes (`-listen` and `--listen`).

| Flag | Default | Meaning |
|---|---|---|
| `--listen` | `127.0.0.1:8080` | Address to listen on. |
| `--config` | `storage/laneshift/config.json` | Exported route map. |
| `--php` | `http://127.0.0.1:8000` | PHP lane URL, used when the config has no `lanes.php`. |
| `--reload-interval` | `1s` | How often to poll the config for changes. `SIGHUP` also reloads; an invalid config keeps the previous one. |
| `--access-log` | `-` | JSON access log: `-` stdout, `off`, or a file that is appended to. See [Tracing](/features/tracing#the-proxy-s-access-log). |
| `--redis` | `$REDIS_URL`, else `rate_limit.redis` | Redis URL for the [edge rate limit](/features/rate-limit#at-the-edge-in-the-proxy), canary, fallback switch and response cache. The exported cache database replaces the one in this URL. |
| `--cache-prefix` | `$CACHE_PREFIX`, else `rate_limit.prefix`, else the exported `cache.prefix` | Laravel's `cache.prefix`; the exported `redis.prefix` (or `$REDIS_PREFIX`) is put in front. |
| `--dial-timeout` | `5s` | Connect timeout to a lane. |
| `--header-timeout` | `1m0s` | Max wait for a lane's response headers (`0` = none). |
| `--ws-handshake-timeout` | `10s` | Max wait for a lane to answer a WebSocket upgrade (`0` = none). |
| `--stream-idle-timeout` | `5m0s` | Close SSE streams and WebSockets silent this long (`0` = never). See [Streaming](/features/streaming). |

Endpoints: `GET /__laneshift/health` aggregates all lanes (503 if any is down). With three healthy lanes:

```text
{"lane":"proxy","lanes":{"go":{"ok":true,"status":200},"php":{"ok":true,"status":200},"rust":{"ok":true,"status":200}},"ok":true}
```

Every request is one JSON line in the access log (`--access-log`), with the lane and the route rule that matched:

```json
{"ts":"2026-12-17T14:45:28.738Z","request_id":"bd333272563be7cfdfd1c3c008f0c20c","trace_id":"246cce1a5296464022a0d3993475f26b","span_id":"4f087a4dbcce27dc","method":"GET","path":"/rust/users","status":200,"bytes":174,"duration_ms":0.676,"lane":"rust","route":"/rust/*","remote":"127.0.0.1","user_agent":"node","kind":"http"}
```

## laneshift-bench

```bash
cd proxy && go build -o laneshift-bench ./cmd/bench
laneshift-bench [flags]
```

Writes the file that [Benchmarks](/features/bench) renders.

| Flag | Default | Meaning |
|---|---|---|
| `--base` | `http://127.0.0.1:8080` | `laneshift-proxy` base URL. |
| `--path` | `/lane/{lane}/products` | Endpoint path; `{lane}` becomes `php`, `rust` or `go`. |
| `--lanes` | `php,rust,go` | Lanes to measure, in this order. |
| `--concurrency` | `1,16,64` | Closed-loop worker counts. |
| `--duration` | `10s` | Measured window per cell. |
| `--warmup` | `2s` | Warm-up per cell, discarded. |
| `--direct` | off | Also measure each lane directly, to isolate proxy overhead. |
| `--config` | | Exported route map; with `--direct`, lane URLs are read from it. |
| `--php` | `http://127.0.0.1:8000` | PHP URL for `--direct` (an explicit value beats `php.url` in the config). |
| `--out` | `docs/bench/results.json` | Output file. |
| `--notes` | | Free text stored in `methodology.notes` (say how PHP was served). |
