# Any route, any lane

Goal: any route can be served by any lane and moved back and forth at will (PHP, Rust, Go, and later Node/AdonisJS,
Ruby/Rails as peers). A framework can be the **origin** (the host app that owns login and sessions) and also a lane.

The honest limit first: the proxy can point a route anywhere, but a lane can only answer it if **someone wrote that
handler in that lane**. "Move" means "switch traffic to an implementation", never "translate code".

## Words

| Word | Meaning |
|---|---|
| lane | an HTTP server with a name and a URL. All lanes are peers to the proxy. |
| origin | the one lane that owns sessions, login and everything not moved. Default `php`. |
| stable / canary | the two sides of a canary route. Any two lanes. |
| baseline | the lane a shadow replay is compared against. |

## 1. Audit: where today is asymmetric

"Done" = fixed by the first slice (this branch).

| # | Asymmetry | Where | To remove it | State |
|---|---|---|---|---|
| 1 | Unmatched requests, pins and the default fallback are literally `php` | `proxy/proxy.go`, `pins.go`, `config.go` | top-level `origin` | Done |
| 2 | Failover only to `php` | `proxy/fallback.go`, `RouteMap::validate` | any configured lane | Done |
| 3 | Shadow baseline is always `php` | `proxy/shadow.go` | per route `shadow_lane`; canary diffs compare the two canary sides | Done |
| 4 | Canary needs one side `php` (PHP package only; the proxy never required it) | `RouteMap::validateCanary` | drop the rule | Done |
| 5 | Lane names are a closed list `rust`/`go`/`php` | `RouteMap::LANES`, `Fallback::LANES`, `Attributes\Routes` | accept any configured name | Done |
| 6 | Shadow report assumes the side named `php` is the baseline | `src/Shadow/Report.php` | read `shadow` side | Done |
| 7 | Sticky canary finds only `*_session` cookies; AdonisJS uses `adonis-session` | `proxy/canary.go` | match `-session` too; other names still need a setting | Done (suffix) |
| 8 | Writes outside `/lane/*` stay on PHP: a catch-all pin in the demo, because no lane implements them | `demo/app/Support/ServeMatrix.php` | per handler: implement the write in the lane (database, CSRF check, session needs, see 9) | Open |
| 9 | Lanes read sessions but cannot do login, logout, flash or CSRF minting. Rust/Go write only Redis sessions, and only for Inertia flash/errors. Adapter lanes are read-only | `crates/`, `go/`, adapters | a session write contract (section 3); until then these are `session-write` capabilities only the origin has | Open |
| 10 | Rust and Go helpers differ: Rust feature flags are read-only, Go writes them | `demo/lanes/PARITY.md` | the conformance suite (section 6) lists every contract item per implementation | Open |
| 11 | Code generators know `rust`/`go`: `make:lane`, `compose`, `models`, contracts codegen | `src/Commands`, `src/Compose`, `src/Contracts` | one generator entry per runtime; adapters ship their own | Open |
| 12 | `#[Lane]` and `#[Contract]` cannot set `shadow_lane` | `src/Attributes` | add the argument | Open |
| 13 | UI names lanes: console colors (unknown lanes show as grey, not broken), demo footer switch `php\|rust\|go`, canary pages, `bench` | `proxy/console.html`, `demo/`, `proxy/cmd/bench` | render from `/__laneshift/fallback` and `/__laneshift/stats` lane lists | Header switch done (every page, options from `/__laneshift/fallback`); console, hub filter, canary pages, `bench` open |
| 14 | `X-Laneshift-*` and config say `php` for a non-PHP host (both adapters export their app as `lanes.php`) | adapters | export `"origin": "rails"` with `lanes.rails` | Proxy ready; adapters to adopt |
| 15 | Only Laravel can tell the proxy what is pinned (`laneshift:export-config`) | `src/Livewire.php` | each origin exports its own `pins` | Contract below |

## 2. Config: N lanes, declared

```json
{
  "origin": "php",
  "lanes": {
    "php":   {"url": "http://127.0.0.1:8000", "capabilities": ["*"]},
    "rails": {"url": "http://127.0.0.1:3000", "capabilities": ["session-read", "cache", "database"]},
    "go":    {"url": "http://127.0.0.1:7002", "capabilities": ["session-read", "cache", "database", "queue", "sse", "websocket"]}
  },
  "routes": [{"path": "/api/*", "lane": "go", "shadow": true, "shadow_lane": "rails", "requires": ["session-read", "database"]}]
}
```

`origin`, any lane name and `shadow_lane` work today. `capabilities` and `requires` are **not implemented**; the
proxy ignores them.

## 3. Shared-state contract (what "a lane" must speak)

One contract per **origin**, implemented by every lane that sits next to it. The origin's formats win; lanes adapt.

| Capability | Requirement |
|---|---|
| `health` | `GET /__laneshift/health` -> `{"ok":true,"lane":"<name>"}` (mandatory) |
| `request` | honour `X-Forwarded-*`, adopt `X-Laneshift-Request-Id` and `traceparent` (mandatory) |
| `session-read` | decode the origin's cookie and store; report user id and CSRF secret |
| `csrf-verify` | accept exactly the tokens the origin accepts; reject everything else |
| `session-write` | write values and flash without losing keys or changing types the lane cannot decode. Login/logout/regeneration included or not claimed |
| `csrf-mint` | issue a token the origin accepts |
| `cache`, `lock` | same keys and serialization as the origin |
| `queue` | push jobs the origin's worker runs; consume jobs addressed to the lane |
| `token-auth` | the origin's API tokens (Sanctum for Laravel) |
| `maintenance`, `flags`, `ratelimit` | ARCHITECTURE §12, §18 |
| `database` | the app's database; schema owned by the origin's migrations |

Laravel's key prefixes and whether it uses `AuthenticateSession` are exported (ARCHITECTURE §3); `session-read`
includes that password check.

A lane never guesses: a value it cannot decode is an error, not an empty session.
Laravel formats are ARCHITECTURE §3-§13. Rails and AdonisJS formats are in `adapters/*/DESIGN.md`.

## 4. Capability matrix, checked before routing (next slice)

- A route declares `requires`; unsafe methods imply `csrf-verify`. A lane declares `capabilities`.
- At config load the proxy rejects any route, canary side, `shadow_lane`, failover or fallback whose lane lacks a
  required capability, naming route, lane and capability. A bad reload keeps the previous config.
- The fallback lane and live overrides serve paths no rule names, so they get a second check: a lane publishes the
  paths it implements in its health answer; the proxy refuses the override for paths outside that list and sends
  them to the origin. A request is never handed to a lane to 404.

Today, without this: `laneshift:matrix` shows the problems, and `fallback_failover` only retries 5xx, not 404.

## 5. Moving a route, in any direction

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

Every lane and adapter passes the same two layers. No new harness:

1. **Format vectors** (offline): the origin's real library generates fixtures (`vectors.json` for Rails,
   `fixtures.json` for AdonisJS, `inertia-fixtures` for Laravel); every helper library decodes them and encodes
   values the real library reads back. Negative cases are required: tampered, expired, wrong purpose.
2. **Live behaviour** (through the proxy): `laneshift:contracts:test --lanes=...` with `X-Laneshift-Force-Lane`,
   same request to every lane, compared to the origin.

An adapter must provide: `health`, `request`, an export (mode 0600, derived keys rather than the app secret where the
framework allows) with `origin`, `lanes.<origin>`, `pins` for what only it can serve, a session cookie named `*_session`
or `*-session` if sticky canary matters (there is no setting for other names yet); a list of claimed capabilities from section 3; vectors for each claim; and a
"Not supported" list. A claim without a vector does not count.

## 7. What can never move

| Thing | Why |
|---|---|
| Livewire components | live PHP objects; snapshots hydrated by PHP. Pinned in the proxy. |
| Artisan work (`down`, `route:list`, `laneshift:*` pages, migrations) | it is the Laravel application itself |
| Blade views, Eloquent observers/events/policies | not "never", but a rewrite, not a move |
| Framework equivalents (Hotwire/Turbo server rendering, Edge templates) | same: pinned to the origin unless reimplemented |
| Third-party packages' own routes (admin panels, OAuth servers) | no handler exists elsewhere |

CSRF minting and flash are movable only once `session-write`/`csrf-mint` exist and pass vectors. Login, logout,
registration and password routes are not movable: the proxy pins them to the origin.
