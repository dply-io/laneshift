# Benchmarks

This measures one endpoint in PHP, Rust and Go on your own machine. Use it to see whether moving a route is worth it.

::: info At a glance
- **Does:** times the same endpoint in PHP, Rust and Go on your machine and saves the numbers.
- **Need it when:** you are deciding whether a slow route is worth moving to another lane.
- **Start with:** `cd proxy && go build -o laneshift-bench ./cmd/bench`
:::

## Set it up in 5 minutes

The tool is a program you build, so `laneshift:add` generates nothing for it. It prints the step and changes no file.

1. Preview: `php artisan laneshift:add bench --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and the build line `cd vendor/dply-io/laneshift/proxy && go build -o laneshift-bench ./cmd/bench`.
2. Build it, then add the same endpoint to each lane (see below).
3. Check it: `./laneshift-bench -h` prints its options, starting with

   ```text
   Usage of ./laneshift-bench:
     -base string
       	laneshift-proxy base URL (default "http://127.0.0.1:8080")
   ```
4. Undo: there is nothing to undo; delete the `laneshift-bench` binary.

## Do this

You need three things: the proxy and lanes running (`php artisan laneshift:dev`), the same endpoint in each lane at `/lane/php/products`, `/lane/rust/products` and `/lane/go/products`, and the tool built.

**1. The endpoint, once per lane.** Keep the answer the same and small, so you measure the lane and not the work:

```php
// routes/web.php: PHP answers what no route lists, so it only needs its own route
Route::get('/lane/php/products', fn () => ['lane' => 'php', 'products' => [1, 2, 3]]);
```

::: code-group
```php [PHP]
// config/laneshift.php, in 'routes': send the other two to their lanes
['path' => '/lane/rust/*', 'lane' => 'rust'],
['path' => '/lane/go/*', 'lane' => 'go'],
```
```rust [Rust]
use axum::{routing::get, Json, Router};
use serde_json::json;

fn routes() -> Router {
    Router::new().route("/lane/rust/products", get(|| async {
        Json(json!({ "lane": "rust", "products": [1, 2, 3] }))
    }))
}
```
```go [Go]
mux.HandleFunc("GET /lane/go/products", func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"lane": "go", "products": []int{1, 2, 3}})
})
```
:::

**2. Build the tool and run it** (from a checkout of laneshift, or `vendor/dply-io/laneshift` in your app), writing the result into your own app:

```bash
cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-bench ./cmd/bench   # any directory on your PATH
cd ../../../..   # back to your app
laneshift-bench --base http://127.0.0.1:8080 --duration 2s --warmup 1s --concurrency 1,4 --out bench.json
```

A short run like this takes a few seconds. The defaults (`10s` per measurement, `2s` warm-up, concurrency `1,16,64`) give steadier numbers and take about two minutes.

## Check it works

The tool prints two lines per measurement (requests per second, p50, p95, p99, errors) and ends with `wrote bench.json`. You should see something like this (numbers differ, errors should be `0`):

```text
[1/6] php   via proxy  c=1   http://127.0.0.1:8080/lane/php/products
             97.2 req/s  p50 8.29ms  p95 20.00ms  p99 77.25ms  errors 0
[2/6] rust  via proxy  c=1   http://127.0.0.1:8080/lane/rust/products
           1876.4 req/s  p50 0.36ms  p95 0.99ms  p99 3.00ms  errors 0
[3/6] go    via proxy  c=1   http://127.0.0.1:8080/lane/go/products
           3237.1 req/s  p50 0.24ms  p95 0.44ms  p99 0.72ms  errors 0
[4/6] php   via proxy  c=4   http://127.0.0.1:8080/lane/php/products
            128.2 req/s  p50 30.88ms  p95 35.09ms  p99 40.81ms  errors 0
[5/6] rust  via proxy  c=4   http://127.0.0.1:8080/lane/rust/products
           3231.2 req/s  p50 0.55ms  p95 3.15ms  p99 22.78ms  errors 0
[6/6] go    via proxy  c=4   http://127.0.0.1:8080/lane/go/products
           3875.3 req/s  p50 0.37ms  p95 0.70ms  p99 38.01ms  errors 0
wrote bench.json
```

`bench.json` also records the machine, the toolchains and the settings. Read the rows by lane: the same endpoint through the same proxy, so the difference is the lane. Run it on a quiet machine and more than once; one run on a busy laptop is a guess.

::: warning Common mistakes
- **`php via proxy: probe got HTTP 404 from http://127.0.0.1:8080/lane/php/products`** — the lane has no endpoint at that path. Every lane needs one, and `{lane}` in `--path` becomes `php`, `rust` and `go`. [Full run](#full-run)
- **`probe failed: … connection refused`** — the proxy is not running at `--base`.
- **`--direct needs a URL for lane "rust" (use --config)`** — add `--config storage/laneshift/config.json` (and `--php http://127.0.0.1:8000` when PHP is not on that address).
:::

## Try it

Chart the benchmark numbers per lane: p50, p95, p99 and requests per second.

<TryIt>

<BenchChart/>

</TryIt>

The chart and these tables show the numbers from `docs/bench/results.json`: the `products` route on v0.3.0, the median of 3 runs on one machine that was busy (load average 36 to 83 on 10 CPUs). In 4 of the 18 measurements the runs were more than 20% apart in requests per second. The `ping` route is on [Benchmark results](/reference/benchmarks).

<BenchResults />

:::: details How it matches Laravel

`laneshift-bench` measures one endpoint implemented in every lane, through the proxy and (with `--direct`) straight at each lane, and writes `docs/bench/results.json`. The tables above are rendered from that file when the docs are built. Nothing on this page is typed by hand: re-run the tool, rebuild, and the numbers change.

### Full run

`docs/bench/results.json` is where the laneshift repository keeps the numbers its own docs show; in your app write to any path with `--out`.

You need the proxy, the lanes and one endpoint that exists in each lane. The default path is `/lane/{lane}/products`, where `{lane}` becomes `php`, `rust` and `go`, so the route map must send those paths to the matching lane (the `demo/` app does).

```bash
cd proxy && go build -o laneshift-bench ./cmd/bench
./laneshift-bench --base http://127.0.0.1:8080 --direct \
  --config /path/to/app/storage/laneshift/config.json \
  --duration 5s --warmup 1s --concurrency 1,16,64 \
  --notes "php artisan serve, rust release build, go build, one laptop" \
  --out ../docs/bench/results.json
```

Before measuring, the tool probes each lane and checks the `X-Laneshift-Lane` response header, so a row is only recorded for the lane that really answered. Each row also records `php_server`, the `X-Laneshift-Php-Server` header the PHP lane answered with (`demo/run.sh` sets it from `PHP_SERVER=artisan|fpm|octane`), so the numbers say which PHP server was measured; a lane that does not send it is recorded as not recorded. `--direct` also needs the lane URLs, from `--config` (and `--php` for PHP). Flags are listed in the [command reference](/reference/commands#laneshift-bench).

::: warning Never hand-edit the file
`results.json` carries the machine, toolchains, commit and methodology next to the numbers. The published one is the median of 3 tool runs (`scripts/bench-median.mjs`, raw runs in `docs/bench/runs/`). Editing one value breaks that link. The landing page and `/demo/bench` render the same file.
:::

::::
