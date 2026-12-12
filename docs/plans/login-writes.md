# Plan: login, logout and session writes on any lane

Status: approved by the owner 2026-12-12: the recommendation and all five recommended answers below (1 yes; 2 values and flash first; 3 not now; 4 on where the app uses AuthenticateSession; 5 yes, with a release note). Internal (excluded from the site). Contract: [ANY-TO-ANY.md](../ANY-TO-ANY.md).
Read from this repo, Laravel 12.77.0, `@adonisjs/auth` / `session` as installed by the adapter demo, and Devise 4.8.0
(the adapter targets 5.0.4). Nothing here was run.

## Recommendation

**Keep login, logout and password changes on the origin.** A login is not a session write: it is the framework's
password check, hooks, listeners and policy code. A lane that writes "user 7 is logged in" skips all of it, which
in an app with 2FA, email verification or lockout is an authentication bypass. First make the read side correct and
pin the auth paths; then, if wanted, let lanes write ordinary session values and flash.

Today no lane logs anyone in or out (demo lane forms post to the origin). Only Rust and Go write sessions: Inertia
flash and errors, Laravel + Redis.

## What a lane would have to write

"Helpers" are the PHP, Ruby and Node adapter files: they write no sessions at all and do not plug into the host
framework's auth, so every row below would be hand-written for them, as well as in Go and Rust.

| Origin, driver | Login | Logout |
|---|---|---|
| Laravel, redis | new 40-char id (`SET NX`, lifetime TTL) with old data, `login_web_<sha1>`, new `_token`, `password_hash_web`; delete old key; session and `XSRF-TOKEN` cookies | delete key; new empty session with new id and `_token`; expire remember cookie; cycle `users.remember_token` if set |
| Laravel, database | same, as `sessions` row: `payload`, `user_id`, `ip_address`, `user_agent`, `last_activity` | same, on the row |
| Rails 8 auth, any store | insert `sessions` row; signed permanent `session_id` cookie (HttpOnly, Lax). The Rails session is untouched | delete row and cookie |
| Devise, cookie store | re-encrypt the whole session cookie with `warden.user.<scope>.key`, new `session_id`, no `_csrf_token` | new empty cookie. Copies of the old one stay valid |
| Devise, cache store | new Redis key (Marshal), delete old, new id cookie | delete key, new id |
| AdonisJS, redis / database | new UUID with old data plus `auth_web`; delete old; signed id cookie | remove `auth_web`; keep the rest |
| AdonisJS, cookie | re-encrypt data cookie named after the new id; re-sign id cookie | same, without `auth_web`. Copies stay valid |

Today's Go and Rust writers use `SET XX`, so they cannot create a session. Go keeps the TTL and Rust resets it:
pick one (Laravel resets).

## Per concern

| | Laravel | Rails | AdonisJS |
|---|---|---|---|
| **CSRF** | GET `/login` on the origin mints the token; lanes can verify it. A lane serving the form needs `csrf-mint`. New `_token` on login and logout | Token in the Rails session. Devise drops it on login; built-in auth does not. Lanes cannot mint | `csrf-secret` survives login (not rotated). Lanes can already mint |
| **Fixation** | `regenerate(true)` on login; `invalidate` + `regenerateToken` on logout (app code) | Devise renews the id. Built-in auth authenticates by its own cookie | `session.regenerate()` on login |
| **Remember-me** | `remember_web_<sha1>`: encrypted `id\|token\|HMAC(password)`, 400 days. Lanes neither issue nor honour it | built-in: the login cookie is permanent. Devise `rememberable`: origin only | off by default; token table + encrypted cookie |
| **Password hash** | bcrypt or argon2id; Go/Rust verify both | bcrypt; Devise appends a pepper no lane has | scrypt by default: **Go/Rust `Hash` cannot verify it** |
| **Rehash** | on login (`BCRYPT_ROUNDS`); lanes read `HASH_COST`, so a mismatch flips the hash back and forth | app or Devise | app code |
| **Throttling** | app code (starter kits); the demo login has none. Go/Rust have `RateLimiter` helpers | app code, Devise `lockable`. Not shared | app code. Not shared |
| **Other devices** | `AuthenticateSession` compares `password_hash_web`; `logoutOtherDevices` rehashes | Devise compares a password salt; built-in: delete the rows | not automatic: the guard tags nothing; an app may tag sessions per user (redis, database) to destroy them, and a lane login would have to tag too |
| **Skipped by a lane** | `Attempting`, `Failed`, `Login`, `Logout`, device-logout events; guard timebox (200 ms, anti-enumeration); custom guards/providers | Warden hooks: confirmable, lockable, trackable, timeoutable; model callbacks | `session_auth:*` events; model hooks |

**Cookie flags.** None are exported (`ExportExtras::session()` omits path, domain, secure, same_site, http_only,
partitioned, expire_on_close). Any lane that sets a session cookie needs them, and `Secure` must follow
`X-Forwarded-Proto` when unset. `XSRF-TOKEN` stays readable by JavaScript.

**Concurrent writes.** Last write wins everywhere. Laravel locks (`session:<id>` in the cache) only on routes with
`->block()`; a lane writing such a session must take the same lock. A request still in flight at logout can save the
destroyed Redis session again (Laravel and AdonisJS behaviour already; lanes' `XX` does not). Cookie stores replace
the whole cookie, so a slow parallel response can undo a logout. The proxy retries only GET/HEAD, so a login is never
replayed. With a Laravel origin, canary with `sticky: ip`: `session` hashes the raw cookie value, which
Laravel re-encrypts on every response.

## Unsafe or not worth doing

- **Lane login for Devise, or any app with 2FA, SSO, verification or login listeners.** Reimplements policy and drifts
  silently.
- **Lanes rehashing passwords.** Never; the next origin login does it.
- **Remember-me and logout-other-devices on lanes.** Long-lived credentials and password rewrites, rarely used routes.
- **Treating cookie-store logout as revocation.** It is not, on any server.
- **AdonisJS password checks in Go/Rust** until they have scrypt.

## Known gaps (worth fixing whatever is decided)

1. **Go and JSON sessions (Laravel 13 default).** `applyFlash` refuses errors, and `parseErrors` only reads the PHP
   object, so reads drop them silently. Rust handles both; port its `{bag: {format, messages}}` shape.
2. **AdonisJS `createLaravel` takes one Redis client**, but Laravel keeps sessions and cache in different databases by
   default. Add `cacheRedis`, defaulting to `redis`.
3. **Redis prefixes are not exported.** Export `redis.prefix` and `cache.prefix`. Also, Go builds session and cache keys
   from the cache prefix alone, ignoring `database.redis.options.prefix` (the demo sets it empty, which hides this):
   with a non-empty one, every visitor reads as a guest.
4. **Lane reads outlive "log out other devices".** Rust has no check, nor do the Ruby and Node readers of Laravel
   sessions, and Go's `ValidateUser` is opt-in,
   with a doc comment describing a raw-hash compare; 12.x stores an HMAC, which a fresh session would fail.

## Smallest first slice

1. Fix gaps 1-3, with a vector or test each (gap 3 with a non-empty Redis prefix).
2. Gap 4: every lane can check `password_hash_web`. It is HMAC-SHA256 of the stored hash keyed with `app.key` as
   written, so it needs a vector.
3. Pin login, logout and password routes to the origin (documented for all three; `pins` in the export).
4. One live test per origin: log in there, every lane sees the user; log out, every lane sees a guest.

Later, only on demand: (2) `put`/`forget`/flash on Laravel Redis, then database sessions, in Go and Rust, which needs
the cookie flags only if the lane renews the cookie; (3) lane logout; (4) opt-in lane login for plain
email-and-password apps (Rails 8 auth is the simplest), with throttling required.

## Open decisions

1. Accept "auth stays on the origin" as the answer for now? (Recommended: yes.)
2. If lanes write next: ordinary values and flash, or logout first? (Recommended: values and flash.)
3. Is lane login ever in scope? If so, is running no origin listeners acceptable, or must the origin finish the login?
4. Password-hash check: on by default (a user query per request) or opt-in? (Recommended: on where the app uses
   `AuthenticateSession`, exported.)
5. The Go prefix fix breaks anyone who worked around it by putting the Redis prefix into `CACHE_PREFIX`. Accept, with a
   release note?
