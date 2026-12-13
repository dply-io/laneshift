# Verification

Integration run on branch `tshafer/ws10-integrate` (all finished workstreams merged into one tree), macOS arm64, PHP 8.5, Go 1.26.4, Rust 1.96, Node 26, Redis 7.0.0 (DBngin).
Re-run the live checks any time: `PORT=8190 PHP_PORT=8091 ./run.sh`, then `BASE=http://localhost:8190 scripts/crawl.sh` (about 9 minutes: 460 URLs, one at a time).

## 1. Test suites and builds

| Suite | Command | Result |
|---|---|---|
| PHP package | `composer install && vendor/bin/pest` | **pass**: 45 passed, 3 skipped |
| Demo app | `cd demo && vendor/bin/phpunit` (`LANESHIFT_URL=http://localhost:8190` for the lane-parity test) | **pass**: 3 tests, 128 assertions with the stack up; the parity test skips without one |
| Rust crate | `cd crates/laneshift && cargo test --features axum` (Redis on a private port via `REDIS_URL`) | **pass**: 69 tests |
| Go module | `cd go && go test ./...` (`redis-server` on PATH) | **pass** (incl. `go/helpers`) |
| Proxy | `cd proxy && go test ./...` | **pass** (+ `cmd/bench`) |
| Demo Go lane | `cd demo/lanes/go && go vet ./... && go test ./...` | **pass** |
| Demo Rust lane | `cd demo/lanes/rust && cargo build --release` | **pass** (1 warning: unused `NaiveDate` in generated `models.rs`) |
| Docs | `cd docs && npm ci && npm run build` | **pass**, no dead links |
| Site | `cd site && npm ci && npm run build` | **pass** |

## 2. Live stack and crawl (`scripts/crawl.sh`)

`./run.sh` with proxy `:8190`, Laravel `:8091`, Rust `:7101`, Go `:7102`, Redis `:6395` (`:8090`, `:7001` and `:7002` belonged to other processes on this machine). Logged in as `demo@example.com`.
**68 passed, 0 failed.**

| Check | Result |
|---|---|
| Link crawl from `/`, `/site/`, `/demo/home`, `/docs/` | pass: 460 URLs, all 2xx/3xx |
| Every demo page renders and its lane calls are answered by the right lane (`X-Laneshift-Lane`) with real data | pass |
| Rust lane `/search`, `/lane/rust/*`; Go lane `/export/*`, `/lane/go/*` (session, products, cache, ping, sse, ws) | pass |
| `/api/v2/products` (shadowed route) served by Rust | pass |
| CSRF, shared cache, Sanctum, tracing, maintenance, feature flags (Go and Rust), edge rate limit | pass |
| `/lane/{php,rust,go}/{shop,shop/<slug>,cart}`: identical normalized HTML (`LaneParityTest`) | pass |

## 3. Features (rounds 1 and 2; round 3 is listed in the docs sidebar)

Round 1 is the core docs pages; round 2 follow ARCHITECTURE §11-§20 (and the 8 round-2 cells on the site).

| # | Feature | Demo page | Docs | Verified live |
|---|---|---|---|---|
| 1 | Route map | `/demo/routes` | features/route-map | yes |
| 2 | Lane scaffolding / install | `/demo/ops` (make:lane) | features/make-lane | page only |
| 3 | Sessions, auth, CSRF | `/demo/session` | features/sessions | yes |
| 4 | Proxy rules | `/demo/routes` | features/proxy | yes |
| 5 | Health contract | `/demo/doctor` | features/doctor | yes |
| 6 | Cache and locks | `/demo/cache` | features/cache | cache yes, locks page only |
| 7 | Queue bridge | `/demo/queue` | features/cache | page only |
| 8 | Model import | `/demo/models` | features/models | yes (`/lane/*/products`) |
| 9 | Shadow requests | `/demo/shadow` | features/shadow | yes |
| 10 | Doctor | `/demo/doctor` | features/doctor | page only |
| 11 | Sanctum tokens | `/lane/rust/lab`, `/lane/go/round2` (linked from demo home since this PR) | none | yes |
| 12 | Shared rate limiting (lane + edge) | `/demo/edge` | none | yes |
| 13 | Tracing and request ids | `/demo/edge` | none | yes |
| 14 | Maintenance mode | `/demo/ops` | none | yes |
| 15 | Feature flags | `/demo/ops` | none | Go yes, Rust no (bug 1) |
| 16 | Streaming (SSE, WebSocket) | `/demo/edge` | none | yes |
| 17 | Access log | `/demo/edge` | none | page only |
| 18 | Bench | `/demo/bench` | none | page only |
| 19 | make:lane, suggest, compose | `/demo/ops` | none | page only |

"page only" = the demo page renders with its lane calls answering, but `crawl.sh` does not drive the feature itself.

## 4. Fixed while integrating

- `demo/lanes/go/main.go`, `demo/lanes/rust/src/main.rs`: every branch's routes and state kept (helpers boot, round 2/3/3a, media, render, proxy demo routes); duplicate struct fields and the leftover pre-helpers setup removed.
- `demo/resources/views/layout.blade.php`: the shared header plus one demo sub-bar (union of every branch's pages, no duplicates); the merge had dropped `$lane`/`$sw` (every non-shop page threw). The Rust and Go lane layouts render the same header and sub-bar so the three lanes stay byte-identical.
- `LaneParityTest`: a private `get()` collided with the base class; the cart POST had no `Referer`, so PHP flashed a message the lanes cannot show.
- Rust lane feature flags read the dead Redis hash `laneshift:flags`; they now read the §18 cache entries PHP and Go use (was the only failing live check in the earlier run).
- Docs: one page per feature (widget embed once), plain `<a>` links to `/demo/*` (they live outside VitePress's base), no duplicate sidebar entries. Site: duplicate `ROUND2` block merged, round 3 cards added.
- `composer.lock` brought in sync; `scripts/crawl.sh` ignores `${...}` template literals in inline scripts; `scripts/rename-org.sh` run (no `dply-io/laneshift` left).

## 5. Open

1. **Docs for round 2 are thin**: Sanctum, rate limiting, tracing, maintenance, flags, streaming, access log, bench and `make:lane` / `suggest` / `compose` have feature pages but no per-feature widgets.
2. **Shared dev machine**: parallel workspaces start the same demo binaries and default ports (8080, 8000, 7001, 7002); use `PORT`, `PHP_PORT`, `RUST_PORT`, `GO_PORT`, `REDIS_PORT`. A stack can be killed from outside mid-run.
3. Round-3 live behaviour (canary rollback, response-cache tags, storage, broadcast) is exercised by its own test suites and demo pages rendering; `crawl.sh` does not drive those features end to end.

## 6. Landing log: `tshafer/ws10-land2` (hand merges, one at a time)

Each land: merge by hand (no keep-both on code), build, tests, live stack, `LaneParityTest`, `scripts/crawl.sh`, push. Ports `8590/8591/7591/7592/6591`.

| # | Land | Pushed | Notes |
|---|---|---|---|
| 1 | `bb4fb50` (ws4-go-b, Upload MaxSize) | n/a | already in main via #19, nothing to land |
| 2 | ws8-fallback #31 | yes | `proxy.go`: failover check first in `ModifyResponse`, fallback resolution in the no-match branch, canary and cache untouched. Also landed to main as #44 (land3). `TestPagesRender` updated to main's header-only lane nav |
| 3 | ws9-livewire #33 | yes | `proxy.go`: `MatchPinned` first, fallback in the `else`, canary after it; both `X-Laneshift-Canary` and `X-Laneshift-Pinned`, forced-lane header kept. `SuggestCommand`: `--attributes` and pinned rows. Docs entry 30. `demo/ops` pinned rows have no score (500 on main's restyled view; fixed) |
| 4 | ws9-inertia #34 | yes | Rust lane (`inertia_demo` routes merged next to `guarded`), Go lane (`newInertiaDemo`), `crates/laneshift` `pub mod inertia`, `serde_urlencoded`, PHP routes beside canary-live. Inertia is now **section 32** (29 fallback, 30 livewire, 31 contracts). Go name clashes with `validation.go` renamed (`inertiaSetPath`, `inertiaPhpFloat`, `inertiaNormJSON`). Demo livewire stays `^3.6` |

Results on the final tree: proxy tests (incl. fallback, pins, `TestLivewireStaysOnPHPThroughProxy`) pass; `go test` in `go/` and `demo/lanes/go` pass; `cargo test --features axum` in `crates/laneshift` pass; `vendor/bin/pest` 82 passed; demo phpunit incl. `LaneParityTest` (stack up) pass; docs and site build, no dead links.
Crawl: 67/68 per land; the failures were all fixed in the next commit (`/demo/ops` 500 after the livewire land; two `/docs/assets` 404s caused by rebuilding docs while the crawl ran).
Browser pass (Playwright, headless Chrome, 144 pages: docs, site, demo, lanes): console errors fixed in this run: `/lane/go/round2` `Response.clone()` (re-applied from #43). Remaining by design: `/docs/features/validation*` widgets POST an invalid sample to `/lane/rust/validate` and show the real 422, which Chrome logs as a failed resource.
The random `Hydration completed but contains mismatches` warnings (1-4 pages per run) came from the shared `header.js` / `demo-menu.js` editing the docs header while Vue was still hydrating it; the docs now load `header.js` in `onMounted`.
Also regenerated: `site/public/shared/demo-pages.json` and `site/public/art/demo-iso.svg` (the demo menu tests check them). Lane renderers do not load the UI kit assets (the Blade layout does not either since 1b4f879).

## 7. Subresources (`/art/icons.svg` 404)

`scripts/crawl.sh` now follows everything a browser would fetch from HTML, CSS and SVG: `href`/`src` (incl. `<use href>` and icons), `srcset`, `og:image`/`twitter:image`, CSS `url()`; it seeds `/shop`, `/cart`, `/lane/*` renders and `/art/icons.svg`, and each failure names the referring page. `scripts/browser-pass.mjs` (headless Chrome, `npm i playwright-core`) fails on console errors and warnings, page errors, failed requests and any 4xx/5xx subresource, so it also sees JS-built URLs. Only allowed finding: the validation and resources docs widgets POST an invalid sample and show the real 422.
Found by these: relative links `php` / `rust` on `/demo/resources-rust` (false positive from JS `url('php')`, extractor fixed); the hydration race above.
