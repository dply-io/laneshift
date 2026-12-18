# Limits

What laneshift does not do, and what must be true for a feature to work. Each line links to the page it comes from. The page has the detail.

## The five that bite most

- Lanes must start with the same `APP_KEY` and `REDIS_URL` as Laravel. `export-config` does not write them. [Quick start](/quick-start#before-you-start)
- Run `laneshift:export-config` again after you change a route, `REDIS_DB`, `REDIS_CACHE_DB`, a Redis connection or the session settings. [Quick start](/quick-start#before-you-start)
- Lanes read the `redis`, `database`, `file` and `cookie` session stores. `array`, `dynamodb` and `memcached` are not supported. `file` needs a shared filesystem. [Compatibility](/compatibility#sessions)
- A `CACHE_PREFIX` or `REDIS_PREFIX` override must match Laravel's, in every lane and in the proxy. [Compatibility](/compatibility#cache)
- Middleware does not follow a route to a lane. Carry over what the PHP route had. [Move a route](/move-a-route#_3-implement-it-in-the-lane)

Everything else is below, one section per feature.

## Quick start

- Needs PHP 8.3+, Laravel 12 or 13 (PHP 8.6 with Laravel 13 only), a `redis`, `database`, `file` or `cookie` session driver, and Go to build the proxy. A Rust lane needs Rust 1.94 or newer. [Quick start](/quick-start)
- Lanes must start with the same `APP_KEY` and `REDIS_URL` as Laravel. `export-config` does not write them. [Quick start](/quick-start#before-you-start)
- Run `laneshift:export-config` again after you change a route, `REDIS_DB`, `REDIS_CACHE_DB`, a Redis connection or the session settings. [Quick start](/quick-start#before-you-start)
- `laneshift-proxy` must be built and on your `PATH`. [Commands](/reference/commands)

## Move a route

- Move one route at a time. Do not rewrite and cut over in one step. [Move a route](/move-a-route)
- Middleware does not follow the route. Carry over what the PHP route had. [Move a route](/move-a-route#_3-implement-it-in-the-lane)
- Writes (POST/PUT/DELETE) are never shadowed. [Move a route](/move-a-route#_6-cut-over)
- Every lane must answer `GET /__laneshift/health` with `{"ok":true,"lane":"<name>"}`. [Move a route](/move-a-route#what-the-proxy-adds)

## Send work

- Jobs and cache values go from any side to any other. Only Laravel logs people in, except on a [Laravel Rust or Go lane](#laravel-rust-and-go-lanes). [Send work](/send-work)
- One lane cannot listen for another lane's events. [Send work](/send-work)
- The examples need the PHP `redis` extension and a Redis server on `127.0.0.1:6379`. [Send work](/send-work#set-up)

## Route map

- A route's `lane` must be `rust` or `go`, and it must exist under `lanes`. [Route map](/features/route-map)
- A route's `rate_limit` needs integer `max` and `window`. [Rate limiting](/features/rate-limit#at-the-edge-in-the-proxy)

## Dev server

- `laneshift:dev` only starts lanes that a route, a canary or `fallback_lane` names. [Dev server](/features/dev)

## New lanes: scaffold and suggest

- The scaffolds use only the standard library (and `serde_json` for Rust). Switch to the `laneshift` crate or the Go module when you need sessions, queues or an async server. [New lanes](/features/make-lane#starter-lanes)
- `kind` is `rust` or `go`. `name` is lowercase letters, digits, `-` or `_`. `--route` is a prefix ending in `/*`. [New lanes](/features/make-lane#laneshift-make-lane)
- `laneshift:suggest` is a heuristic, not a verdict. Without shadow data every read-only route looks about the same. [New lanes](/features/make-lane#laneshift-suggest)

## Proxy rules

- The Caddy, Nginx and Traefik snippets cannot do shadow requests. [Proxy rules](/features/proxy#caddy-nginx-traefik)
- Glob `*` crosses `/`: `/api*` also matches `/apiary`. Use `/api/*`. [Compatibility](/compatibility#other)
- The proxy sets `X-Forwarded-*`. Configure Laravel's trusted proxies so URL generation uses the public host. [Compatibility](/compatibility#other)

## Shared sessions, auth, CSRF

- Lanes read the `redis`, `database`, `file` and `cookie` stores. `array`, `dynamodb` and `memcached` are not supported. [Compatibility](/compatibility#sessions)
- `file` sessions need a filesystem that PHP and every lane share, with write access. A lane on another disk cannot see the login. [Sessions](/features/sessions#which-session-stores-work)
- `cookie` sessions must fit in a browser cookie (about 4 KB), and a copy of an old cookie works until it expires, even after logout. [Sessions](/features/sessions#which-session-stores-work)
- A visitor who only uses lane pages does not extend a `database`, `file` or `cookie` session by reading it. [Sessions](/features/sessions)
- The `database` store also needs `DATABASE_URL`. [Sessions](/features/sessions)
- A lane needs the same `APP_KEY` and any `APP_PREVIOUS_KEYS`. Rotating keys in only one place logs everyone out of the lane. [Compatibility](/compatibility#sessions)
- `SESSION_PATH` and `SESSION_DOMAIN` must cover the lane routes. [Compatibility](/compatibility#sessions)
- With `AuthenticateSession`, the password check is one query per logged-in request and needs `DATABASE_URL`. [Sessions](/features/sessions)
- Lanes built on the laneshift crate or Go module do not log anyone in or out on their own. Keep login, registration and password routes on Laravel. The exception is a [Laravel Rust or Go lane](#laravel-rust-and-go-lanes). [Sessions](/features/sessions#login-and-logout-stay-in-laravel)

## Laravel Rust and Go lanes

- `SESSION_ENCRYPT` must be off, and the session driver `redis` or `database`. [Laravel Rust and Go](/features/laravel-frameworks#limits)
- The framework's own "remember me" stays off; the adapter's middleware honours and sets PHP's remember cookie. [Remember me](/features/laravel-frameworks#remember-me)
- These frameworks read the app's environment too: `LOG_CHANNEL=stack` and `DB_CONNECTION=sqlite` stop them at boot. [Compatibility](/compatibility#the-lane-s-environment)
- Laravel Rust needs Rust 1.99, and every `sqlx` in the app must be 0.9. Laravel Go needs Go 1.27.
- Tested with version 0.4.0 of both frameworks.

## Cache, locks and queues

- Laravel's cache store must be Redis. [Cache](/features/cache)
- Laravel's queue must use Redis. [Cache](/features/cache#queue-bridge)
- Give lane jobs their own queue that your PHP workers do not read. A plain `queue:work` will not know how to run them. [Cache](/features/cache#queue-bridge), [Compatibility](/compatibility#queue-and-failed-jobs)
- A lane worker needs `DATABASE_URL` (`database.url` in Rust) for `failed_jobs`. [Cache](/features/cache#queue-bridge)
- `failed_jobs` must have `uuid, connection, queue, payload, exception, failed_at`. Tables made before Laravel 8 lack `uuid`, and `doctor` fails until you add it. [Compatibility](/compatibility#queue-and-failed-jobs)
- Cache values are PHP-serialized. Caching a PHP object that a lane cannot decode is an error. Cache scalars and arrays when sharing. [Compatibility](/compatibility#cache)
- A `CACHE_PREFIX` or `REDIS_PREFIX` override must match Laravel's. [Compatibility](/compatibility#cache)
- Redis keys are `<connection prefix><cache prefix><key>`. Go and the proxy use the single prefix you give them, so include the connection prefix. [Compatibility](/compatibility#other)

## Response cache

- Only `GET`/`HEAD` with status 200 are stored. `HEAD` can be served from an entry but never fills one. [Response cache](/features/response-cache#gotchas)
- Never cached: a `GET`/`HEAD` with a body, requests with any cookie or a credential-looking header (unless `vary` lists it) or `Cache-Control: no-cache`/`no-store`, and websocket and SSE requests. [Response cache](/features/response-cache#gotchas)
- Never cached: answers with `Set-Cookie`, `Content-Encoding`, `Cache-Control: private` or `no-store`, an unlisted `Vary`, an event stream, or a body over 1 MiB. [Response cache](/features/response-cache#gotchas)
- A cacheable PHP route must not start a session, or Laravel sets a cookie and nothing is cached. [Response cache](/features/response-cache#gotchas)
- The cache store must be Redis. [Response cache](/features/response-cache#gotchas)
- `cache.ttl` is required and must be greater than 0. [Response cache](/features/response-cache#config)
- The cache prefix must be identical in the proxy and the lanes. [Response cache](/features/response-cache#config)
- `export-config` writes only `ttl`, `vary` and `tags`. Add `stale` to `config.json` by hand. The next export loses it. [Response cache](/features/response-cache#gotchas)
- `laneshift:cache:forget --all` uses `KEYS`. It is for operators, not request paths. [Response cache](/features/response-cache#gotchas)

## Shadow, canary and fallback

- Shadow replays GET and HEAD only. Writes are never replayed. [Shadow](/features/shadow#how-shadowing-compares), [Compatibility](/compatibility#other)
- Only `shadow: true` routes shadow, and the replay always goes to PHP. [Shadow](/features/shadow#how-the-fallback-lane-works)
- A canary lane receives the original request unchanged, so both sides must answer the route's path. [Shadow](/features/shadow#how-the-canary-works)
- A rollback counts only requests the canary lane answered. [Shadow](/features/shadow#how-the-canary-works)
- A route that names a lane always keeps it. The fallback only decides what is left. [Shadow](/features/shadow#how-the-fallback-lane-works)
- A `404` is not a failover. Only 5xx and connection errors are. Writes are never retried. [Shadow](/features/shadow#how-the-fallback-lane-works)
- A failover still counts as an error for the lane that failed, in `/__laneshift/stats`, the console and `laneshift:top`, although the visitor gets PHP's page. A forced lane fails over too: assert `X-Laneshift-Failover`. [Shadow](/features/shadow#failover-in-tests-and-in-the-numbers)
- Opt in to the lane cookie only when every unmatched route is safe to serve from any lane. A visitor can set any cookie. [Shadow](/features/shadow#how-the-fallback-lane-works)

## Feature flags and maintenance mode

- Flags need a Redis cache store. The flag store must be Redis for lanes to see it. [Flags](/features/flags-maintenance#feature-flags)
- The cache prefix must match. [Flags](/features/flags-maintenance#flags-in-code)
- Guests are only ever on at 100%. Percentage rollouts need a user id. [Flags](/features/flags-maintenance#flags-in-code)
- Flags written by hand are valid but do not show in `laneshift:flags list`. [Flags](/features/flags-maintenance#flags-in-code)
- An unreadable maintenance payload fails closed (503). [Maintenance](/features/flags-maintenance#maintenance-mode)

## Shared rate limiting

- Go's `ClientIP(r)` reads `X-Forwarded-For` only when the peer is a trusted proxy. The default is loopback. [Rate limiting](/features/rate-limit#client-ip)
- `--cache-prefix` and `rate_limit.prefix` are the cache prefix only. The proxy, Go and Rust add the connection prefix from the export. [Rate limiting](/features/rate-limit#at-the-edge-in-the-proxy)
- `rate_limit.default` applies only to requests that match a route. PHP-fallback traffic is not limited by the proxy. [Rate limiting](/features/rate-limit#at-the-edge-in-the-proxy)
- The edge limit is off until you add `rate_limit` to the route map. [Rate limiting](/features/rate-limit#at-the-edge-in-the-proxy)

## Sanctum token auth

- The exporter does not write a `sanctum` section yet. Set it in code, because `export-config` rewrites a hand-edited `config.json`. [Sanctum](/features/sanctum#configuration)
- A token gives a user only when `tokenable_type` equals the configured user model. Tokens for other models never count as a user in Rust. [Sanctum](/features/sanctum), [Sanctum](/features/sanctum#sessions-and-tokens-together)
- In Go the session fallback is off until you set `s.Sessions` and `s.StatefulDomains`. Unsafe methods also need a valid CSRF token. [Sanctum](/features/sanctum#sessions-and-tokens-together)
- Lanes read timestamps in `app.timezone` from the export (a raw Go `Sanctum` needs `Location`). [Sanctum](/features/sanctum#sessions-and-tokens-together), [Compatibility](/compatibility#other)

## Signed URLs, Crypt and Hash

- A signature over `http://` does not verify against `https://`. Behind the proxy, trust `X-Forwarded-Proto` and `X-Forwarded-Host`. [Signed URLs](/features/signed-urls#signed-url-gotchas)
- `Expired` needs a correct signature first. A tampered link is always `Invalid`. [Signed URLs](/features/signed-urls#signed-url-gotchas)
- A link signed without the host (`absolute: false`) signs only path and query. [Signed URLs](/features/signed-urls#relative-links)
- Do not expose an open encrypt or decrypt endpoint on the real `APP_KEY`. [Signed URLs](/features/signed-urls#crypt-and-hash-gotchas)

## Storage and Broadcasting

- Rust takes the extension and stored type from the file's content (png, jpg, gif, webp, pdf, zip, txt). Anything else gets no extension. [Storage](/features/storage#accept-an-upload)
- Only `private-` and `presence-` channels are authorised. Channel names must match `[-a-zA-Z0-9_=@,.;]+`, 164 chars max. [Storage](/features/storage#authorise-a-private-or-presence-channel)
- A local disk's signed URL covers the path and query, not the host. [Storage](/features/storage#gotchas)
- In Go, private local disks need a valid, unexpired signature. [Storage](/features/storage#temporary-urls)

## SSE and WebSocket passthrough

- Only a single `Upgrade: websocket` request without a body is tunnelled. Other `Upgrade` values get `400`. [Streaming](/features/streaming#do-this)
- A WebSocket handshake needs a `101` from the lane. A non-101 answer is relayed as a normal response. [Streaming](/features/streaming#do-this)
- The proxy does not look inside a tunnel. Cookies and CSRF are checked once, on the handshake, by your lane. [Streaming](/features/streaming#full-examples)
- `--stream-idle-timeout` closes a stream with no bytes. The default is `5m`, and `0` means never. [Streaming](/features/streaming#try-it)
- The Go standard library has no WebSocket server. Use a library that does RFC 6455. [Streaming](/features/streaming#full-examples)

## Livewire stays on PHP

- Livewire traffic is pinned to PHP: `/livewire*/update`, `upload-file`, `preview-file/*`, Livewire's JavaScript and, in Livewire 4, the `js/` and `css/` routes of single-file components. A route-map rule cannot move it. [Livewire](/features/livewire#what-is-pinned-and-why)
- A Blade page that embeds a Livewire component is an ordinary route. You list it yourself. [Livewire](/features/livewire#the-one-case-that-is-yours)
- Lanes cannot dispatch Livewire events or push into a component. File uploads stay on PHP. [Livewire](/features/livewire#not-covered)

## Inertia protocol

- Not implemented: DevTools, `Inertia::broadcastProps`, `withoutSsr` path lists, the SSR bundle check, `throw_on_error` and the `SsrRenderFailed` event. [Inertia](/features/inertia#not-implemented)
- Scroll and live props take explicit page numbers, channels and event names; lanes cannot read them from a paginator or a PHP event class. [Inertia](/features/inertia#scroll-props)
- `config/inertia.php` is not read by lanes. [Inertia](/features/inertia#settings)
- The previous-url store covers Inertia visits only, not full page loads. [Inertia](/features/inertia#settings)
- Session writes work with the `redis`, `file` and `cookie` drivers. With the database driver reads work and writes return an error. The cookie driver needs `flash_to` / `commit_to` (Rust) or `SessionState.WriteFlash` / `Commit` (Go). [Inertia](/features/inertia#session-flash-and-errors)
- `X-Inertia-Version` is compared on GET only. [Inertia](/features/inertia#protocol)
- Run the lane from your Laravel app folder, so it finds `public/build/manifest.json`. [Inertia](/features/inertia)

## API resources and pagination

- `paginate` takes only the current page's rows and the total. It does not slice for you. [Resources](/features/resources#gotchas)
- Simple and cursor pagination skip the total. Fetch `per_page + 1` rows. [Resources](/features/resources#simple-and-cursor-pagination)

## Model import

- Generated files are overwritten on each run. Do not edit them. [Models](/features/models)

## Typed endpoints and lane attributes

- HTTP and JSON only. No protobuf, no Connect, no gRPC. [Contracts](/features/contracts#honest-limits)
- Path and query fields are scalars or enums. Lists and nested objects travel only in the JSON body. [Contracts](/features/contracts#honest-limits)
- A response class and a request class cannot be the same class. A type name must be unique across descriptions. [Contracts](/features/contracts#honest-limits)
- `X-Laneshift-Force-Lane` works only when `allow_force_lane` is `true` (default false), the peer is loopback and the request has no forwarding headers. [Contracts](/features/contracts#contracts-test)
- `laneshift:doctor` warns, and does not fail, about conflicting lane attributes. [Contracts](/features/contracts#lane-attributes-part-a)

## Tracing and JSON logs

- The scaffolded lanes from `make:lane` do not include tracing. [Tracing](/features/tracing#json-logs)
- `export-config` does not write the tracing section. Set the environment variables. [Tracing](/features/tracing#opentelemetry-export)

## Live console

- With no token it is closed, unless the proxy runs with `--console-local` (`laneshift:dev` does): then only loopback peers asking for a loopback `Host` can open it. A request with `X-Forwarded-For`, `Forwarded`, `X-Forwarded-Host` or `X-Real-IP` is refused even from loopback. [Console](/features/console#access-rules-in-detail)
- `/stats` and `/stream` never accept the token in the URL. [Console](/features/console#access-rules-in-detail)

## Docker compose

- Lanes only get the variables the compose file lists. Add `APP_KEY`, `CACHE_PREFIX`, `SESSION_DRIVER` and `DATABASE_URL` by hand. [Compose](/features/compose#try-it)
- The cache prefix must be the same in every lane. [Compose](/features/compose#try-it)
- Existing files are never overwritten without `--force`. [Compose](/features/compose#try-it)

## Benchmarks

- You need the proxy, the lanes and one endpoint that exists in each lane. The route map must send `/lane/{lane}/products` to the matching lane. [Benchmarks](/features/bench#full-run)

## Doctor, health and troubleshooting

- `laneshift:doctor` fails when a rule with a non-PHP lane overlaps a Livewire pin. [Livewire](/features/livewire#doctor-and-suggest)
- `--cache-prefix` must be Laravel's `cache.prefix` alone, so edge and PHP limits share a counter. [Doctor](/features/doctor#troubleshooting)

## Rust API and Go API

- Rust `Ctx`, `Auth` and `Csrf` need `web()` / `web_api()` upstream. `sanctum()` and `throttle()` need the session layer outside them. [Helpers](/reference/helpers)
- Rust helpers read Redis lazily. With no `REDIS_URL`, calls return a config error. [Helpers](/reference/helpers)
- In Go the database only opens when a SQL driver is linked in or you pass `helpers.WithDB(db)`. Without one, `app.Sanctum()` answers 500. [Helpers](/reference/helpers)
- In Rust, release a lock on every path. [Helpers](/reference/helpers)
