# laneshift-proxy

Route-map reverse proxy with shadow requests (see ARCHITECTURE.md §1, §9).

    go build -o laneshift-proxy . && ./laneshift-proxy --listen :8080 --config storage/laneshift/config.json --php http://127.0.0.1:8000

- Reads `storage/laneshift/config.json`; hot-reloads on content change (poll, `--reload-interval`) or `SIGHUP`. Invalid configs are rejected and the previous one kept.
- `lanes.php.url` in the config overrides `--php`. Unmatched routes fall back to PHP.
- `GET /__laneshift/health` aggregates every lane's health (503 if any is down).
- The query string reaches every lane (and PHP) byte for byte as the client sent it, so signed URLs verify. Only the response cache key reorders it (by parameter name).
- Shadow: routes with `shadow: true`, GET/HEAD, sampled by `shadow.sample` (default 0.1); the request is replayed to PHP and a JSON line (status, key-sorted body match, latency) is appended to `shadow.report`.

## Fallback lane (feature 29)

`fallback_lane` / `fallback_failover` in the config pick who serves requests no route matches (see ARCHITECTURE.md §29); the live override is the Redis string `<cache_prefix>laneshift:fallback`, re-read at most once a second. `--force` starts (and accepts reloads) even when the fallback lane's `/__laneshift/health` fails; without it an unhealthy non-PHP fallback is refused after about five seconds. With `fallback_cookie` set, a visitor's cookie picks their own fallback lane; `Server-Timing` mirrors the lane, pin and failover headers. `GET /__laneshift/fallback` reports the effective lane and the failover count. A failover also counts as an error for the lane that failed (`errors` in `/__laneshift/stats`, the console and `laneshift:top`), though the visitor still gets PHP's page.

## Round 2: streaming, tracing, rate limit, bench

    ./laneshift-proxy --listen :8080 --config config.json --access-log access.jsonl --redis redis://127.0.0.1:6379/0 --cache-prefix laravel_cache_

- **SSE** is flushed per event and passes through unbuffered. **WebSocket** upgrades are tunnelled (hijack, validated `101`, idle deadlines, closed on shutdown). Only `Upgrade: websocket` is accepted.
- **Timeouts**: `--dial-timeout 5s`, `--header-timeout 60s`, `--ws-handshake-timeout 10s`, `--stream-idle-timeout 5m`. There is deliberately no whole-response timeout so streams can live.
- **Trace**: `X-Laneshift-Request-Id` + W3C `traceparent` are generated or joined and sent to lanes and back to the client.
- **Access log**: JSON lines, see ARCHITECTURE.md §11 for the fields. The Redis URL is never logged.
- **Rate limit**: `rate_limit` on a route or a top-level default; same Redis keys as Laravel's `RateLimiter` (§11). Fails open if Redis is down.
- **Bench**: `go run ./cmd/bench --base http://127.0.0.1:8080 --config ../demo/storage/laneshift/config.json --direct --out ../docs/bench/results.json`. Every proxied row is verified against `X-Laneshift-Lane`; a wrong lane or non-2xx aborts instead of publishing numbers.
- Tests: `go test -race ./...` (Redis tests start a private `redis-server` and skip if it is not installed).

## Round 3 (ARCHITECTURE.md §21-23)

- **Canary** (`canary` on a route): `crc32(key) % 100 < percent` bucketing (`sticky`: `session` default, `ip`, `none`, `header:<Name>` or `cookie:<name>`; a missing value falls back to `session`; a bad value fails config load), live percent in the Redis hash `<prefix>laneshift:canary:<md5("METHODS|path")>`, automatic rollback on 5xx (or shadow diff) rate. Rates are fractions. Route key: methods upper-case, sorted, joined by `,`; give routes explicit `methods` so PHP computes the same key. Docs: `docs/features/shadow.md`.
- **Response cache** (`cache` on a route, plus optional `stale` seconds): entries and tag sets in Redis, `X-Laneshift-Cache-Tags` from lanes, `ForgetTag` (atomic Lua) exported as `Limiter.ForgetTag`. Bypasses requests with `Authorization` or a session cookie and answers with `Set-Cookie` or an uncovered `Vary`. Docs: `docs/features/response-cache.md`.
- **Console**: `/__laneshift/console`, `/stats`, `/stream`. Closed without a token, unless `--console-local` lets local requests in (loopback peer and `Host`, no forwarding headers); `/__laneshift/fallback` too. With `console.token` / `--console-token` / `$LANESHIFT_CONSOLE_TOKEN` a bearer token is required from everyone. Docs: `docs/features/console.md`.

## Forced lane (dev/test only)

Config `allow_force_lane: true` (default off; ARCHITECTURE §31) lets a request from a loopback peer with a loopback `Host` (and without `X-Forwarded-For/-Host`, `Forwarded` or `X-Real-Ip`, so a local TLS terminator or reverse proxy is refused) pick its lane with `X-Laneshift-Force-Lane: php|rust|go`. It bypasses routes, canary, response cache and shadowing; the answer carries `X-Laneshift-Forced`. A forced GET or HEAD whose lane fails still fails over to PHP when `fallback_failover` is `php`: the answer has `X-Laneshift-Lane: php` and `X-Laneshift-Failover: <forced lane>` (assert on it in tests), and the failed lane counts an error in `/__laneshift/stats`. The header is always stripped before forwarding. Used by `laneshift:contracts:test`; never enable in production.
