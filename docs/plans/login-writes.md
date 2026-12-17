# Plan: login, logout and session writes on any lane

Status: approved by the owner 2026-12-12: the recommendation and all five recommended answers below (1 yes; 2 values and flash first; 3 not now; 4 on where the app uses AuthenticateSession; 5 yes, with a release note). Internal (excluded from the site). Contract: [ANY-TO-ANY.md](../ANY-TO-ANY.md).
Read from this repo and Laravel 12.77.0. Nothing here was run.

## Recommendation

**Keep login, logout and password changes on the origin.** A login is not a session write: it is the framework's
password check, hooks, listeners and policy code. A lane that writes "user 7 is logged in" skips all of it, which
in an app with 2FA, email verification or lockout is an authentication bypass. First make the read side correct and
pin the auth paths; then, if wanted, let lanes write ordinary session values and flash.

Today no lane logs anyone in or out (demo lane forms post to the origin). Only Rust and Go write sessions: Inertia
flash and errors, Laravel + Redis.

## What a lane would have to write

| Driver | Login | Logout |
|---|---|---|
| redis | new 40-char id (`SET NX`, lifetime TTL) with old data, `login_web_<sha1>`, new `_token`, `password_hash_web`; delete old key; session and `XSRF-TOKEN` cookies | delete key; new empty session with new id and `_token`; expire remember cookie; cycle `users.remember_token` if set |
| database | same, as `sessions` row: `payload`, `user_id`, `ip_address`, `user_agent`, `last_activity` | same, on the row |

Today's Go and Rust writers use `SET XX`, so they cannot create a session. Go keeps the TTL and Rust resets it:
pick one (Laravel resets).

## Per concern

| | Laravel |
|---|---|
| **CSRF** | GET `/login` on the origin mints the token; lanes can verify it. A lane serving the form needs `csrf-mint`. New `_token` on login and logout |
| **Fixation** | `regenerate(true)` on login; `invalidate` + `regenerateToken` on logout (app code) |
| **Remember-me** | `remember_web_<sha1>`: encrypted `id\|token\|HMAC(password)`, 400 days. Lanes honour it, and Laravel Rust and Go lanes can set and end it (done: [Remember me](../features/laravel-frameworks.md#remember-me)) |
| **Password hash** | bcrypt or argon2id; Go/Rust verify both |
| **Rehash** | on login (`BCRYPT_ROUNDS`); lanes read `HASH_COST`, so a mismatch flips the hash back and forth |
| **Throttling** | app code (starter kits); the demo login has none. Go/Rust have `RateLimiter` helpers |
| **Other devices** | `AuthenticateSession` compares `password_hash_web`; `logoutOtherDevices` rehashes |
| **Skipped by a lane** | `Attempting`, `Failed`, `Login`, `Logout`, device-logout events; guard timebox (200 ms, anti-enumeration); custom guards/providers |

**Cookie flags.** None are exported (`ExportExtras::session()` omits path, domain, secure, same_site, http_only,
partitioned, expire_on_close). Any lane that sets a session cookie needs them, and `Secure` must follow
`X-Forwarded-Proto` when unset. `XSRF-TOKEN` stays readable by JavaScript.

**Concurrent writes.** Last write wins everywhere. Laravel locks (`session:<id>` in the cache) only on routes with
`->block()`; a lane writing such a session must take the same lock. A request still in flight at logout can save the
destroyed Redis session again (Laravel behaviour already; lanes' `XX` does not). Cookie stores replace
the whole cookie, so a slow parallel response can undo a logout. The proxy retries only GET/HEAD, so a login is never
replayed. Canary with `sticky: ip`: `session` hashes the raw cookie value, which
Laravel re-encrypts on every response.

## Unsafe or not worth doing

- **Lane login for any app with 2FA, SSO, verification or login listeners.** Reimplements policy and drifts
  silently.
- **Lanes rehashing passwords.** Never; the next origin login does it.
- **Logout-other-devices on lanes.** Password rewrites, a rarely used route. (Remember-me was added later: the lane
  only issues the cookie when the app asks, and checks it exactly as `SessionGuard` does.)
- **Treating cookie-store logout as revocation.** It is not, on any server.

## Known gaps (worth fixing whatever is decided)

1. **Go and JSON sessions (Laravel 13 default).** `applyFlash` refuses errors, and `parseErrors` only reads the PHP
   object, so reads drop them silently. Rust handles both; port its `{bag: {format, messages}}` shape.
2. **Redis prefixes are not exported.** Export `redis.prefix` and `cache.prefix`. Also, Go builds session and cache keys
   from the cache prefix alone, ignoring `database.redis.options.prefix` (the demo sets it empty, which hides this):
   with a non-empty one, every visitor reads as a guest.
3. **Lane reads outlive "log out other devices".** Rust has no check, and Go's `ValidateUser` is opt-in,
   with a doc comment describing a raw-hash compare; 12.x stores an HMAC, which a fresh session would fail.

## Smallest first slice

1. Fix gaps 1-2, with a vector or test each (gap 2 with a non-empty Redis prefix).
2. Gap 3: every lane can check `password_hash_web`. It is HMAC-SHA256 of the stored hash keyed with `app.key` as
   written, so it needs a vector.
3. Pin login, logout and password routes to the origin (documented; `pins` in the export).
4. One live test: log in on Laravel, every lane sees the user; log out, every lane sees a guest.

Later, only on demand: (2) `put`/`forget`/flash on Laravel Redis, then database sessions, in Go and Rust, which needs
the cookie flags only if the lane renews the cookie; (3) lane logout; (4) opt-in lane login for plain
email-and-password apps with throttling required.

## Open decisions

1. Accept "auth stays on the origin" as the answer for now? (Recommended: yes.)
2. If lanes write next: ordinary values and flash, or logout first? (Recommended: values and flash.)
3. Is lane login ever in scope? If so, is running no origin listeners acceptable, or must the origin finish the login?
4. Password-hash check: on by default (a user query per request) or opt-in? (Recommended: on where the app uses
   `AuthenticateSession`, exported.)
5. The Go prefix fix breaks anyone who worked around it by putting the Redis prefix into `CACHE_PREFIX`. Accept, with a
   release note?
