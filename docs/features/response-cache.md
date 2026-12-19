# Response cache

The proxy keeps a copy of a page and answers the next visitor without calling your app. Use it for public pages that are slow to build and change rarely.

::: info At a glance
- **Does:** lets the proxy keep a copy of a page and answer the next visitor without calling your app.
- **Need it when:** a public page is slow to build and rarely changes.
- **Start with:** turn it on for a route, then `php artisan laneshift:export-config`, see [Cache a route](#cache-a-route).
:::

## Set it up in 5 minutes

1. Preview, which writes nothing: `php artisan laneshift:add response-cache --dry-run`
2. Apply it: `php artisan laneshift:add response-cache`. It adds one rule to `routes` in `config/laneshift.php`, runs `laneshift:export-config`, and sets `CACHE_STORE=redis` in `.env`:

   ```text
   ['path' => '/lane-demo/response-cache/*', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['demo']]]
   ```

   A new Laravel app ships with `CACHE_STORE=database`. The command will not change a value you set, so it says so and stops; run it with `--force` to switch to Redis (which must be running). Use `--route=/catalog` for your real page.
3. Check it: `php artisan laneshift:routes` prints

   ```text
   +---+-----------------------------+---------+------+----------------------------------+--------+
   | # | path                        | methods | lane | options                          | source |
   +---+-----------------------------+---------+------+----------------------------------+--------+
   | 1 | /lane-demo/response-cache/* | *       | php  | cache={"ttl":60,"tags":["demo"]} | config |
   +---+-----------------------------+---------+------+----------------------------------+--------+
   ```

   The page itself must still be public (no cookie, no `private`); see below.
4. Undo: delete that line from `routes`, run `php artisan laneshift:export-config`, and set `CACHE_STORE` back in `.env`.

## Do this

First: [Before you start](/quick-start#before-you-start). The cache lives in Redis, so also set `CACHE_STORE=redis` in `.env` and start the proxy with the same `REDIS_URL` as Laravel (`laneshift:dev` does).

Turn it on for a route, then run `php artisan laneshift:export-config`:

```php
// config/laneshift.php, in 'routes'
['path' => '/catalog', 'lane' => 'php', 'cache' => ['ttl' => 60, 'tags' => ['products']]],
```

The route itself must be cacheable. The proxy only keeps an answer that is public: no cookie, no `Set-Cookie` and no `Cache-Control: private` or `no-store`. Laravel sends `Cache-Control: no-cache, private` and sets session cookies unless you say otherwise, so a PHP route needs both of these, and a Rust or Go route only needs to not set a cookie:

::: code-group
```php [PHP]
// routes/web.php
Route::get('/catalog', fn () => response()->json(['products' => Product::all()])
    ->header('Cache-Control', 'public, max-age=60'))   // not private
    ->withoutMiddleware('web');                         // no session, so no cookie
```
```rust [Rust]
use axum::{routing::get, Json, Router};
use serde_json::json;

fn routes() -> Router {
    // no cookie, no Cache-Control: private, so the proxy may keep it
    Router::new().route("/catalog", get(|| async { Json(json!({ "products": [1, 2, 3] })) }))
}
```
```go [Go]
mux.HandleFunc("GET /catalog", func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"products": []int{1, 2, 3}})
})
```
:::

When the data changes, drop the copies:

::: code-group
```php [PHP]
Laneshift\Cache::forgetTag('products');
```
```rust [Rust]
ls.response_cache()?.forget_tag("products").await?;
```
```go [Go]
rdb, _ := cfg.NewRedis()
laneshift.NewResponseCacheFromConfig(rdb, cfg).ForgetTag(ctx, "products")
```
:::

## Check it works

```bash
for i in 1 2; do curl -si http://127.0.0.1:8080/catalog | grep -iE '^(x-laneshift-cache|\{)'; done
```

```text
X-Laneshift-Cache: MISS
{"lane":"php","at":"175032309735583"}
X-Laneshift-Cache: HIT
{"lane":"php","at":"175032309735583"}
```

The first call says `MISS`, the second `HIT`, and the second body is the stored copy (same `at`, and PHP never ran). `BYPASS` means the answer could not be cached. The usual causes are Laravel's default `Cache-Control: no-cache, private` and a cookie on the request. The full list is below.

Drop the copies and look again:

```bash
php artisan laneshift:cache:forget --tag=products
```

```text
Forgot tag 'products': 1 cached responses removed.
```

The next request says `MISS` again. `php artisan laneshift:cache:forget` with neither `--tag` nor `--all` prints `Give exactly one of --tag=<name> or --all.` To see what the proxy counts, `php artisan laneshift:top --once` has a `cache hit` column per route.

::: warning Common mistakes
- **Every request says `BYPASS`** — a cookie or credential header, `Set-Cookie`, or a body over 1 MiB stops caching. [Gotchas](#gotchas)
- **A PHP route never caches** — it starts a session and Laravel sets a cookie, or it answers `Cache-Control: no-cache, private`. Use `->withoutMiddleware('web')` and `->header('Cache-Control', 'public, max-age=60')` as in the example above. [Gotchas](#gotchas)
- **`laneshift canary/response cache need the Redis cache store`** — `CACHE_STORE` is not `redis`. Set it in `.env`.
- **The route is cached but a new `ttl` or tag does nothing** — run `php artisan laneshift:export-config` again; the proxy picks the new config up within a few seconds without a restart.
- **`forget_tag` finds nothing** — a prefix mismatch. Re-run `export-config` and look for a stray `CACHE_PREFIX` or `REDIS_PREFIX`. [Gotchas](#gotchas)
:::

## Try it

Load the cached catalog a few times and watch `X-Laneshift-Cache` go from `MISS` to `HIT`, then update a product and see the tag forgotten.

<TryIt>

<ResponseCache/>

</TryIt>

:::: details How it matches Laravel

The proxy can keep a copy of a route's response in Redis and answer repeat requests without calling any lane. When the data changes, you drop the copies by tag, from PHP or from a Rust or Go lane. Use it for public pages that are expensive to build and change rarely.

### Cache a route

Add a `cache` option to the route in `config/laneshift.php`, then run `php artisan laneshift:export-config`. A PHP route (`lane => 'php'`) can be cached too.

```php
['path' => '/catalog', 'lane' => 'php', 'cache' => [
    'ttl'  => 60,                      // seconds, required, > 0
    'vary' => ['Accept-Language'],     // request headers that are part of the key
    'tags' => ['products'],            // tags every entry of this route gets
]],
```

The client sees `X-Laneshift-Cache: HIT`, `MISS`, `BYPASS` or `STALE`.

### Tag a response

Routes can set static `tags`. A lane can also tag one response by itself with the `X-Laneshift-Cache-Tags` header (comma separated). The proxy strips it before the client sees it, and merges it with the route's tags.

::: code-group
```php [PHP]
return response()->json($data)->header('X-Laneshift-Cache-Tags', 'products,product:42');
```
```rust [Rust]
// res: the axum Response you are building
laneshift::rcache::tag_response(res.headers_mut(), &["products", "product:42"]);
```
```go [Go]
// before WriteHeader; empty tags and commas inside a tag are dropped
laneshift.SetCacheTags(w.Header(), "products", "product:42")
```
:::

### Invalidate a tag

Deleting is one Lua script (`SMEMBERS`, `DEL` each entry, `DEL` the set), so readers never see half an invalidation. It returns how many entries the tag held.

::: code-group
```php [PHP]
$product->update($data);
$removed = Laneshift\Cache::forgetTag('products');   // int
```
```bash [Artisan]
php artisan laneshift:cache:forget --tag=products
php artisan laneshift:cache:forget --all     # operators only: uses KEYS
```
```rust [Rust]
let removed: u64 = ls.response_cache()?.forget_tag("products").await?;   // ls: &Laneshift
```
```go [Go]
rdb, _ := cfg.NewRedis()
rc := laneshift.NewResponseCacheFromConfig(rdb, cfg)   // prefix = cfg.Cache.Prefix
removed, err := rc.ForgetTag(ctx, "products")          // int64
```
:::

There is no `laneshift:cache:forget` equivalent in the helpers layer; use the calls above.

### Serve stale on errors

`stale` keeps an expired entry for extra seconds and serves it, marked `STALE`, when the lane answers 5xx or is down. `export-config` does not carry this option over (see Gotchas), so set it in the exported `config.json`.

```json
{"path": "/catalog", "lane": "php", "cache": {"ttl": 60, "stale": 300, "tags": ["products"]}}
```

To see it work, use a short `ttl` (such as `2`), request the page once, wait past the `ttl`, then stop the lane and request again: you get `200`, the old body and `X-Laneshift-Cache: STALE`.
### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `cache.ttl` | route | required | Seconds an entry is fresh; must be > 0 |
| `cache.vary` | route | `[]` | Request headers added to the key. Also allows `Authorization` or `Cookie` requests to be cached |
| `cache.tags` | route | `[]` | Tags for every entry of the route |
| `cache.stale` | route (`config.json` only) | `0` | Extra seconds to keep an expired entry for 5xx or lane-down |
| `X-Laneshift-Cache-Tags` | response header | none | Extra tags for one response |
| `cache.prefix` / `CACHE_PREFIX` | export, `--cache-prefix` on the proxy | `<app>-cache-` | Key prefix, after `redis.prefix`. Must be identical in the proxy and the lanes |
| `redis.url` / `REDIS_URL` | config | none | Redis, required by the proxy cache |

Keys: `<prefix>laneshift:rcache:<sha1(method|host|lane|escaped path|sorted query|vary values|forwarded host/proto)>` for entries (JSON `{status, headers, body_b64}`), and `<prefix>laneshift:rctag:<tag>` for the set of entry keys per tag. "Sorted query" means the raw `name=value` pairs ordered by parameter name: their order does not matter, but their spelling does (`%20` and `+` are two entries).

### Gotchas

- Only `GET`/`HEAD` with status 200 are stored. `HEAD` can be served from an entry but never fills one.
- Never cached: a `GET`/`HEAD` with a body; requests with any cookie, or a header whose name contains `auth`, `token`, `key`, `secret`, `session`, `credential`, `cookie`, `signature`, `jwt`, `assertion`, `client-cert`, `remote-user`, `remote-email`, `forwarded-user` or `forwarded-email` (unless that header is in `vary`); requests with `Cache-Control: no-cache`/`no-store`; websocket and SSE requests.
- Never cached: answers with `Set-Cookie`, `Content-Encoding`, `Cache-Control: private` or `no-store`, a `Vary` the route does not list (or `Vary: *`), an event stream, or a body over 1 MiB. Those requests get `BYPASS`.
- A cacheable PHP route must not start a session, or Laravel sets a cookie and nothing is cached. Keep it out of the `web` session middleware (the demo uses `withoutMiddleware`).
- `X-Forwarded-Host` and `-Proto` from a loopback peer are part of the key. A HIT does not touch the lane.
- Redis down: the request goes to the lane as if the route had no cache.
- The cache store must be Redis, and the proxy uses the database of it that `export-config` wrote (`rate_limit.redis`, used without `REDIS_URL`, keeps its own). `--all` uses `KEYS` and is not for request paths.
- `export-config` writes only `ttl`, `vary` and `tags`, and PHP does not validate `stale`. Add it to `config.json` by hand, and it is lost on the next export.
- Prefix mismatch: the proxy, PHP, Go and Rust all name tag sets `<redis.prefix><cache.prefix>laneshift:rctag:<tag>`. If `forget_tag` finds nothing, re-run `export-config` and check for a stray `CACHE_PREFIX` or `REDIS_PREFIX` override.
- If you set `database.redis.options.prefix`, the proxy's stored members have no such prefix. `forgetAll` accounts for it, `forgetTag` expects it to be empty.
- This is not the cache-and-locks feature. For `Cache::put/get/remember` and locks from a lane, see [Cache and locks](/features/cache).

### Go deeper

- Details: the response cache section of ARCHITECTURE.md (route option, keys, headers, Lua).
- Demo: <a href="/demo/rcache" target="_self">/demo/rcache</a>
- API: [Rust](/reference/rust), [Go](/reference/go)
- Related: [Cache and locks](/features/cache), [Route map](/features/route-map)

::::
