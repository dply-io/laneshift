# Signed URLs, Crypt and Hash

A signed link lets someone open one thing without logging in, and stops working if they change it. A link made in any lane verifies in any other: use it for downloads and email confirmations. Crypt and Hash let a lane read what Laravel encrypted and check passwords Laravel saved: use them for shared cookies, tokens and logins outside PHP.

All lanes use the same `APP_KEY` (see [Before you start](/quick-start#before-you-start)).

::: info At a glance
- **Does:** makes signed links that every lane can check, and lets lanes read Laravel's encrypted values and hashes.
- **Need it when:** you send download or email-confirm links, or share cookies and logins outside PHP.
- **Start with:** `URL::temporarySignedRoute(...)`, see [Signed links](#signed-links).
:::

## Set it up in 5 minutes

1. Preview: `php artisan laneshift:add signed-urls --dry-run` prints the lane file it would write and every edit.
2. Apply it: `php artisan laneshift:add signed-urls`. It adds the route `/lane-demo/signed-urls/*`, writes `lanes/<lane>/feature_signed_urls.go` or `lanes/<lane>/src/feature_signed_urls.rs`, registers it at the lane's `// laneshift:features` marker and adds the `laneshift` module or crate (see [`laneshift:add`](/features/add#lane-code)). The only step left is the shared `APP_KEY`: give every lane the same one (`php artisan laneshift:dev` does).
3. Check it: `curl -s http://127.0.0.1:8080/lane-demo/signed-urls/x` answers a `signed_url` good for ten minutes; opening it answers `{"lane":"go","valid":true}`. On a generated Go and a generated Rust lane, a link opened as issued answered `200` with `"valid":true`, and the same link with its path changed answered `403` (`{"error":"laneshift: invalid signed URL",...}` in Go, `{"error":"Invalid",...}` in Rust). [Check it works](#check-it-works) has more.
4. Undo: delete the lane file, the registration line and the route line the command printed.

## Do this

### Signed links

Make a link that lasts ten minutes, and check it.

::: code-group
```php [PHP]
$url = URL::temporarySignedRoute('files.download', now()->addMinutes(10), ['id' => 42]);

Route::get('/files/{id}', $download)->name('files.download')->middleware('signed');
```
```rust [Rust]
let now = chrono::Utc::now().timestamp(); // `cargo add chrono`
let url = ls.signed().make("https://app.test/files/42", Some(now + 600)); // unix seconds

ls.signed().verify(&url, &[])?; // Err on a changed or expired link
```
```go [Go]
signed, _ := laneshift.NewSignedFromConfig(cfg)
url := signed.Make("https://app.test/files/42", time.Now().Add(10*time.Minute))

mux.Handle("GET /files/{id}", signed.Middleware()(handler)) // 403 if changed or expired
```
:::

What is not supported: [Limits](/reference/limits#signed-urls-crypt-and-hash). Before you start: `APP_KEY` must be the same in Laravel and the lane (see above). `make` signs a full URL, so use the address people open (`APP_URL`, the proxy's address in development). The Rust lane has no ready-made request check: build the URL from the request as described under [Verify a link](#verify-a-link) (a handler that does it is below).

A lane handler that serves a signed link, for Rust (axum, route `/rust/files/{id}`):

```rust
use axum::{extract::Path, http::{HeaderMap, StatusCode, Uri}, response::{IntoResponse, Response}};

async fn file(State(ls): State<Laneshift>, Path(id): Path<String>, uri: Uri, headers: HeaderMap) -> Response {
    let host = headers.get("host").and_then(|v| v.to_str().ok()).unwrap_or("");
    let request_url = format!("http://{host}{}", uri.path_and_query().map(|p| p.as_str()).unwrap_or(""));
    match ls.signed().verify(&request_url, &[]) {
        Ok(()) => format!("file {id}\n").into_response(),
        Err(e) => (StatusCode::FORBIDDEN, format!("{e:?}\n")).into_response(), // Invalid or Expired
    }
}
```

The proxy passes the visitor's `Host` through, so the lane sees the address that was signed. Behind a TLS front, use `https` and the forwarded host instead.

### Hash

::: code-group
```php [PHP]
$hash = Hash::make($password);          // $2y$12$...
Hash::check($password, $hash);
```
```rust [Rust]
use laneshift::Hash;
let hash = Hash::make("pw")?;               // $2y$12$...
Hash::check("pw", &hash_from_php);          // true for a hash PHP or Go made
```
```go [Go]
hash := laneshift.NewHash()
h, _ := hash.Make("pw")                     // $2y$12$...
ok := hash.Check("pw", hashFromPHP)         // true for a hash PHP or Rust made
_, _ = h, ok
```
:::

A hash made in any of the three passes `check` in the others. The cost, the options and the other calls are under [Hash passwords](#hash-passwords).

::::: details Other options

### Crypt

<ArtHero icon="crypt" hero="crypt-hash" />

::: code-group
```php [PHP]
$payload = Crypt::encryptString('secret');   // or Crypt::encrypt(['id' => 7])
$text = Crypt::decryptString($payload);
```
```rust [Rust]
let crypt = ls.crypt(); // key, previous keys and cipher from config
let payload = crypt.encrypt_string("secret")?;
let text = crypt.decrypt_string(&payload_from_php)?; // decrypt_string_bytes if it may not be UTF-8
let v = crypt.decrypt(&payload_from_crypt_encrypt)?; // laneshift::Value, e.g. an array
```
```go [Go]
crypt, _ := laneshift.NewCryptFromConfig(cfg)
payload, _ := crypt.EncryptString("secret")
text, err := crypt.DecryptString(payloadFromPHP) // error on a bad MAC or payload
v, err := crypt.Decrypt(payloadFromCryptEncrypt) // arrays come back as *laneshift.Array
```
:::

:::::

## Check it works

Signed link: open it and you get the file. Change one character of `42` or of the signature and open it again: you get `403`. What each side sends in the body:

```text
file 42                              (valid link, any side)
Invalid                              (Rust sample, 403)
{"message":"Invalid signature."}     (Go middleware, 403)
```

An expired link on a lane is `Expired` (Rust) or the same Go message; PHP's `signed` middleware answers its own 403 page.

Crypt: encrypt `secret` in PHP (`php artisan tinker --execute="echo Crypt::encryptString('secret');"`), paste the result into your Rust or Go lane and decrypt it. You get `secret` back, and PHP decrypts what the lane encrypted. Errors (printed with `{:?}` in Rust): text that is not a payload at all gives `Err(Json(Error("expected value", line: 1, column: 1)))` in Rust and `laneshift: could not decrypt payload` in Go. A real payload with a changed MAC, or one made with another key, gives `Err(Crypt("could not decrypt payload (bad key, MAC or tag)"))` in Rust and the same Go message.

Hash: `Hash::make('pw')` in PHP gives `$2y$12$...`; both lanes make the same `$2y$12$...` form, `check("pw", hash)` is `true` for a hash from any side, and `needs_rehash` is `false` for a fresh cost-12 hash.

::: warning Common mistakes
- **A valid link is `Invalid` behind the proxy** — a signature over `http://` does not verify against `https://`. Trust `X-Forwarded-Proto` and `-Host`. [Gotchas](#signed-url-gotchas)
- **Signatures differ from Laravel** — the key is the raw `APP_KEY` string, `base64:` prefix included. [Gotchas](#signed-url-gotchas)
:::

## Try it

Sign a link and break it, or paste a Crypt payload or a password hash.

<TryIt>

<SignedUrls/>

Sign a link, change one character, and watch it fail. Set an expiry in the past to see `Expired` instead of `Invalid`.

<CryptHash/>

Paste a payload or a hash. The widget parses them rather than computing them, because bcrypt and argon2id are intentionally expensive.

</TryIt>

:::: details How it matches Laravel

### Sign a link

The signature is the lowercase hex HMAC-SHA256 of the full URL, keyed by `APP_KEY`. `expires` is included for temporary links.

A lane builds the URL byte for byte as `signedRoute` does. The path is decoded and encoded again, so `%2F` becomes `/`. The query is read as PHP's `parse_str` reads it and sorted with `ksort`: `a[]=1` becomes `a[0]=1`, the last duplicate wins, `.` in a name becomes `_`, and numeric keys are written as bare values after the signature. Verifying reads the request as sent.

::: code-group
```php [PHP]
$url = URL::signedRoute('files.download', ['id' => 42]);
$temp = URL::temporarySignedRoute('files.download', now()->addMinutes(10), ['id' => 42]);
```
```rust [Rust]
let signed = ls.signed(); // Signed::new(APP_KEY, APP_PREVIOUS_KEYS)
let url = signed.make("https://app.test/files/42?name=a%20b", None);
let temp = signed.make("https://app.test/files/42", Some(now + 600)); // unix seconds
```
```go [Go]
signed, _ := laneshift.NewSignedFromConfig(cfg)
u := signed.Make("https://app.test/files/42?name=a%20b", time.Time{})  // zero time = no expiry
temp := signed.Make("https://app.test/files/42", time.Now().Add(10*time.Minute))
```
:::

### Verify a link

Verify the URL the visitor actually used. `ignore` lists query keys a client may add on its own (Laravel's `hasValidSignatureWhileIgnoring`).

::: code-group
```php [PHP]
Route::get('/files/{id}', fn (string $id) => "file $id")->name('files.download')->middleware('signed');
// or: $request->hasValidSignature()
```
```rust [Rust]
match signed.verify(&request_url, &["utm_source"]) {
    Ok(()) => { /* serve it */ }
    Err(SignedError::Expired) => { /* 403 */ }
    Err(SignedError::Invalid) => { /* 403 */ }
}
```
```go [Go]
err := signed.VerifyRequest(r, []string{"utm_source"}) // laneshift.SignedInvalid or laneshift.SignedExpired
mux.Handle("GET /files/{id}", signed.Middleware("utm_source")(handler)) // 403 {"message":"Invalid signature."}
```
:::

Rust has no request helper: build `request_url` as `{X-Forwarded-Proto}://{X-Forwarded-Host}{path}?{raw query}`. Go does this in `laneshift.RequestURL(r)`.

### Relative links

For links signed without the host (Laravel's `absolute: false`), only path and query are signed.

::: code-group
```php [PHP]
$url = URL::signedRoute('files.download', ['id' => 42], absolute: false);
$ok = $request->hasValidRelativeSignature();
```
```rust [Rust]
let url = signed.make_relative("/files/42", None);
signed.verify_relative(&request_url, &[])?; // scheme and host are ignored
```
```go [Go]
u := signed.MakeRelative("/files/42", time.Time{})
err := signed.VerifyRelative(laneshift.RequestURL(r), nil)
```
:::

### Encrypt and decrypt

Payloads are base64 JSON `{iv, value, mac, tag}`: AES-CBC with an HMAC-SHA256 mac, or AES-GCM (128 or 256 bit, by key length). `APP_PREVIOUS_KEYS` still decrypt. `encrypt_string` carries raw text (`Crypt::encryptString`); `encrypt` PHP-serializes the value first (`Crypt::encrypt`), so PHP gets its string, int or array back. Use the string pair when only text crosses the lane boundary.

### Encrypted cookies

What Laravel's `EncryptCookies` sends: the value is prefixed with a name-bound HMAC, so a cookie cannot be moved to another name.

::: code-group
```php [PHP]
// EncryptCookies does this for you
cookie('lane_note', 'hello');
```
```rust [Rust]
let cookie = ls.encrypter().encrypt_cookie("lane_note", "hello")?;
let plain = ls.encrypter().decrypt_cookie("lane_note", &raw_cookie_value); // None if forged
```
```go [Go]
enc, _ := laneshift.NewEncrypter(cfg.App.Key, cfg.App.PreviousKeys...)
cookie, _ := enc.EncryptCookie("lane_note", "hello")
plain, err := enc.DecryptCookie("lane_note", rawCookieValue)
```
:::

### Hash passwords

`Hash::make` is bcrypt with a `$2y$` prefix. `check` also accepts `$2a$`, `$2b$` and argon2id hashes your app already holds. `needs_rehash` is true when the hash is not bcrypt at the configured cost.

::: code-group
```php [PHP]
$hash = Hash::make($password);          // $2y$12$...
Hash::check($password, $hash);
Hash::needsRehash($hash);
```
```rust [Rust]
use laneshift::Hash;
let hash = Hash::make("pw")?;               // cost from HASH_COST, default 12
Hash::check("pw", &hash_from_php);          // bad input is false, never a panic
Hash::needs_rehash(&hash);
Hash::make_with_cost("pw", 10)?;            // explicit cost
Hash::check_with_max_cost("pw", &hash_from_php, 12); // own ceiling, default 14
```
```go [Go]
hash := laneshift.NewHash() // reads HASH_COST
h, _ := hash.Make("pw")
ok := hash.Check("pw", hashFromPHP) // refuses above hash.MaxCost
rehash := hash.NeedsRehash(h)
```
:::

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `APP_KEY` | `.env` / config `app_key` | none | Signs links (raw string) and encrypts (a `base64:` prefix is decoded; must be 16 or 32 bytes; the length picks AES-128 or AES-256). |
| `APP_PREVIOUS_KEYS` | `.env` / config `previous_keys` | empty | Extra keys tried when verifying and decrypting; never used to sign. |
| `APP_CIPHER` | `.env` / config `cipher` | `AES-256-CBC` | Rust: a cipher ending in `-GCM` (`AES-256-GCM`, `AES-128-GCM`) switches encryption to GCM. Go: set `crypt.Cipher = "aes-256-gcm"` or `"aes-128-gcm"`. In both lanes the key length, not the cipher name, picks 128 or 256 bits, so keep them matching as Laravel requires. |
| `HASH_COST` | environment | `12` | bcrypt cost for `make` and `needs_rehash`. Laravel's own name is `BCRYPT_ROUNDS`. |
| `Hash.MaxCost` | Go field | `14` | Highest bcrypt cost `Check` will verify. Rust: `Hash::check_with_max_cost`, same default. |

### Signed URL gotchas

- The key is the raw `APP_KEY` string, `base64:` prefix included. Laravel hands it to `hash_hmac` undecoded, so the lanes do too. (Crypt is different, it does decode the prefix.)
- Rotating keys: put the old key in `APP_PREVIOUS_KEYS` and links already handed out keep working.
- A signature over `http://` does not verify against `https://`, same as Laravel. Behind the proxy, trust `X-Forwarded-Proto` and `X-Forwarded-Host`.
- Both failures should answer `403` (what Laravel's `signed` middleware does). Tell them apart only to say "your link expired".
- `Expired` needs a correct signature first. A tampered link is always `Invalid`.
- Absolute verification of a URL without a scheme and host fails in Go; use `VerifyRelative` for those.

### Crypt and Hash gotchas

- Decrypting accepts both CBC and GCM payloads whatever the configured cipher is; the cipher only picks what `encrypt` produces. Both lanes read 16-byte (AES-128) and 32-byte (AES-256) keys; any other length fails at startup with a clear error.
- Bcrypt at cost 12 takes a couple of hundred milliseconds. In Rust run it on `tokio::task::spawn_blocking` so it does not stall the executor.
- A hash from a client (not your database) can carry a huge cost. Both lanes refuse a cost above 14 without computing it. Raise the ceiling with `Hash.MaxCost` (Go) or `Hash::check_with_max_cost` (Rust).
- Passwords longer than 72 bytes are truncated by bcrypt, as in PHP.
- Do not expose an open encrypt or decrypt endpoint on the real `APP_KEY`: anyone could read or forge your encrypted cookies. The demo derives a key from `APP_KEY` (HMAC-SHA256 with a fixed label); do the same.

### Go deeper

- Details: [ARCHITECTURE.md](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md), the signed URLs and the Crypt and Hash sections
- Demos: <a href="/demo/signed" target="_self">/demo/signed</a> signs in one lane, verifies in another and tampers with the link; <a href="/demo/crypt" target="_self">/demo/crypt</a> shows payloads, a cookie set in one lane and read in another, and hashes checked across PHP, Rust and Go.
- [Rust API](/reference/rust) and [Go API](/reference/go)
- Related: [Storage](/features/storage) uses signed URLs for local-disk temporary links.

::::
