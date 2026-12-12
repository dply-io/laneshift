# laneshift for Rails

Try it: `adapters/rails/demo/run.sh`, then open <http://127.0.0.1:3920>.

Keep Rails; move single routes to Rust, Go, Laravel or AdonisJS behind `laneshift-proxy`. Lanes see the same signed-in user,
check Rails' own CSRF tokens and share `Rails.cache`. Formats and limits: [DESIGN.md](DESIGN.md).

Tested with Rails 8.1.4.1, Devise 5.0.4, Ruby 4.0.5, Go 1.26, Rust 1.96, PHP 8.5 with Laravel 12, Node 26 with
AdonisJS 7, Redis 7.0. Not published to RubyGems, crates.io, Packagist or npm.

## Install

```ruby
# Gemfile
gem "laneshift-rails", path: "vendor/laneshift/adapters/rails"   # or git: with glob: "adapters/rails/*.gemspec"
```

```sh
bin/rails generate laneshift:install     # config/initializers/laneshift.rb
bin/rails laneshift:export               # storage/laneshift/config.json, mode 0600
laneshift-proxy --config storage/laneshift/config.json
```

Export again after changing routes or `secret_key_base`, and restart the lanes (they read the keys at start;
the proxy reloads by itself). Only the proxy should be able to reach Rails and the lanes.

The app can also be a **lane** behind a Laravel origin (`Laneshift::Laravel`), reading Laravel's session and
CSRF token: [DESIGN.md](DESIGN.md#rails-as-a-lane-next-to-a-laravel-origin).

## Go

```go
app, err := rails.Open("storage/laneshift/config.json") // module .../adapters/rails/go

s, err := app.Session(r)            // ErrNoSession for guests
ok := app.VerifyCSRF(r, s)          // true for GET/HEAD
http.ListenAndServe(addr, rails.MethodOverride(mux)) // if Rails forms use method: :put/:patch/:delete
id, ok, err := app.UserID(r, rails.Auth{
    // Devise: return encrypted_password[0, 29] for the user
    DeviseScope: "user", DeviseSalt: saltFor,
    // or Rails 8 authentication: return user_id of the sessions row
    RailsSession: userOfSession,
})
app.CacheRead(ctx, key); app.CacheWrite(ctx, key, value, ttl); app.CacheIncrement(ctx, key, 1, ttl)
mux.Handle("GET /__laneshift/health", rails.Health("go"))
```

## Rust

```rust
let rails = laneshift_rails::Rails::open("storage/laneshift/config.json").await?;

let session = rails.session(&headers).await?;                 // None for guests
let ok = rails.verify_csrf(&method, uri.path(), &headers,
    authenticity_token, session.as_ref()); // you parse the form
let user = rails.rails_user(&headers, |session_id| async move { /* SELECT user_id */ }).await?;
let user = rails.devise_user(&session, "user", |id| async move { /* salt */ }).await?;
rails.cache_read(key).await?; rails.cache_write(key, &value, ttl).await?;
```

## Laravel (PHP)

```php
// composer: a "path" repository on adapters/rails/php, then require dply-io/laneshift-rails
$rails = Laneshift\Rails\Rails::open('storage/laneshift/config.json'); // needs ext-redis

$cookies = (string) $request->headers->get('cookie');   // routes outside the "web" middleware group
$session = $rails->session($cookies);                    // null for guests
$ok = $rails->verifyCsrf($request->method(), $request->getPathInfo(), $request->headers->all(),
    $request->input('authenticity_token'), $session);
$user = $rails->railsUserId($cookies, fn ($sessionId) => /* SELECT user_id */);
$user = $rails->deviseUserId($session, 'user', fn ($id) => /* salt */);
$rails->cacheRead($key); $rails->cacheWrite($key, $value, $ttl); $rails->cacheIncrement($key, 1, $ttl);
```

## AdonisJS (Node)

```js
// npm install path/to/adapters/rails/node
import { open } from 'laneshift-rails-node'
const rails = open('storage/laneshift/config.json', { redis: redis.connection().ioConnection }) // no keyPrefix

const cookies = request.header('cookie')                 // not request.cookie(); no session or Shield here
const session = await rails.session(cookies)             // null for guests
const ok = rails.verifyCsrf({ method: request.method(), path: request.url(), headers: request.headers(),
  token: request.input('authenticity_token') }, session)
const user = await rails.railsUserId(cookies, (sessionId) => /* SELECT user_id */)
const same = await rails.deviseUserId(session, 'user', (id) => /* salt */)
await rails.cacheRead(key); await rails.cacheWrite(key, value, ttl); await rails.cacheIncrement(key, 1, ttl)
```

## Demo

One command, from the repository root ([what it shows](demo/README.md)):

```sh
adapters/rails/demo/run.sh        # then open http://127.0.0.1:3920
```

## Tests

```sh
ruby test/config_test.rb
ruby test/laravel_test.rb # Rails as a lane: what real Laravel produced (offline)
(cd test/laravel && composer install) && REDIS_URL=redis://127.0.0.1:6379/0 ruby test/lane_live.rb  # through the proxy
REDIS_URL=redis://127.0.0.1:6379/0 ruby test/laravel/vectors.rb   # regenerate laravel.json
(cd go && go test ./...)
(cd rust && cargo test)
(cd php && php test.php)
(cd node && npm test)
ruby test/writes.rb       # Rails' cache coder reads what the Go, Rust, PHP and Node lanes write
REDIS_URL=redis://127.0.0.1:6379/0 ruby test/vectors.rb   # regenerate vectors.json from your Rails
```

`vectors.rb` uses a fixed throwaway `secret_key_base`; nothing in `vectors.json` is a real secret.
