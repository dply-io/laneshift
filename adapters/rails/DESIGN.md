# laneshift Rails adapter: design

Put `laneshift-proxy` in front of a Rails app and move single routes to Rust, Go, Laravel or AdonisJS. Lanes see the same
logged-in user, check the same CSRF tokens and read and write the same `Rails.cache`.

Every format below was read in the source of **Rails 8.1.4.1, Devise 5.0.4, Warden 1.2.9** and is checked
against bytes those versions produced: `test/vectors.rb` writes `test/vectors.json`, and the Go and Rust
tests decode it. Other Rails versions are untested.

## Pieces

| Path | What |
|---|---|
| `lib/`, `laneshift-rails.gemspec` | gem: route map, `rake laneshift:export`, `/__laneshift/health` |
| `go/` | Go module `github.com/dply-io/laneshift/adapters/rails/go` |
| `rust/` | crate `laneshift-rails` |
| `php/` | one PHP file, `Laneshift\Rails\Rails`, for a Laravel lane |
| `node/` | ESM package `laneshift-rails-node`, for an AdonisJS lane |
| `demo/` | small Rails app with one route on each of rails, rust, go, laravel and adonis |

The proxy (`proxy/`) is used unchanged. The export names Rails as its `origin` (docs/ANY-TO-ANY.md), so
unmatched requests go to Rails and its responses carry `X-Laneshift-Lane: rails`. `/cable` and
`/rails/active_storage/*` are pinned to it.

Claimed capabilities (docs/ANY-TO-ANY.md section 3): `health`, `request`, `session-read`, `csrf-verify`,
`cache`. The export gives the origin's lane entry `"capabilities": ["*"]`. Not claimed: session writes, CSRF minting, locks, queues, API
tokens. Database queries are the lane's own.

The app's lane name is `rails` unless `LANESHIFT_LANE` or `config.name` says otherwise; `origin`, the health
answer and `route "/x", :name` follow it. Rails can also be a lane next to another origin: see
[Rails as a lane](#rails-as-a-lane-next-to-a-laravel-origin).

`request`: Rails honours `X-Forwarded-*` itself. The gem's middleware hands `X-Laneshift-Request-Id` to
`ActionDispatch::RequestId` (so it is the Rails request id) and tags the log with a well-formed `traceparent`.

## PHP (Laravel) and Node (AdonisJS) lanes

The same formats and the same exported `rails` key as below; nothing extra to export. Claimed: `session-read`,
`csrf-verify`, `cache`; `health` is a route the lane adds. `test/vectors.json` (offline), `test/writes.rb`
(Rails reads what they write) and `demo/smoke.rb` (through the proxy, both session stores) check them.

Both helpers take the **raw `Cookie` header**. The framework's own cookie, session and CSRF layers must stay off
these routes, since they cannot read Rails' cookies: in Laravel, keep them out of the `web` middleware group
(`EncryptCookies`, `StartSession`, CSRF); in AdonisJS, do not use `request.cookie()`, the session or Shield.
The Redis client must have no key prefix (both refuse one). PHP opens its own from the exported URL; Node takes
an ioredis client, so point it at the same Redis and database.

Not supported, beyond "Not supported" below:

- `request`: neither helper reads `X-Laneshift-Request-Id` or `traceparent`
- `form_with method: :put/:patch/:delete` is untested in both; AdonisJS does not reroute `_method` by default
- PHP has one array type: an empty Hash reads as `[]` and is written back as an Array, as is a Hash keyed
  `0..n-1` (write a `stdClass` to force a Hash)
- JavaScript has one number type: a Ruby Float with no fraction (`2.0`) is written back as an Integer. Integers
  beyond 2^53 read as `BigInt`, which `JSON.stringify` rejects
- Node needs ioredis; node-redis is not supported

## Exported config

The export pins every route of Rails' authentication and Devise controllers to Rails (`"reason": "auth"`), so no
lane can log anyone in or out, whatever `c.route` says.

`rake laneshift:export` writes `storage/laneshift/config.json`, mode 0600. The proxy reads `origin`, `lanes`,
`routes`, `pins` and `shadow` and ignores the `rails` key, which is for the lanes:

```json
{
  "origin": "rails",
  "lanes": {"rails": {"url": "http://127.0.0.1:3000"}, "go": {"url": "http://127.0.0.1:7002"}},
  "routes": [{"path": "/go/*", "lane": "go"}],
  "rails": {
    "session": {"store": "cookie", "cookie": "_app_session", "key": "<base64, 32 bytes>"},
    "signed_cookie": {"key": "<base64, 64 bytes>", "digest": "sha1"},
    "csrf": {"per_form": true, "origin_check": true},
    "cache": {"redis": "redis://127.0.0.1:6379/0", "namespace": "app"}
  }
}
```

The lanes get the two **derived** cookie keys, never `secret_key_base`. The export reads them from the booted
app (`Rails.application.key_generator`), so the lanes do not repeat PBKDF2 or guess the digest
(`load_defaults` changes it). A leaked file still forges sessions: keep it out of git.

The export fails, with a reason, for anything the lanes cannot read (see "Not supported").

## 1. Encrypted session cookie (cookie store, the Rails default)

`config.session_store :cookie_store`, serializer `:json`, cipher AES-256-GCM.

- Key: `key_generator.generate_key("authenticated encrypted cookie", 32)` (PBKDF2, 1000 iterations).
- Cookie value, URL-escaped: `b64(ciphertext)--b64(iv, 12 bytes)--b64(tag, 16 bytes)`. Strict base64 with
  padding. The AAD is empty.
- Plaintext is an envelope (the cookie jar's encryptor uses `NullSerializer`, so it is this two-layer form):
  `{"_rails":{"message":"<b64 of the session JSON>","exp":null,"pur":"cookie._app_session"}}`
- A lane rejects the cookie unless `pur` is `cookie.<cookie name>` and `exp` is null or in the future.
  Rails also accepts a cookie with no envelope (written with `use_cookies_with_metadata` off); lanes do not.
- The session JSON has `session_id`, `_csrf_token`, `flash` and whatever the app stored.

Lanes only **read** it. They cannot set session values or flash.

## 2. Redis session (`:cache_store` with a Redis cache)

- The cookie holds the plain 32-hex public id. It is not signed or encrypted.
- Key: `<namespace>:_session_id:2::<sha256_hex(public id)>`.
- The value is a cache entry (section 5) holding a Ruby Marshal Hash.
- Rails also falls back to `_session_id:<public id>` for pre-Rack-2.0.9 sessions. Lanes do not: that
  fallback is what the private id was introduced to close.
- Lane reads do not extend the session TTL.

Third-party stores (`redis-session-store`, `redis-actionpack`) are not supported.

## 3. Signed-in user

### Devise / Warden
Session key `warden.user.<scope>.key` = `[[id], salt]`, where `salt` is the first 29 characters of
`encrypted_password`. Rails compares that salt with the database row on every request, which is how a
password change signs out other sessions. A lane that skips the comparison keeps honouring the old session,
so the helpers return the salt and ask you for a check function.

With the cookie store, signing out only replaces the browser's cookie: a copy taken before sign-out still
decrypts, on Rails as much as on a lane. That is how cookie sessions work.

Not handled: `timeoutable` (lanes neither enforce nor refresh `last_request_at`) and signing in from a
`rememberable` cookie (the next request served by Rails does it).

### Rails 8 built-in authentication
Separate from the session: a **signed** cookie `session_id` naming a row in the `sessions` table.

- Value, URL-escaped: `<b64 envelope>--<hex HMAC of the b64 string>`.
- Key: `generate_key("signed cookie", 64)`. Digest: `signed_cookie_digest`, which is SHA1 when unset.
- Envelope: `{"_rails":{"message":"<b64 of the JSON id>","exp":"2046-…Z","pur":"cookie.session_id"}}`.

The lane verifies the signature and then **must** look the row up (`sessions.id -> user_id`). Signing out
deletes the row; a lane that trusted the cookie alone would never see the logout.

## 4. CSRF

- Session `_csrf_token`: urlsafe base64 of 32 bytes.
- Request token: `X-CSRF-Token` header, or `authenticity_token` in a form, multipart or JSON body.
  Rails has no `XSRF-TOKEN` cookie. Either source may match.
- Decode as base64 (urlsafe or standard). 32 bytes: compare with the real token. 64 bytes:
  `token = bytes[0..32] XOR bytes[32..64]`, then accept any of
  - the real token,
  - `HMAC-SHA256(real, "!real_csrf_token")` (what `csrf_meta_tags` emits),
  - with `per_form_csrf_tokens`, `HMAC-SHA256(real, "<path without trailing />#<method, lowercase>")`
    (what `form_with` emits). The method is the one the lane routes on. For `form_with method: :delete`
    (a `POST` with `_method`), Go lanes wrap the router in `MethodOverride`, which reroutes it as Rack does;
    Rust lanes have no equivalent, so such a form is refused there.
- Origin check (`forgery_protection_origin_check`): `Origin` must be absent or equal to
  `scheme://host`, taken from `X-Forwarded-Proto` / `X-Forwarded-Host` as the proxy sets them. `null` fails.
- A lane cannot create a token. A session that Rails never rendered a token for has none, and every unsafe
  request fails.

A lane must not be reachable except through the proxy: it trusts those `X-Forwarded-*` headers.

## 5. `Rails.cache` in Redis

`config.cache_store = :redis_cache_store`, `cache_format_version` 7.1 (`load_defaults` >= 7.1), default
serializer. Key: `<namespace>:<key>`, or `<key>` without a namespace.

```
00 11 | type u8 | expires_at f64 LE (unix seconds, -1 = none) | version_len i32 LE (-1 = none) | version | payload
type: 01 Marshal object, 02 UTF-8 string, 03 binary string, 04 US-ASCII string, +0x80 = payload is zlib
```

`increment`/`decrement` counters and `raw: true` values are the bare string, with no header. An entry past
`expires_at` is a miss. Lanes write uncompressed entries (Rails reads them) and set the Redis TTL.

### Marshal subset
Needed for non-string cache values and for Redis sessions: `nil`, `true`, `false`, Integer (fixnum and
bignum within 64 bits), Float, String, Symbol (read as string), Array, Hash, plus Ruby's symbol and object
back-references. Anything else (custom classes, `Time`, `HashWithIndifferentAccess`, ...) is an error, not
a guess. Lanes write Hash keys as Strings, so Ruby reads `{"a" => 1}`, never `{a: 1}`.

## Not supported

- `cache_format_version` 7.0, `message_pack` or custom cache serializers/coders
- cookie serializer `:marshal` (`:hybrid`/`:json_allow_marshal` cookies still written as Marshal are rejected)
- legacy AES-CBC cookies, ciphers other than AES-256-GCM, `cookies_rotations` (rotating keys signs
  lane users out until re-export)
- session stores other than cookie and `cache_store`+Redis (no ActiveRecord sessions)
- `protect_from_forgery store: :cookie` (CSRF token in its own cookie)
- cache options given as `redis:`, `host:`, `db:` or `password:`; use one `url:`
- binary (non-UTF-8) cache values in Rust (Go returns `[]byte`)
- cache keys over Rails' length limit (Rails truncates and hashes them; lanes do not)
- strict `sticky: session` canaries: the proxy buckets on the value of the first `*_session` cookie, which
  changes when the cookie store rewrites it. Use `sticky: "ip"` if a user must not switch sides

## Rails as a lane next to a Laravel origin

Laravel owns login and sessions; a Rails app serves some of its routes. The origin's formats win, so this
is a reader for Laravel's, not an export of Rails'. Checked against **laravel/framework 12**: a one-file app
(`test/laravel/app.php`) produced `test/laravel/laravel.json`, and `test/lane_live.rb` runs both behind the proxy.

Claimed: `health`, `request`, `session-read`, `csrf-verify`.

```ruby
# Gemfile: gem "laneshift-rails", and gem "redis" for Redis sessions
class ApiController < ActionController::API      # no Rails session or CSRF on a lane
  LARAVEL = Laneshift::Laravel.open(ENV["LANESHIFT_CONFIG"])

  before_action do
    @laravel = LARAVEL.session(request)           # nil for a guest
    head 419 unless request.get? || request.head? || LARAVEL.valid_csrf?(request, @laravel)
  end
end
```

Settings come from `laneshift:export-config`'s JSON when it has them, else from Laravel's own variables:
`APP_KEY`, `APP_PREVIOUS_KEYS`, `APP_CIPHER`, `SESSION_DRIVER`, `SESSION_COOKIE`, `SESSION_TABLE`,
`SESSION_LIFETIME`, `REDIS_URL`, `REDIS_PREFIX`, `CACHE_PREFIX`. For the database driver the lane reads
Laravel's `sessions` table through ActiveRecord's connection.

Give the lane Laravel's **effective** values. A stock app derives `SESSION_COOKIE` (`<app>_session`),
`REDIS_PREFIX` (`<app>_database_`) and `CACHE_PREFIX` (`<app>_cache_`) from `APP_NAME`; the lane does not
guess them and refuses to start without the cookie name and, for Redis, both prefixes (empty is allowed).
Redis sessions live on `SESSION_CONNECTION`, by default the `default` connection (`REDIS_DB`, 0), not the
cache database. `export-config` writes both database numbers and they replace the one in `REDIS_URL`:
`laravel.redis` is the session connection, `laravel.cache_redis` the cache's.

When the export says the app uses `AuthenticateSession`, a login counts only while `password_hash_web` matches the
user's password ("log out other devices"); otherwise `user_id` is nil. The row is read through ActiveRecord, or
through your own `user: ->(id) { [password_hash] }`.

- Cookie: base64 JSON `{iv, value, mac, tag}`; AES-256-CBC with HMAC-SHA256 over the base64 `iv + value`, or
  AES-256-GCM (16-byte tag required). Plaintext is `HMAC-SHA1(key, "<cookie name>v2")|<session id>`.
- Redis: key `<redis prefix><cache prefix><id>`, a PHP-serialized string holding the session, which is PHP or
  JSON (`SESSION_SERIALIZATION`). Database: base64 of the same, expired by `last_activity`.
- User id: the `login_web_*` value, checked against `password_hash_web` when the export says the app uses
  `AuthenticateSession` (ARCHITECTURE §3). CSRF: `_token`, checked against the `_token` field, `X-CSRF-TOKEN`, or the
  encrypted `X-XSRF-TOKEN` (not percent-decoded, like Laravel).
- A bad, tampered or unknown cookie is a guest. A stored session that cannot be decoded (`SESSION_ENCRYPT=true`,
  unknown PHP type, corrupt bytes) raises.

Not supported as a lane: `Rails.cache`/Laravel cache sharing, locks, queues, session writes, CSRF minting,
Sanctum tokens, the `file`/`cookie` session drivers, `SESSION_ENCRYPT`, and guards other than `web`.
Neither is an AdonisJS origin.
