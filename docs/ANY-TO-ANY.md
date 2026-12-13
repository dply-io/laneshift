# Lane contract

What a Rust or Go lane beside Laravel has to speak, and what stays on Laravel. (The file keeps its old name because
code and other documents point to its section numbers.)

## Words

| Word | Meaning |
|---|---|
| lane | an HTTP server with a name and a URL. All lanes are peers to the proxy. |
| stable / canary | the two sides of a canary route. Any two lanes. |
| baseline | the lane a shadow replay is compared against. |

## 1. Open gaps

| # | Gap | Where | To close it |
|---|---|---|---|
| 8 | Writes outside `/lane/*` stay on PHP: a catch-all pin in the demo, because no lane implements them | `demo/app/Support/ServeMatrix.php` | per handler: implement the write in the lane (database, CSRF check, session needs, see 9) |
| 9 | Lanes read sessions but cannot do login, logout or CSRF minting. Rust/Go write only Redis sessions, and only for Inertia flash/errors | `crates/`, `go/` | a session write contract (section 3); until then these are `session-write` capabilities only Laravel has |
| 10 | Rust and Go helpers differ: Rust feature flags are read-only, Go writes them | `demo/lanes/PARITY.md` | the conformance suite (section 6) lists every contract item per implementation |
| 11 | Code generators know `rust`/`go`: `make:lane`, `compose`, `models`, contracts codegen | `src/Commands`, `src/Compose`, `src/Contracts` | one generator entry per runtime |
| 12 | `#[Lane]` and `#[Contract]` cannot set `shadow_lane` | `src/Attributes` | add the argument |
| 13 | UI names lanes: console colors (unknown lanes show as grey, not broken), canary pages, `bench` | `proxy/console.html`, `demo/`, `proxy/cmd/bench` | render from `/__laneshift/fallback` and `/__laneshift/stats` lane lists |

## 2. Config: N lanes, declared

```json
{
  "lanes": {
    "php":  {"url": "http://127.0.0.1:8000", "capabilities": ["*"]},
    "rust": {"url": "http://127.0.0.1:7001", "capabilities": ["session-read", "cache", "database"]},
    "go":   {"url": "http://127.0.0.1:7002", "capabilities": ["session-read", "cache", "database", "queue", "sse", "websocket"]}
  },
  "routes": [{"path": "/api/*", "lane": "go", "shadow": true, "shadow_lane": "rust", "requires": ["session-read", "database"]}]
}
```

Lane names and `shadow_lane` work today. `capabilities` and `requires` are **not implemented**; the
proxy ignores them.

## 3. Shared-state contract (what "a lane" must speak)

One contract, implemented by every lane that sits next to Laravel. Laravel's formats win; lanes adapt.

| Capability | Requirement |
|---|---|
| `health` | `GET /__laneshift/health` -> `{"ok":true,"lane":"<name>"}` (mandatory) |
| `request` | honour `X-Forwarded-*`, adopt `X-Laneshift-Request-Id` and `traceparent` (mandatory) |
| `session-read` | decode Laravel's cookie and store; report user id and CSRF secret |
| `csrf-verify` | accept exactly the tokens Laravel accepts; reject everything else |
| `session-write` | write values and flash without losing keys or changing types the lane cannot decode. Login/logout/regeneration included or not claimed |
| `csrf-mint` | issue a token Laravel accepts |
| `cache`, `lock` | same keys and serialization as Laravel |
| `queue` | push jobs Laravel's worker runs; consume jobs addressed to the lane |
| `token-auth` | Sanctum API tokens |
| `maintenance`, `flags`, `ratelimit` | ARCHITECTURE §12, §18 |
| `database` | the app's database; schema owned by Laravel's migrations |

Laravel's key prefixes and whether it uses `AuthenticateSession` are exported (ARCHITECTURE §3); `session-read`
includes that password check.

A lane never guesses: a value it cannot decode is an error, not an empty session.
Laravel formats are ARCHITECTURE §3-§13.

## 4. Capability matrix, checked before routing (next slice)

- A route declares `requires`; unsafe methods imply `csrf-verify`. A lane declares `capabilities`.
- At config load the proxy rejects any route, canary side, `shadow_lane`, failover or fallback whose lane lacks a
  required capability, naming route, lane and capability. A bad reload keeps the previous config.
- The fallback lane and live overrides serve paths no rule names, so they get a second check: a lane publishes the
  paths it implements in its health answer; the proxy refuses the override for paths outside that list and sends
  them to Laravel. A request is never handed to a lane to 404.

Today, without this: `laneshift:matrix` shows the problems, and `fallback_failover` only retries 5xx, not 404.

## 5. Moving a route

1. Write the handler in the target lane.
2. `php artisan laneshift:matrix` - check nothing blocks it (`port`, `rewrite:` or `no:`; the reasons are read from
   controller source, so a helper it calls is not seen).
3. Shadow: keep `lane` on the current server, or point it at the new one with `shadow_lane` set to the old one.
   Only GET/HEAD are replayed.
4. Canary: `{"lane": "rust", "canary": {"percent": 5, "lane": "go", "rollback": {...}}}`. With `shadow: true`,
   canary requests are diffed against the stable lane.
5. Promote by changing `lane`. Moving back is the same edit reversed; nothing is one-way.

Writes cannot be shadowed. Canary a write only when both sides are idempotent or share the database correctly.

## 6. Conformance suite

Every lane passes the same two layers. No new harness:

1. **Format vectors** (offline): Laravel generates fixtures (for example `inertia-fixtures`); the Rust and Go libraries
   decode them and encode values Laravel reads back. Negative cases are required: tampered, expired, wrong purpose.
2. **Live behaviour** (through the proxy): `laneshift:contracts:test --lanes=...` with `X-Laneshift-Force-Lane`,
   same request to every lane, compared to PHP.

## 7. What can never move

| Thing | Why |
|---|---|
| Livewire components | live PHP objects; snapshots hydrated by PHP. Pinned in the proxy. |
| Artisan work (`down`, `route:list`, `laneshift:*` pages, migrations) | it is the Laravel application itself |
| Blade views, Eloquent observers/events/policies | not "never", but a rewrite, not a move |
| Third-party packages' own routes (admin panels, OAuth servers) | no handler exists elsewhere |

CSRF minting and flash are movable only once `session-write`/`csrf-mint` exist and pass vectors. Login, logout,
registration and password routes are not movable: the proxy pins them to Laravel.
