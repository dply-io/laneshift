# Benchmarks

One simple route, answered by PHP, Rust and Go on one machine, with real numbers measured on v0.3.0.

::: info At a glance
- **Does:** shows requests per second and p50 / p99 latency for `GET /lane/{lane}/ping` in each lane.
- **Need it when:** you want a rough feel for what moving a route to Rust or Go can change.
- **Start with:** the [chart](#results), then [what it does and does not tell you](#what-this-does-and-does-not-tell-you).
:::

## Results

Run on 2026-12-16 (UTC) on v0.3.0 (commit `7113ba6`), five seconds per measurement after one second of warm-up. Every number is the median of 3 runs. "At once" is how many requests are in flight at the same time. "Via proxy" goes through `laneshift-proxy`, "direct" goes straight to the lane.

::: warning The machine was busy
Other work was running the whole time: the 1-minute load average was between 36 and 83 on 10 CPUs. Runs differ a lot. In 9 of the 18 measurements, requests per second were more than 20% apart between the three runs, up to 74%. p99 was up to 164% apart. Read these as rough sizes, not exact figures, and expect higher numbers on an idle machine.
:::

<PingBars />

The full table, all 18 measurements, 0 errors. "Spread" is the gap between the best and worst run's requests per second, as a share of the median.

| Lane | Path | At once | Requests/sec | p50 | p99 | Spread |
|---|---|--:|--:|--:|--:|--:|
| php | via proxy | 1 | 63 | 15.6 ms | 24.0 ms | 14% |
| php | direct | 1 | 62 | 15.7 ms | 28.6 ms | 12% |
| rust | via proxy | 1 | 3,698 | 0.21 ms | 1.29 ms | 48% |
| rust | direct | 1 | 9,216 | 0.10 ms | 0.36 ms | 30% |
| go | via proxy | 1 | 2,675 | 0.30 ms | 1.13 ms | 32% |
| go | direct | 1 | 3,632 | 0.24 ms | 0.75 ms | 74% |
| php | via proxy | 16 | 272 | 53.4 ms | 105.8 ms | 7% |
| php | direct | 16 | 277 | 54.0 ms | 113.8 ms | 14% |
| rust | via proxy | 16 | 18,373 | 0.66 ms | 2.98 ms | 11% |
| rust | direct | 16 | 35,858 | 0.34 ms | 1.75 ms | 11% |
| go | via proxy | 16 | 13,397 | 1.02 ms | 3.64 ms | 32% |
| go | direct | 16 | 22,582 | 0.59 ms | 2.47 ms | 18% |
| php | via proxy | 64 | 288 | 214.7 ms | 375.6 ms | 26% |
| php | direct | 64 | 266 | 226.5 ms | 390.7 ms | 2% |
| rust | via proxy | 64 | 19,081 | 2.58 ms | 12.4 ms | 17% |
| rust | direct | 64 | 36,625 | 1.60 ms | 5.19 ms | 34% |
| go | via proxy | 64 | 12,048 | 3.76 ms | 27.1 ms | 54% |
| go | direct | 64 | 28,522 | 1.87 ms | 8.89 ms | 34% |

At 16 at once, through the proxy, Rust answered roughly 70 times as many requests per second as PHP and Go roughly 50 times. At 64 at once it was roughly 65 times and 40 times.

## The proxy before and after the speed fix

v0.3.0 made the proxy reuse its copy buffers and flush the access log every 100 ms instead of once per line. We built the proxy from tag `v0.2.0` and tag `v0.3.0` and measured both in turns, 5 runs each, with the access log written to a file. **We could not measure a difference.**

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

## Speed work in the next version

These figures are not in the tables above. They were measured while the speed work sat on 0.5.0 alone (Mac mini), each against the commit before it. They have not been re-measured with the fixes of the unreleased version merged in.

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
| Rust | 1.96.0, release build |
| Go | 1.26.4 |
| Code | v0.3.0, commit `7113ba6` |
| Load average | 36 to 83 during the main runs, 50 to 81 during the proxy comparison |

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
node scripts/bench-median.mjs '36 to 83 on 10 CPUs' docs/bench/ping.json docs/bench/runs/ping-run{1,2,3}.json
```

For the proxy comparison, build each tag into its own folder, start the two on two ports and take turns:

```bash
git archive v0.2.0 proxy | tar -x -C /tmp/v020   # then: cd /tmp/v020/proxy && go build
proxy/laneshift-bench --base http://127.0.0.1:18181 --config bench-config.json --lanes rust,go \
  --path '/lane/{lane}/ping' --duration 5s --warmup 1s --out docs/bench/runs/proxy-v0.2.0-run1.json
```

The chart and the first table come from `docs/bench/ping.json`, the median of the raw runs in `docs/bench/runs/`. Do not edit either by hand. The raw proxy files record the repository's commit, not the tag the proxy was built from: the file name says which proxy it is.
