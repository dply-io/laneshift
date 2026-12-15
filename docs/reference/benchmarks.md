# Benchmarks

One simple route, answered by PHP, Rust and Go on one machine, with the real numbers from one run.

::: info At a glance
- **Does:** shows requests per second and p50 / p99 latency for `GET /lane/{lane}/ping` in each lane.
- **Need it when:** you want a rough feel for what moving a route to Rust or Go can change.
- **Start with:** the [chart](#results), then [what it does and does not tell you](#what-this-does-and-does-not-tell-you).
:::

## Results

Run on 2026-12-15, five seconds per measurement after one second of warm-up. "At once" is how many requests are in flight at the same time. "Via proxy" goes through `laneshift-proxy`, "direct" goes straight to the lane.

<PingBars />

The full table, all 18 measurements, 0 errors:

| Lane | Path | At once | Requests/sec | p50 | p99 |
|---|---|--:|--:|--:|--:|
| php | via proxy | 1 | 62 | 16.1 ms | 19.9 ms |
| php | direct | 1 | 57 | 17.0 ms | 27.3 ms |
| rust | via proxy | 1 | 4,044 | 0.23 ms | 0.53 ms |
| rust | direct | 1 | 10,478 | 0.09 ms | 0.17 ms |
| go | via proxy | 1 | 3,280 | 0.29 ms | 0.62 ms |
| go | direct | 1 | 6,192 | 0.15 ms | 0.32 ms |
| php | via proxy | 16 | 260 | 54.3 ms | 137.0 ms |
| php | direct | 16 | 310 | 50.0 ms | 68.2 ms |
| rust | via proxy | 16 | 13,024 | 1.12 ms | 3.16 ms |
| rust | direct | 16 | 35,640 | 0.34 ms | 1.91 ms |
| go | via proxy | 16 | 9,819 | 1.45 ms | 4.69 ms |
| go | direct | 16 | 26,336 | 0.52 ms | 1.69 ms |
| php | via proxy | 64 | 293 | 211.7 ms | 282.7 ms |
| php | direct | 64 | 272 | 227.1 ms | 356.7 ms |
| rust | via proxy | 64 | 20,350 | 2.85 ms | 9.51 ms |
| rust | direct | 64 | 33,747 | 1.51 ms | 9.66 ms |
| go | via proxy | 64 | 14,595 | 3.94 ms | 12.0 ms |
| go | direct | 64 | 34,420 | 1.70 ms | 4.53 ms |

At 16 at once, through the proxy, Rust answered about 50 times as many requests per second as PHP and Go about 38 times. At 64 at once it was about 69 times and 50 times.

## What this does and does not tell you

- It is one route. `ping` returns a small JSON body and does no work, so it shows the cost of the server itself, not of your code.
- No database, no session, no cache lookup. A route that waits on a database will look much closer across lanes.
- Everything ran on one machine: the load tool, the proxy and the three lanes shared the same CPU, over localhost with no network in between.
- PHP was `php artisan serve` with 4 workers, which is not PHP-FPM or Octane. Another PHP server will give other numbers.
- The load is closed loop: each worker sends the next request when the last one finishes. It compares lanes. It is not a limit on how much a lane can take.
- Numbers vary from run to run. Treat differences of a few percent, such as proxy against direct for PHP, as noise.

Measure your own route the same way: see [Benchmarks](/features/bench) for the tool and for the page that charts a full run.

## Machine and versions

| | |
|---|---|
| Machine | Apple M1 Max, 10 CPUs, 64 GiB memory, macOS (Darwin 27.0.0, arm64) |
| PHP | 8.5.8 (`artisan serve`, 4 workers, session in Redis) |
| Rust | 1.96.0, release build |
| Go | 1.26.4 |
| Code | commit `9b37608` |

## Exact commands

Ports `18100` to `18102` and `18180` and Redis on `18179` are throwaway ports, picked so nothing else is touched. The route map was the demo's exported map with the rate limit and the canary on the ping routes removed, because those would change the numbers.

```bash
redis-server --port 18179 --save "" --appendonly no --daemonize yes
cd proxy && go build -o laneshift-proxy . && go build -o laneshift-bench ./cmd/bench
cd ../demo/lanes/rust && cargo build --release
cd ../go && go build -o bin/lane-go .
cd ../.. && PHP_CLI_SERVER_WORKERS=4 php artisan serve --no-reload --host=127.0.0.1 --port=18100
PORT=18101 lanes/rust/target/release/laneshift-demo-rust
PORT=18102 lanes/go/bin/lane-go
../proxy/laneshift-proxy --listen 127.0.0.1:18180 --config bench-config.json --php http://127.0.0.1:18100
../proxy/laneshift-bench --base http://127.0.0.1:18180 --direct --php http://127.0.0.1:18100 \
  --config bench-config.json --path '/lane/{lane}/ping' \
  --duration 5s --warmup 1s --concurrency 1,16,64 --out ../docs/bench/ping.json
```

The chart and the table come from `docs/bench/ping.json`, which the tool wrote. Do not edit it by hand.
