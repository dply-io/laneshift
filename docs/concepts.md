# Concepts

## Lanes

A **lane** is an HTTP server with a name and a URL, by default on `127.0.0.1`. A Laravel app starts with three
(`lanes` in the config can name more):

| Lane | Role |
|---|---|
| `php` | Default. Your Laravel app. Receives every request no route claims. |
| `rust` | A Rust service built on the `laneshift` crate. |
| `go` | A Go service built on `github.com/dply-io/laneshift/go`. |

The proxy forwards the original request unchanged, plus these headers:

| Header | Meaning |
|---|---|
| `X-Laneshift-Lane` | Lane that received the request. |
| `X-Laneshift-Request-Id` | Id shared by the primary and shadow request. Lanes echo it on the response. |
| `traceparent`, `tracestate` | W3C trace context. The lane continues the trace as a child span ([Tracing](/features/tracing)). |
| `X-Forwarded-*` | Standard forwarding headers (host, proto, for). |

Every lane must answer `GET /__laneshift/health` with `{"ok":true,"lane":"<name>"}`. Lanes that honour maintenance mode add `"maintenance": true|false`.

## Route map

`config/laneshift.php` is the single source of truth. Rules are evaluated top to bottom and **the first
match wins**; no match means PHP. Paths are globs where `*` matches any characters, including `/`.
The PHP side validates it with `Laneshift\RouteMap`; the proxy and lanes read the JSON export at
`storage/laneshift/config.json`.

## How it works

```
        ┌──────────────────────────────────────────────────┐
        │                  laneshift-proxy                 │
 req ──►│ 1. match path/method against route map           │
        │ 2. optional edge rate limit (shared counter)     │
        │ 3. add X-Laneshift-* headers and traceparent     │
        │ 4. forward to lane; stream SSE, tunnel WebSocket │
        │ 5. (shadow routes) replay GET to PHP, diff, log  │
        │ 6. one JSON access-log line                      │
        └───────┬───────────────┬──────────────┬───────────┘
                ▼               ▼              ▼
             Rust lane       Go lane       Laravel (PHP)
                └───────┬───────┴──────────────┘
                        ▼
        shared state: Redis / SQL (sessions, cache, locks, queues)
```

The lanes never talk to each other. They agree on **formats**, not on a protocol: the same encrypted
cookie, the same Redis keys, the same job payloads. That is why a user logged in through PHP is logged in
inside Rust, and why a job pushed from Go can be run by a Rust worker or by `queue:work`.

## Config flow

```
config/laneshift.php ──laneshift:export-config──► storage/laneshift/config.json ──► proxy, Rust, Go
                     └─laneshift:proxy──► Caddy / Nginx / Traefik snippet
```

The proxy hot-reloads the JSON when it changes (or on `SIGHUP`) and keeps the previous config if the new one is invalid.

## What lanes share with Laravel

Every item is a **format** that both sides read and write; there is no laneshift service in the middle.

| Shared thing | Where it lives | Page |
|---|---|---|
| Session, user id, CSRF token | Redis or the `sessions` table, encrypted cookie | [Sessions](/features/sessions) |
| Cache, locks | Redis keys `<prefix><key>` | [Cache and locks](/features/cache) |
| Jobs | Redis lists `queues:<name>` | [Queue bridge](/features/queue) |
| API tokens | `personal_access_tokens` table | [Sanctum](/features/sanctum) |
| Rate-limit counters | Redis `<prefix><key>` and `<key>:timer` | [Rate limiting](/features/rate-limit) |
| Request id and trace | `X-Laneshift-Request-Id`, `traceparent` | [Tracing](/features/tracing) |
| Maintenance state | `storage/framework/down` or the cache | [Flags and maintenance](/features/flags-maintenance) |
| Feature flags | Redis `<prefix>laneshift:feature:<name>` | [Flags and maintenance](/features/flags-maintenance) |

## Lane lifecycle

[`make:lane`](/features/make-lane) scaffolds one, [`suggest`](/features/make-lane#laneshift-suggest) tells you what to move, [shadow requests](/features/shadow) prove it matches, [`laneshift:dev`](/reference/commands#laneshift-dev) or [`compose`](/features/compose) runs the stack, and the [benchmarks](/features/bench) show what you gained.
