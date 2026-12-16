# Benchmarks

This measures one endpoint in PHP, Rust and Go on your own machine. Use it to see whether moving a route is worth it.

::: info At a glance
- **Does:** times the same endpoint in PHP, Rust and Go on your machine and saves the numbers.
- **Need it when:** you are deciding whether a slow route is worth moving to another lane.
- **Start with:** `cd proxy && go build -o laneshift-bench ./cmd/bench`
:::

## Do this

With the proxy and lanes running, and an endpoint at `/lane/{lane}/products` in each lane:

```bash
cd proxy && go build -o laneshift-bench ./cmd/bench
./laneshift-bench --base http://127.0.0.1:8080 --out ../docs/bench/results.json
```

## Check it works

The tool prints one line per measurement (requests per second, p50, p95, p99, errors) and ends with `wrote ../docs/bench/results.json`.

::: warning Common mistakes
- **The benchmark finds nothing** — it needs the proxy, the lanes and one endpoint in each lane. Route `/lane/{lane}/products` to the matching lane. [Full run](#full-run)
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
