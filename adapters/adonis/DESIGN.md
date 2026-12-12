# How AdonisJS encrypts cookies and stores sessions

What the Go, Rust, PHP and Ruby helpers have to reproduce. Read from the published npm builds (not the
TypeScript repos), then checked against a running app and against `testdata/fixtures.json`,
which the real libraries generate (`demo/scripts/fixtures.mjs`).

Versions: `@adonisjs/core` 7.7.2, `http-server` 9.4.1, `session` 8.4.0, `auth` 10.1.1,
`shield` 9.0.1, `redis` 10.0.2, `cache` 2.1.0, `@boringnode/encryption` 1.0.1,
`bentocache` 1.6.1, `csrf` 3.1.0, `cookie-es` 3.1.1. AdonisJS 6 differs (see "legacy" below).

## Keys and the message envelope

- Every key is `sha256(APP_KEY)`, over the `APP_KEY` string as written. No base64 decoding.
- `config/encryption.ts` lists `keys`: the first signs and encrypts, all of them verify and decrypt.
- Payloads are wrapped as `{"message": …, "purpose": …, "expiryDate": …}` (`MessageBuilder`).
  Verification fails unless the purpose matches, the date (if any) is in the future and
  `message` is truthy.

## Cookies

Values are percent-encoded on the wire (`encodeURIComponent`), so `s:` arrives as `s%3A`.

| Kind | Value | Used for |
| --- | --- | --- |
| signed | `s:<b64url(envelope)>.<b64url(HMAC-SHA256(sha256(APP_KEY), b64url(envelope)))>` | **the session id cookie** |
| encrypted | `e:gcm.v1:<ct>.<iv>.<tag>` (all base64url) | cookie store data, `XSRF-TOKEN`, remember-me |

The session id cookie (`adonis-session` by default) is **signed, not encrypted**: its id is
readable, only forgery is prevented. The purpose is the cookie's name.

GCM (the v7 default, `drivers.aes256gcm({ id: 'gcm' })`):

- key = HKDF-SHA256(ikm = `sha256(APP_KEY)`, salt = empty, info = `aes-256-gcm:v1:<id>`, 32 bytes)
- 12-byte IV, 16-byte tag, AAD = purpose (the cookie name). The envelope inside has no purpose.
- A ciphertext part without the `v1:` prefix is the older form, keyed with `sha256(APP_KEY)` directly.

## Sessions

The id is a random UUID, replaced on login (`session.regenerate()`). Data is one JSON object.

| `SESSION_DRIVER` | Where the data is | Format |
| --- | --- | --- |
| `cookie` (new-app default) | a second cookie **named after the session id** | encrypted, purpose = session id |
| `redis` | key `<redis keyPrefix><session id>` | envelope JSON, purpose = session id; with `encrypt: true`, GCM instead |
| `database` | `sessions(id, data, user_id, expires_at)` | same string as redis, in `data` |

Redis TTL / `expires_at` is now + `age` (2h), renewed by AdonisJS on each request.

Keys inside the data:

- `auth_<guard>` (`auth_web`): the user id. That is all the session guard stores; AdonisJS
  then loads the user from the database on each request.
- `csrf-secret`: Shield's CSRF secret.
- `__flash__`: flash messages.

## CSRF (Shield)

Shield does not compare against a stored token. A token is
`<salt>-<b64url(sha1(salt + "-" + csrf-secret))>`, new on every request, all valid.
So a lane can mint one itself (`CSRFToken` / `csrf_token`) for the forms it renders.
Checked on POST/PUT/PATCH/DELETE, taken from the first of: the `_csrf` input, the
`x-csrf-token` header, the `x-xsrf-token` header (only with `enableXsrfCookie`: the
encrypted `XSRF-TOKEN` cookie value, purpose `XSRF-TOKEN`).

## Cache (`@adonisjs/cache`, which is bentocache)

Redis key `<redis keyPrefix>bentocache:<key>` (store name is not part of it; a custom driver
`prefix` replaces `bentocache`), value
`{"value": …, "createdAt": ms, "logicalExpiration": ms, "tags": []}`. A tagged entry is stale
if `createdAt <=` the timestamp cached under `bentocache:___bc:t:<tag>`.

**Share only a redis (L2) store with no memory layer.** With an L1 layer Node keeps serving
its own copy after a lane writes, because lanes do not publish on bentocache's bus.

## Proxy

The export names AdonisJS as the proxy's `origin`, under the lane name `node` unless `origin`
says otherwise, so it serves every unmatched route. The export pins the conventional login, logout,
registration and password paths; declare `pins` for anything else only it can serve. Pinned paths never move.

A route moves when the lane implements the same path: change `routes`, export, and the proxy
reloads. `canary` and `shadow_lane` work between any two lanes (the proxy recognises
`adonis-session` for sticky canary). One visitor can be moved with `fallback_cookie`.

The **response cache** (`cache:`) is the exception: it only skips `*_session` cookies, so it
would serve one user's response to another. The export refuses `cache` without
`vary: ['Cookie']`.

## Roles and capabilities (docs/ANY-TO-ANY.md §3)

A lane never guesses: a genuine cookie whose stored session cannot be decoded is a 500
(`ErrUndecodable`, `Error::Undecodable`, `Undecodable` in PHP and Ruby, `UndecodableSession`
in the Laravel reader), not a guest.

**AdonisJS as origin**; Go, Rust, PHP (Laravel) and Ruby (Rails) as lanes. Vectors, made
with AdonisJS's own libraries: `testdata/fixtures.json` (cookies, sessions, CSRF) and
`testdata/cache-fixtures.json` (bentocache entries, read by PHP and Ruby; `php php/test.php`,
`ruby ruby/test.rb`); live: `demo/e2e.sh`.

| Capability | Go, Rust | PHP, Ruby |
| --- | --- | --- |
| `health`, `request` | yes: `trace_test.go`, `src/trace.rs`, e2e | yes: both test files, e2e |
| `session-read` (cookie, redis, database) | yes | yes |
| `csrf-verify`, `csrf-mint` | yes | yes (Shield accepts their tokens: e2e) |
| `cache` (get, put, forget, tags) | yes | yes |

"tags" means a lane honours tag deletions when it reads; it cannot write tagged entries or
delete by tag.

**AdonisJS as a lane**, Laravel as origin (`laneshift-adonis/laravel`). Vectors:
`testdata/laravel-fixtures.json`, made with real Illuminate code by
`laravel-origin/vectors.php`; live: `demo/e2e-laravel.sh`.

| Capability | AdonisJS |
| --- | --- |
| `health`, `request` | yes: `request_middleware`, `test/trace.test.js`, e2e |
| `session-read` (redis, database; php and json serialization; CBC and GCM) | yes |
| `csrf-verify` (`_token`, `X-CSRF-TOKEN`, `X-XSRF-TOKEN`) | yes |
| `cache` (get, put, forget; redis store) | yes |

Go and Rust `cache` has no offline vector: it is proven live only, by `demo/e2e.sh` (written
by AdonisJS's bentocache, read by both, tag deletion included). What any lane writes is read
back by AdonisJS live, in the same script.

The export gives the origin `capabilities: ["*"]` and passes on each lane's declared list;
the proxy does not act on them yet.

On lane routes Adonis's own session, Shield and auth middleware must not run: they would set
an `adonis-session` cookie and reject Laravel's tokens. `demo/start/kernel.ts` shows it.

## Not supported

Either role:

- `session-write` (login, logout, flash, renewal), `lock`, `queue`, `token-auth`,
  maintenance, flags, rate limits, database models.
- Remember-me: a user whose session has expired is a guest to a lane until a request hits the
  origin.
- Lanes trust the user id in the session; they do not re-check that the user still exists.

Go, Rust, PHP and Ruby next to AdonisJS:

- Encryption drivers other than `aes256gcm`: `legacy` (AdonisJS 6 upgrades), `aes256cbc`,
  `chacha20`, `aessiv`. Signed id cookies still verify, so redis/database sessions work with
  any driver unless `encrypt: true` or the XSRF header is used.
- `dynamodb`, `file` and `memory` session stores.
- Go and Rust: a `_csrf` value in a JSON body or the query string (AdonisJS accepts both).
  Send the `x-csrf-token` header from JavaScript. PHP and Ruby check whatever field you pass.
- The structured lane logs and OTLP export of ARCHITECTURE.md §13.
- PHP and Ruby are single files to `require`, not Composer or gem packages: nothing plugs into
  Laravel's `Auth`/`Session` or Rails' `session`, and there is no user model lookup.
- PHP reads a JSON `{}` and `[]` as the same empty array, so writing back a value that held an
  empty object writes `[]`.

AdonisJS next to Laravel:

- A session holding a PHP enum, reference or custom-serialized (`C:`) object: the whole
  session is an error, even if only an unrelated key holds one.
- `SESSION_ENCRYPT=true` (it errors), and the cookie, file and memcached session drivers.
- Laravel's cache tags and locks; non-redis cache stores.
- `AuthenticateSession`'s password-hash check, and Laravel 13's origin-based CSRF pass
  (the lane always wants a token).
- A token in the query string.

Other pairings:

- AdonisJS as a lane: this package reads only the Laravel formats. Next to a Rails origin use
  [`../rails/node`](../rails/DESIGN.md); Django and other origins are not read.
