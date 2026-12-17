# Benchmarks

One simple route, answered by PHP, Rust and Go on one machine, with real numbers measured on v0.6.0.

::: info At a glance
- **Does:** shows requests per second and p50 / p99 latency for `GET /lane/{lane}/ping` in each lane.
- **Need it when:** you want a rough feel for what moving a route to Rust or Go can change.
- **Start with:** the [chart](#results), then [what it does and does not tell you](#what-this-does-and-does-not-tell-you).
:::

## Results

Run on 2026-12-17 (UTC) on v0.6.0 (commit `afdd62c`, the same files as the tag), five seconds per measurement after one second of warm-up. Every number is the median of 3 runs. "At once" is how many requests are in flight at the same time. "Via proxy" goes through `laneshift-proxy`, "direct" goes straight to the lane.

::: warning The machine was busy
Other work was running the whole time: the 1-minute load average was between 23 and 43 on 10 CPUs (it did not drop lower in the 10 minutes we waited before starting). Runs differ a lot. In 7 of the 18 measurements, requests per second were more than 20% apart between the three runs, up to 44%. p99 was up to 443% apart. Read these as rough sizes, not exact figures, and expect higher numbers on an idle machine.
:::

<PingBars />

The full table, all 18 measurements, 0 errors. "Spread" is the gap between the best and worst run's requests per second, as a share of the median.

| Lane | Path | At once | Requests/sec | p50 | p99 | Spread |
|---|---|--:|--:|--:|--:|--:|
| php | via proxy | 1 | 61 | 15.8 ms | 22.7 ms | 13% |
| php | direct | 1 | 59 | 16.1 ms | 31.0 ms | 16% |
| rust | via proxy | 1 | 4,853 | 0.19 ms | 0.49 ms | 7% |
| rust | direct | 1 | 10,299 | 0.09 ms | 0.28 ms | 11% |
| go | via proxy | 1 | 3,422 | 0.27 ms | 0.65 ms | 15% |
| go | direct | 1 | 6,008 | 0.15 ms | 0.36 ms | 3% |
| php | via proxy | 16 | 265 | 55.3 ms | 158.2 ms | 44% |
| php | direct | 16 | 304 | 49.4 ms | 116.5 ms | 12% |
| rust | via proxy | 16 | 21,785 | 0.59 ms | 2.64 ms | 26% |
| rust | direct | 16 | 36,563 | 0.34 ms | 1.78 ms | 20% |
| go | via proxy | 16 | 16,771 | 0.83 ms | 2.44 ms | 7% |
| go | direct | 16 | 27,839 | 0.49 ms | 1.79 ms | 28% |
| php | via proxy | 64 | 299 | 207.1 ms | 350.9 ms | 10% |
| php | direct | 64 | 299 | 200.7 ms | 280.9 ms | 18% |
| rust | via proxy | 64 | 23,769 | 2.26 ms | 9.06 ms | 21% |
| rust | direct | 64 | 39,249 | 1.49 ms | 4.63 ms | 5% |
| go | via proxy | 64 | 20,614 | 2.76 ms | 8.04 ms | 26% |
| go | direct | 64 | 32,161 | 1.74 ms | 6.09 ms | 31% |

At 16 at once, through the proxy, Rust answered roughly 80 times as many requests per second as PHP and Go roughly 65 times. At 64 at once it was roughly 80 times and 70 times.

Against the v0.3.0 run (below), most Rust and Go rows are higher. The gains are mostly in the 5 to 30% range, which is about the size of the spread between runs, and the v0.3.0 run was on a busier machine (load 36 to 83 instead of 23 to 43). So treat it as "not slower", not as a measured speed-up. PHP did not change.

## The proxy before and after the speed fix

This section was measured on v0.2.0 and v0.3.0, and has not been re-run. v0.3.0 made the proxy reuse its copy buffers and flush the access log every 100 ms instead of once per line. We built the proxy from tag `v0.2.0` and tag `v0.3.0` and measured both in turns, 5 runs each, with the access log written to a file. **We could not measure a difference.**

Requests per second through the proxy, median of 5:

| Lane | At once | v0.2.0 | v0.2.0, second copy | v0.3.0 |
|---|--:|--:|--:|--:|
| rust | 1 | 4,625 | 2,779 | 2,679 |
| go | 1 | 2,840 | 1,977 | 2,091 |
| rust | 16 | 14,137 | 10,321 | 17,078 |
| go | 16 | 11,243 | 7,396 | 12,621 |
| rust | 64 | 20,114 | 13,461 | 17,210 |
| go | 64 | 17,155 | 9,589 | 17,164 |

The two v0.2.0 columns are the same source code, built twice and run side by side. They differ by up to 1.8 times, and we do not know why. The gap between v0.2.0 and v0.3.0 is inside that noise: v0.3.0 is ahead in some rows and behind in others. A quieter machine could show a gain or a loss that this run cannot. v0.3.0 also has other proxy changes since v0.2.0 (rate limits, login pins), so this would not isolate the speed fix anyway.

## Speed work in 0.6.0

These figures are not in the tables above, and the ping route does not exercise most of them (no session, cache or rate limit). They were measured while the speed work sat on 0.5.0 alone (Mac mini), each against the commit before it. They have not been re-measured on the released 0.6.0.

- Proxy: route and pin matching no longer allocates (12 allocations a request to 0), the `Server-Timing` header and Redis replies are not copied (cache hit of 4 KiB: 38.4 to 12.5 KiB allocated; of 256 KiB: 1669 to 609 KiB).
- Go: PHP serialization without `fmt` (a session payload: 54% faster), no value copy on a cache read, and cheaper plain rate limit keys.
- Rust: PHP serialization without a `String` per item (38% faster).
- Go and Rust: `RateLimiter::hit` takes one Redis round trip instead of three (a throttled request on loopback Redis: Go 37% faster, Rust 43% faster).

## What this does and does not tell you

- It is one route. `ping` returns a small JSON body and does no work, so it shows the cost of the server itself, not of your code.
- No database, no session, no cache lookup. A route that waits on a database will look much closer across lanes.
- Everything ran on one machine: the load tool, the proxy and the three lanes shared the same CPU, over localhost with no network in between.
- PHP was `php artisan serve` with 4 workers, which is not PHP-FPM or Octane. Another PHP server will give other numbers.
- The load is closed loop: each worker sends the next request when the last one finishes. It compares lanes. It is not a limit on how much a lane can take.
- Numbers vary from run to run, a lot on this busy machine. Treat differences such as proxy against direct for PHP as noise.

Measure your own route the same way: see [Benchmarks](/features/bench) for the tool and for the page that charts a full run.

## Machine and versions

| | |
|---|---|
| Machine | Apple M1 Max, 10 CPUs, 64 GiB memory, macOS (Darwin 27.0.0, arm64) |
| PHP | 8.5.8 (`artisan serve`, 4 workers, `APP_DEBUG=false`, session in Redis) |
| Rust | 1.100.1, release build |
| Go | 1.27.5 |
| Code | v0.6.0, commit `afdd62c` |
| Load average | 23 to 43 during the main runs. The proxy comparison above (v0.2.0 against v0.3.0, measured on 2026-12-16) ran at 50 to 81 |

## Exact commands

Ports `18100` to `18102`, `18180` to `18182` and Redis on `18179` are throwaway ports, picked so nothing else is touched. Run these from the repository root, with the demo installed, migrated and seeded, and with `APP_KEY`, `SESSION_DRIVER=redis`, `CACHE_STORE=redis`, `REDIS_PORT=18179`, `LANE_RUST_URL`, `LANE_GO_URL` and `LANESHIFT_PHP_URL` set for PHP and the lanes. The route map (`bench-config.json`) is what the demo's `demo:export-config` command wrote, with the rate limit and the canary on the ping routes removed, because those would change the numbers.

```bash
redis-server --port 18179 --save "" --appendonly no --daemonize yes
(cd proxy && go build -o laneshift-proxy . && go build -o laneshift-bench ./cmd/bench)
(cd demo/lanes/rust && cargo build --release)
(cd demo/lanes/go && go build -o bin/lane-go .)
(cd demo && PHP_CLI_SERVER_WORKERS=4 php artisan serve --no-reload --host=127.0.0.1 --port=18100) &
PORT=18101 demo/lanes/rust/target/release/laneshift-demo-rust &
PORT=18102 demo/lanes/go/bin/lane-go &
proxy/laneshift-proxy --listen 127.0.0.1:18180 --config bench-config.json \
  --php http://127.0.0.1:18100 --access-log access.jsonl &
for i in 1 2 3; do
  proxy/laneshift-bench --base http://127.0.0.1:18180 --direct --php http://127.0.0.1:18100 \
    --config bench-config.json --path '/lane/{lane}/ping' \
    --duration 5s --warmup 1s --concurrency 1,16,64 --out docs/bench/runs/ping-run$i.json
done
node scripts/bench-median.mjs '23 to 43 on 10 CPUs' docs/bench/ping.json docs/bench/runs/ping-run{1,2,3}.json
```

For the proxy comparison, build each tag into its own folder, start the two on two ports and take turns:

```bash
git archive v0.2.0 proxy | tar -x -C /tmp/v020   # then: cd /tmp/v020/proxy && go build
proxy/laneshift-bench --base http://127.0.0.1:18181 --config bench-config.json --lanes rust,go \
  --path '/lane/{lane}/ping' --duration 5s --warmup 1s --out docs/bench/runs/proxy-v0.2.0-run1.json
```

The chart and the first table come from `docs/bench/ping.json`, the median of the raw runs in `docs/bench/runs/`. Do not edit either by hand. The raw proxy files record the repository's commit, not the tag the proxy was built from: the file name says which proxy it is.
