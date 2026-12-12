# laneshift for AdonisJS

Move routes between AdonisJS, Rust, Go, Laravel and Rails, and back. `laneshift-proxy` (`../../proxy`) sits in
front; the lanes read the same session cookie, store, auth and CSRF secret, and share the
cache. AdonisJS can also be the lane, next to a Laravel app. How the formats work, and what is not supported: [DESIGN.md](DESIGN.md).

## Run the demo

From the repository root, with a redis running on `127.0.0.1:6379`:

```sh
./adapters/adonis/demo/run.sh
```

Open http://127.0.0.1:18620 and sign in (the form is filled in: `demo@example.com` /
`secret-password`). The same page is then built by Node (AdonisJS), Rust, Go, Laravel or Rails: the switcher
at the top moves you (a proxy cookie, `laneshift_lane`), and `/console` keeps its URL. Each
shows the same logged-in user and which runtime answered. Login and logout stay on AdonisJS. Write a value to the
shared cache from one runtime and watch every one read it, or post without a CSRF token and
see it refused. Ctrl-C stops everything.

It needs Node 24+, Go, Cargo, curl and redis. The Laravel lane joins if PHP 8.2+ and composer
are there, the Rails lane if Ruby 3.3+ is. The first run installs packages and compiles
(a few minutes). It uses ports 18620-18626 (`PORT_BASE` moves them) and only redis db 14 under `ls-adonis-demo:`.
`SESSION_DRIVER=cookie|database ./adapters/adonis/demo/run.sh` shows the other session stores.

## Using it

For AdonisJS 7 with the `aes256gcm` encryption driver. Nothing here is published to npm,
crates.io or a Go module proxy yet; use it from a checkout.

| Directory | What |
| --- | --- |
| `package/` | AdonisJS package: export command, request/health middleware, Laravel-session reader |
| `go/` | Go lane helpers |
| `rust/` | Rust lane helpers |
| `php/` | PHP (Laravel) lane helpers: `Adonis.php` |
| `ruby/` | Ruby (Rails) lane helpers: `adonis.rb` |
| `demo/` | AdonisJS app with Rust, Go, Laravel and Rails lanes: `run.sh`, `e2e.sh`, `e2e-laravel.sh` |
| `laravel-origin/` | A tiny real-Laravel origin and vector generator, for testing AdonisJS as a lane |

## AdonisJS

```sh
npm install --install-links file:path/to/adapters/adonis/package
node ace configure laneshift-adonis   # config/laneshift.ts, the command, the request middleware
node ace laneshift:export-config      # tmp/laneshift/config.json
laneshift-proxy --config tmp/laneshift/config.json --listen 127.0.0.1:8080
```

Start AdonisJS before the proxy.
`X-Laneshift-Lane: node` means AdonisJS answered. If you share the cache, use a redis-only
store (no memory layer).

## Moving a route

Lanes implement the same path as AdonisJS; `routes` says who has it:

```ts
export default defineConfig({
  app_url: env.get('APP_URL'),
  lanes: { rust: { url: '...' }, go: { url: '...' } },   // any names, any number
  routes: [{ path: '/whoami', lane: 'go' }],             // delete the line to move it back
  pins: [{ path: '/account/enter', reason: 'auth' }],    // your own auth paths, if any
})
```

`/login`, `/logout`, `/register`, `/signup` and the password paths always stay on AdonisJS: the export pins
them and the proxy has them built in. No lane may log anyone in or out.

Then `node ace laneshift:export-config`; the proxy reloads.

## AdonisJS as a lane (Laravel origin)

```ts
import { createLaravel } from 'laneshift-adonis/laravel'

const laravel = createLaravel({
  appKey: env.get('LARAVEL_APP_KEY'),
  redis: redis.connection().ioConnection, // keyPrefix = database.redis.options.prefix
  cacheRedis: redis.connection('cache').ioConnection, // Laravel's cache database; default `redis`
  prefix: env.get('LARAVEL_CACHE_PREFIX'), // config('cache.prefix'); required, never guessed
  // "log out other devices": on unless false (config.json session.authenticate_session says which)
  readPassword: (id) => db.from('users').where('id', id).select('password').first(),
})

const session = await laravel.session(request.header('cookie')) // null for guests
session?.userId
laravel.verifyCsrf({ method, headers, body }, session)         // on every unsafe request
await laravel.cache.get('key')
```

For the database session driver pass `readRow` instead. Register
`laneshift-adonis/request_middleware` as server middleware, and keep Adonis's session, Shield
and auth middleware off these routes. Laravel exports the route map.

## Lanes next to AdonisJS

All need the app's `APP_KEY` and the same `SESSION_DRIVER` and redis `keyPrefix`/db.

```go
app, _ := adonis.New(adonis.Config{AppKeys: []string{key}, Driver: "redis", Redis: rdb, KeyPrefix: prefix})
s, err := app.Session(r)          // adonis.ErrNoSession for guests and forged cookies
user, ok := s.UserID()
app.VerifyCSRF(r, s)              // true for GET/HEAD/OPTIONS
s.CSRFToken()                     // for forms in pages the lane renders
adonis.NewCache(rdb, prefix).Get(ctx, "key", &out)
adonis.Request(mux)               // request id and traceparent
```

```rust
let app = Adonis::new(Config::new(key, Driver::Redis { conn, key_prefix }))?;
let session = app.session(&headers).await?;   // Error::NoSession for guests
let user = session.user_id();
app.verify_csrf(&method, &headers, csrf_field, Some(&session));
session.csrf_token();                         // for forms in pages the lane renders
Cache::new(conn, &prefix).get("key").await?;
request_headers(&headers);                    // add to the response
```

```php
require 'adapters/adonis/php/Adonis.php';

// The redis client must add no key prefix of its own: pass the AdonisJS keyPrefix instead.
$adonis = new Laneshift\Adonis\Adonis([$appKey], 'redis', Redis::connection('adonis'), $prefix);
$session = $adonis->session($request->header('cookie')); // null for guests
$session?->userId();
$adonis->verifyCsrf($request->method(), $session, $request->input('_csrf'),
    $request->header('x-csrf-token'), $request->header('x-xsrf-token'));
(new Laneshift\Adonis\Cache(Redis::connection('adonis'), $prefix))->get('key');
Laneshift\Adonis\Adonis::requestHeaders($requestId, $traceparent); // add to the response
```

```ruby
require_relative "adapters/adonis/ruby/adonis"

adonis = Laneshift::Adonis.new(app_keys: [key], driver: "redis", redis: redis, key_prefix: prefix)
session = adonis.session(request.get_header("HTTP_COOKIE")) # nil for guests
session&.user_id
adonis.verify_csrf(request.request_method, session, field: request.params["_csrf"],
  csrf_header: request.get_header("HTTP_X_CSRF_TOKEN"), xsrf_header: request.get_header("HTTP_X_XSRF_TOKEN"))
Laneshift::Adonis::Cache.new(redis, prefix).get("key")
Laneshift::Adonis.request_headers(request_id, traceparent) # add to the response
```

In Laravel, keep these routes out of the `web` group, so Laravel's own session and CSRF
middleware do not run; in Rails, use `ActionController::API`. `demo/lanes/php` and
`demo/lanes/rails` are complete examples.

With the `database` driver, call `session_id` (`sessionId` in PHP), select `data` from your `sessions` table
(skipping expired rows), then `decode`. The demo lanes show the query for sqlite, where
`expires_at` is epoch milliseconds; on Postgres or MySQL it is a timestamp column.

A logged-in session is not a CSRF check: call `verify_csrf` on every unsafe request.

## Tests

```sh
(cd adapters/adonis/package && npm test)
(cd adapters/adonis/go && go test ./...)
(cd adapters/adonis/rust && cargo test)
php adapters/adonis/php/test.php
ruby adapters/adonis/ruby/test.rb      # Ruby 3.2+, standard library only
./adapters/adonis/demo/e2e.sh        # through the real proxy, once per session driver; needs PHP and Ruby
./adapters/adonis/demo/e2e-laravel.sh  # AdonisJS as a lane; also needs PHP 8.2+ and composer
```

After upgrading AdonisJS, run `node scripts/fixtures.mjs` and `node scripts/cache-fixtures.mjs`
(needs redis) in `demo/` and the tests again;
after upgrading Laravel, `APP_KEY=base64:… php laravel-origin/vectors.php` (needs redis).
