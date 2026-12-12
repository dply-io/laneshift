## Rails lane (ws27-demo-rails-lane)

Code: `demo/lanes/rails` (a small Rails 8.1 app) on the Laravel formats in `adapters/rails/lib/laneshift`. Optional: without Ruby >= 3.2,
`demo/run.sh` leaves the lane out of the route map and the header switch.

| what | status |
|---|---|
| health, `/__laneshift/health` | ok |
| exported demo pages, `/build`, `/shared`, `/demo/*.css\|js`, site, docs | ok (same bytes as PHP, `ServeAllParityTest`) |
| `/shop`, `/shop/{slug}`, `/cart`, `/checkout`, `/order/{id}` | rendered by Rails (`LaneParityTest`) |
| session | Laravel's: same user, cart and CSRF token. The only write is Inertia's flash data and errors |
| queue | worker for `record_event` and `fulfil_order`; pushes to every lane, and every lane can push to `rails` |
| cache, `remember`, locks, rate limit, feature flags | Laravel's own keys and values, readable both ways |
| crypt, encrypted cookies, hash, signed URLs, Sanctum-style tokens | made in one lane, accepted in the other |
| validation, resources and pagination | same bodies as PHP (`SecurityLaneParityTest`) |
| products, search, export, info, trace, logs, ping | ok |
| maintenance mode | honours `php artisan down`: its own endpoints answer 503, everything else is left to PHP |
| canary state, response-cache tags, `rcache` | ok |
| uploads, signed file links, S3 presign | ok, on Laravel's `public` and `local` disks |
| SSE, WebSocket echo, broadcast + its Pusher-protocol socket | ok (subscribers live in the lane process; no Reverb) |
| `/demo/inertia` | rendered by Rails, same page object as PHP |

Handed to PHP (307 to `/lane/php/...`, and PHP is named as the answering lane):

- `/lane/rails/widgets/inertia` (the Inertia protocol widget) and `/lane/rails/canary/failing`
- `hash/check` of an argon2 hash (no argon2 in this app)
- `validate` with an email address that is neither plainly valid nor plainly invalid
- any other `/lane/rails/...` path

Anything outside `/lane/rails/` that Rails does not serve answers 501, so the proxy retries the GET on PHP; POSTs
outside `/lane/*` are pinned to PHP.

Limits: the Rails socket only receives what Rails itself broadcasts (nothing sent from PHP, Rust or Go). The
`signature_verified` in a broadcast reply is the sender re-computing its own HMAC, as on the PHP side: no separate
receiver checks it. A session holding a PHP enum cannot be rewritten by Rails (the Inertia page would 500; the demo
stores none). The Rust and Go queue endpoints accept `rails` even when the lane was skipped; such a job waits.

## Go lane (ws15-parity-go)

All through the proxy, `X-Laneshift-Lane: go`. Same shapes as Rust/PHP. Code: `demo/lanes/go/parity.go`.

| page | go endpoint | status |
|---|---|---|
| routes | `GET /lane/go/session` (existing), `GET /lane/go/info` | ok |
| search | `GET /lane/go/search?q=&limit=` (also `/search`) | new; results identical to `/lane/php/search` |
| export | `/export/products.{csv,json}` | existing |
| shop | `/lane/go/shop`, `/cart` | existing |
| session | `/lane/go/session`, `POST /lane/go/csrf` | existing |
| cache | `/lane/go/cache`, `/cache/remember`, `POST /lock` | existing |
| queue | `POST /lane/go/queue` | existing |
| models | `GET /lane/go/products?limit=` | existing |
| sanctum | `/lane/go/round2`, `POST /tokens`, `/me`, `/me/export` | existing |
| shadow | `GET /api/v2/products?q=` and `/lane/go/api/v2/products` (no `lane` field, so diff vs PHP is data only) | new |
| canary / canary-live | `/lane/go/canary/failing`, `/demo/canary-live/hit` | existing |
| fallback | whole lane answers (`pages.go`, `shop`, `inertia`) | existing |
| rcache | `GET /lane/go/rcache/catalog` (tag `products`), `POST /lane/go/rcache/product` (needs `X-Laneshift-Demo: 1`) | new; proxy only caches it if a route entry `cache: {tags:[products]}` points at it (config, not Go) |
| bench | `GET /lane/go/products`, `/lane/go/search`, `/lane/go/ping` | existing/new; bench results are `docs/bench/results.json` (harness output, not an endpoint) |
| console | `GET /lane/go/info` (`uptime_seconds`, `down`, `flags`, request id); stats stay at proxy `/__laneshift/stats` | new |
| signed | `GET /lane/go/signed/link`, `POST /signed/verify`, `GET /signed/download/{id}`; docs widget: `GET /signed/make`, `/signed/dl/{id}` | ok |
| crypt | `POST /lane/go/crypt/encrypt`, `/decrypt`, `/crypt/cookie` (+ `GET`), `/hash/make`, `/hash/check` | ok, same names as Rust/PHP |
| validation | `POST /lane/go/validate` | existing |
| contracts | `billing.invoice.*` via `registerContracts` | existing |
| resources | `GET /lane/go/products/page?kind=`; docs widget: `GET /lane/go/resources` | ok |
| storage | `POST /lane/go/upload`, `GET /uploads`, `POST /uploads/delete`, `GET /signed/{path}`, `GET /s3/presign` | ok |
| broadcast | `POST /lane/go/broadcast`, `/broadcast/auth`, `GET /broadcast/log`, `/broadcast/ws` | ok |
| inertia | `/lane/go/inertia` | existing |
| livewire | `GET /lane/go/search` (sibling list; same CSRF header works) + `GET /lane/go/info`. Livewire itself stays PHP-pinned | new |
| ops | `GET /lane/go/flags` (alias of `/features`), `/maintenance`, `POST /maintenance/{down,up}` | flags alias new |
| doctor | `GET /__laneshift/health` + `GET /lane/go/info` | new |
| edge | `/lane/go/sse`, `/ws`, `/ping`, `/rate-limit`, `/trace`, `/logs` | existing |

Cannot be a Go lane: `livewire` components and the PHP-side parts of `ops`/`doctor`/`console`/`routes` (artisan, config export, `laneshift:top`) are PHP by nature; the Go lane answers the probe endpoints above.

# Lane parity (demo pages x lanes)

Per-lane tables: page | endpoint | status.

## Rust lane (ws15-parity-rust)

Probe every endpoint with `X-Laneshift-Demo: 1` on POSTs; the proxy sets `X-Laneshift-Lane: rust` on every `/lane/rust/*` answer.

| page | rust endpoint | status |
|---|---|---|
| routes | `GET /lane/rust/info` (lane, version, pid, uptime, db/redis/maintenance checks) | new, curl-verified |
| search | `GET /search` | existing |
| export | `GET /lane/rust/export/products.csv`, `.json` (also `/export/products.*` if the route map points there) | new, curl-verified (same columns as Go) |
| shop | `GET /lane/rust/shop`, `/shop/{slug}`, `/cart` | existing |
| session | `GET /lane/rust/session`, `POST /lane/rust/csrf` | existing |
| cache | `/lane/rust/cache`, `/cache/remember`, `POST /lock` | existing |
| queue | `POST /lane/rust/queue` | existing |
| models | `GET /lane/rust/products` | existing |
| sanctum | `/lane/rust/lab`, `tokens`, `protected`, `whoami` | existing |
| shadow | `GET /api/v2/products` (shadowed route) | existing |
| canary | `GET /lane/rust/canary/failing` (state) | new, curl-verified; the canary route itself is a route-map entry, not a lane endpoint |
| canary-live | `GET /demo/canary-live/hit` (500 while switch on), `GET/POST /lane/rust/canary/failing?on=1` | new, curl-verified; route-map canary lane is still Go until ws14 adds a rust variant |
| fallback | `GET /lane/rust/info` + exported pages fallback | info new; fallback existing |
| rcache | `GET /lane/rust/tagged`, `POST /lane/rust/tagged/forget`, `GET /lane/rust/rcache/catalog` (tag `products`), `POST /lane/rust/rcache/product` | new, curl-verified; proxy-side caching needs the two new route-map rows in `demo/config/laneshift.php` (added) and a proxy restart |
| bench | `GET /lane/rust/ping`, `/lane/rust/products` | existing |
| console | `GET /lane/rust/info`, `/lane/rust/logs`, `/lane/rust/trace` | info new, rest existing |
| edge | `/lane/rust/ping`, `sse`, `ws`, `limited`, `trace`, `logs` | existing |
| signed | `/lane/rust/signed/*` | existing |
| crypt | `/lane/rust/crypt/*`, `/hash/*` | existing |
| validation | `POST /lane/rust/validate` | existing |
| contracts | contracts_impl router | existing |
| resources | `GET /lane/rust/products/page` | existing |
| storage | `/lane/rust/upload`, `uploads`, `s3/presign` | existing |
| broadcast | `/lane/rust/broadcast*` | existing |
| inertia | `/lane/rust/inertia`, `POST /lane/rust/inertia/items` | existing |
| livewire | `GET /lane/rust/info` (`siblings` = routes this lane serves next to the Livewire page) | new, curl-verified; Livewire itself is PHP-only |
| ops | `GET /lane/rust/features` (flags, Go shape, read-only), `GET /lane/rust/maintenance`, `POST /lane/rust/maintenance/down` and `/up` (writes the same down file as `artisan down`) | new, curl-verified |
| doctor | `GET /lane/rust/info` `.checks` | new, curl-verified |

Cannot do in Rust: **feature-flag writes** (`POST /lane/go/features` equivalent). The Rust crate's `Flags` is read-only by design (PHP writes the PHP-serialized record); `/lane/rust/features` reads them instead.

# Lane parity: PHP (ws15-parity-php)

Every endpoint the Rust and Go lanes serve under `/lane/<lane>/...` is served by the PHP lane at `/lane/php/...`, native Laravel, through the real proxy (`X-Laneshift-Lane: php`).
Code: `app/Http/Controllers/LaneParityController.php`, routes `routes/widgets/lane-php.php`, test `tests/Feature/LanePhpEndpointsTest.php`.

**Conventions**
- Where Rust and Go name or shape one thing differently, PHP serves **both paths** and answers with the **union of both bodies' keys** (so a page written for either shape works).
- POSTs need `X-Laneshift-Demo: 1` (Go style) **or** a valid `X-CSRF-TOKEN` (Rust style); they are CSRF-exempt otherwise. Session POSTs elsewhere keep Laravel CSRF.
- PHP keeps no memory between requests, so the log ring, canary switch, broadcast log and upload owners live in the Laravel cache (Redis).
- `/lane/php/maintenance*` and `/lane/php/info` are excepted from maintenance mode (they stay answerable while the app is down).

| page | endpoint (PHP lane) | status |
|---|---|---|
| routes | `GET /lane/php/info` (health, version, maintenance, flags, route count), `GET /lane/php/maintenance?path=` (reports whether a secret is set, never the secret) | ok |
| search | `GET /lane/php/search` | ok (existing) |
| export | `GET /lane/php/export/products.csv`, `.../products.json` (Go: `/export/products.*`) | ok |
| shop | `GET /lane/php/shop`, `/shop/{slug}`, `/cart` | ok (existing) |
| session | `GET /lane/php/session`, `POST /lane/php/csrf` | ok (existing) |
| cache | `GET/POST /lane/php/cache`, `GET /cache/remember`, `POST /lock` | ok (existing) |
| queue | `POST /lane/php/queue` | ok (existing) |
| models | `GET /lane/php/products` | ok (existing) |
| sanctum | `POST /lane/php/tokens`, `GET /whoami`, `GET /protected?ability=` (Rust shape), `GET /me`, `GET /me/export` (Go shape, Sanctum's 401/403 messages) | ok |
| shadow | `GET /api/v2/products` (the replay target), `GET /lane/php/ping` | ok (existing) |
| canary | `GET /lane/php/ping` (the 30 % canary target of `/lane/go/ping`) | ok (existing) |
| canary-live | `GET/POST /lane/php/canary/failing?on=1\|0` and `GET /demo/canary-live/hit` (500s while failing) | ok |
| fallback | `GET /lane/php/info`; the header lane menu (cookie `laneshift_lane`) | ok |
| rcache | `GET /lane/php/tagged` (cache entry in `config/laneshift.php`), `POST /lane/php/tagged/forget` | ok (MISS then HIT verified) |
| bench | `GET /lane/php/ping`, `GET /lane/php/products` | ok (existing) |
| console | `GET /lane/php/info`, `GET /lane/php/trace`, `GET /lane/php/logs` | ok |
| signed | `GET /lane/php/signed/link`, `POST /signed/verify`, `GET /signed/download/{id}` | ok |
| crypt | `POST /lane/php/crypt/encrypt`, `/decrypt`, `/crypt/cookie` (+ `GET`), `/hash/make`, `/hash/check` | ok |
| validation | `POST /lane/php/validate` | ok (existing) |
| contracts | PHP is already a lane of the matrix (`/demo/contracts/matrix` runs php, rust, go) | ok |
| resources | `GET /lane/php/products/page` (the demo page), `GET /lane/php/resources`; `kind=length\|simple\|cursor` | ok |
| storage | `POST /lane/php/upload`, `GET /uploads`, `POST /uploads/delete`, `GET /signed/{path}`, `GET /s3/presign` (`LaneStorageController`) | ok |
| broadcast | page: `POST /lane/php/broadcast/signed`, `/signed/auth`, `GET /signed/log` (real signed sender to the rust or go receiver); parity loopback: `POST /broadcast`, `/broadcast/auth`, `GET /broadcast/log` | ok; no WebSocket |
| inertia | `GET /lane/php/inertia`, `POST /lane/php/inertia/items` (same page as `/demo/inertia`) | ok |
| livewire | pinned to PHP by design; `GET /lane/php/info` reports `livewire_pinned`; the page's lane calls use `/lane/php/search` | ok |
| ops | `GET /lane/php/features` (= Rust `flags`), `POST /features`, `GET /maintenance`, `POST /maintenance/down`, `POST /maintenance/up` (real `artisan down/up`) | ok |
| doctor | `GET /lane/php/doctor` (runs `laneshift:doctor`) | ok (existing) |
| edge | `GET /lane/php/limited` (= Go `rate-limit`, 5 per 30 s, Laravel RateLimiter), `DELETE /limited` (= `POST /rate-limit/reset`), `GET /sse`, `GET /ping`, `GET /trace`, `GET /logs` | ok except WebSocket |

## What PHP cannot do
- **WebSocket** (`/lane/php/ws`, `/lane/php/broadcast/ws`): a PHP request is a process and cannot be upgraded. Both answer `426 {"lane":"php","websocket":false,...}`. The edge page's WebSocket row and the broadcast page's live socket are Rust/Go only; SSE works in PHP.
- **Real Reverb/Pusher delivery**: no `pusher-php-server` or Reverb here, so `broadcast` signs a genuine Pusher HTTP API request (`body_md5`, `string_to_sign`, HMAC-SHA256) and verifies it in-process (`mode: "loopback"`, the same stance as Go's loopback). Channel auth (`/broadcast/auth`) returns a real Pusher `key:signature`.
- **S3 presign**: no AWS SDK installed; the SigV4 query presign is computed by hand with sample credentials unless `AWS_*` is configured (nothing is contacted, like Go's sample disk).

## Known shape differences (not PHP's)
- Rust `/s3/presign` needs a `path` query (400 without) and Go `/storage/s3` shows a labelled sample when no S3 disk has credentials; PHP answers 200 with both lanes' keys.

# Ops pages on all three lanes (ws21-pages-ops)

`/demo/{doctor,ops,routes,bench,canary,canary-live}` are exported shells (ServeMatrix::PAGES), so Rust and Go serve them; their
scripts call `/lane/<the lane that served the page>/...`.

| endpoint | php | rust | go |
|---|---|---|---|
| `GET /lane/<l>/canary/state?path=` | new | new | new |
| `POST /lane/<l>/canary/{set,promote,rollback}` `{path,percent}` + `X-Laneshift-Demo: 1` | new | new | new |
| `GET /lane/<l>/features`, `maintenance`; `POST maintenance/{down,up}` | existing | existing | existing |
| `POST /lane/<l>/features` | existing | no (crate flags are read-only) | existing |
| `GET /demo/bench/results.json` (read per request) | new | export manifest | export manifest |

Same body from all three for canary state (`lane` aside). Timestamps are unix seconds whether PHP or the proxy wrote them.

Still PHP, as pinned fragments the pages name on screen: `/demo/doctor/data` (`laneshift:doctor`), `/demo/ops/data`
(`laneshift:suggest`, `laneshift:compose`), `/demo/routes/data` (`laneshift:proxy`), and from the Rust lane also flag writes
(`/demo/ops/flags`). "Forget a flag" is PHP from every lane.

## Docs widget endpoints

`POST /lane/{php,rust,go}/widgets/inertia` (runs the posted request through that lane's Inertia engine, writes nothing) and
`GET /demo/widgets/probe` (matched by no route, so the fallback lane answers; `?down=1` makes rust/go answer 503).
`GET /lane/php/widgets/{suggest,models}` are PHP only: they are artisan commands.

The other `/lane/php/widgets/*` routes (compose, proxy, contracts, make-lane, suggest, models, flags, maintenance) are PHP-only on
purpose: they run the package's artisan generators and reference classes, which only exist in PHP.

## Fallback lane (whole site, per visitor)

With the `laneshift_lane` cookie on `rust` or `go`, that lane answers every unrouted GET: the marketing site, the docs, `/shared/*`, `/art/*`, `/build/*`, the exported demo shells and `/shop`, `/shop/{slug}`, `/cart` (rendered natively). Same content types and cache policy in all three lanes. PHP-only routes are listed with reasons in `demo/serve-matrix.md`. Checked by `tests/Feature/ServeAllParityTest.php` (`LANESHIFT_TEST_BASE=...`).

# Security demo pages (ws21-pages-security)

`/demo/signed`, `/demo/crypt`, `/demo/validation`, `/demo/resources`, `/demo/storage`, `/demo/broadcast` are one page each, exported
shells served by php, rust or go; their live calls default to the lane that rendered them. The old `-rust` and `rust-` names redirect.
Every data call is a `/lane/{php,rust,go}/...` endpoint with one shared shape, so none needs a PHP-only fragment. Test:
`tests/Feature/SecurityLaneParityTest.php`.

- Broadcasting: PHP sends (`/lane/php/broadcast/signed`) but cannot hold a WebSocket, so the receiver is rust or go; the page says so.
- Go keeps two Go-only names for the docs widgets: `/lane/go/signed/make` (+ `/signed/dl/{id}`) and `/lane/go/resources` (`lanes/go/round3a_names.go`).


## Framework pages: contracts, inertia, livewire (ws21)

Served by Rust and Go when the visitor's `laneshift_lane` cookie picks them; `tests/Feature/FrameworkPagesParityTest.php` checks all three lanes.

| page | from the lane | stays on PHP, and why |
|---|---|---|
| `/demo/contracts` | exported shell; `GET /demo/contracts/data?op=` (the JSON PHP produced at `demo:export-pages` time) | `POST /matrix` and `/break`: `laneshift:contracts:test` / `diff` are PHP tools |
| `/demo/inertia` | `GET /demo/inertia` (lane's own Inertia handler), `POST /lane/<lane>/inertia/items`, `/build/*` | `/demo/inertia/start`: creates the Laravel session |
| `/demo/livewire` | exported shell; search and CSRF calls go to the lane that built the page | `GET /demo/livewire/counter` + `/livewire/*`: PHP renders the component and signs its state for the request's origin |

## AdonisJS lane (`demo/lanes/node`)

An AdonisJS 7 app on the Laravel state, read with `adapters/adonis/package/laravel.js`. The lane key is `node`
(`X-Laneshift-Lane: node`); the header switch calls it AdonisJS. `demo/run.sh` starts it only with Node 24+ and npm,
and only then is it in the lane list.

| page or endpoint | answered by node | still answered by PHP |
|---|---|---|
| exported demo pages, static files, docs, site | yes | pinned routes, as for every lane |
| `/shop`, `/shop/{slug}`, `/cart`, `/checkout`, `/order/{id}` | rendered natively, same bytes as Blade; `node` queue worker | unknown slug (node answers 503, PHP's 404 is served) |
| session, CSRF, cache, lock, queue, rate limit, trace, logs | `/lane/node/{session,csrf,cache,cache/forget,cache/remember,lock,queue,limited,rate-limit,trace,logs}` | |
| products, search, exports, resources | `/lane/node/{products,products/page,search,api/products,api/v2/products,export/products.{csv,json}}` | |
| signed URLs, Crypt, cookies, Hash, validation | `/lane/node/{signed/*,crypt/*,hash/*,validate}` | |
| storage, S3 presign | `/lane/node/{upload,uploads,uploads/delete,signed/{path},s3/presign}` | |
| flags, maintenance, canary, response cache | `/lane/node/{features,flags,maintenance,canary/*,rcache/*,tagged}`, `/demo/canary-live/hit-node` | maintenance down/up runs `php artisan` from the lane |
| Sanctum | `/lane/node/{tokens,whoami,protected,me,me/export}` | |
| SSE, WebSocket echo, broadcasting (sender and Pusher receiver) | `/lane/node/{sse,ws,broadcast,broadcast/*}` | |
| Inertia | `/demo/inertia`, `/lane/node/inertia`, `POST .../items` | `POST /demo/inertia/items` |
| info | `/lane/node/{info,ping}` | |
| any other `/lane/node/*` | | 307 to `/lane/php/*`; the badge says php |

Not offered for node (the pages show PHP, Rust and Go only, or the Go/Rust-named variants redirect):
`/lane/node/{round3,resources,storage/*,broadcast/event,broadcast/received}`, the contracts and Inertia widgets,
Livewire, and the header art (diorama) has no node block.

Formats a lane writes (Crypt, cookies, signed URLs, queue payloads, locks, RateLimiter, session flash) are in
`adapters/adonis/package/laravel_formats.js`; `tests/Feature/NodeLaneParityTest.php` checks them against Laravel.
Signed URLs are keyed with the `APP_KEY` string as configured (`base64:...`), everything else with its decoded bytes.
