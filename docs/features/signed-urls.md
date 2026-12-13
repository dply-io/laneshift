# Signed URLs

A signed link lets someone open one thing without logging in, and stops working if they change it. Make it in any lane and check it in any other. Use it for downloads and email confirmations.

## Do this

Make a link that lasts ten minutes, and check it. See [Before you start](/quick-start#before-you-start) first.

::: code-group
```php [PHP]
$url = URL::temporarySignedRoute('files.download', now()->addMinutes(10), ['id' => 42]);

Route::get('/files/{id}', $download)->name('files.download')->middleware('signed');
```
```rust [Rust]
let url = ls.signed().make("https://app.test/files/42", Some(now + 600)); // unix seconds

ls.signed().verify(&url, &[])?; // Err on a changed or expired link
```
```go [Go]
signed, _ := laneshift.NewSignedFromConfig(cfg)
url := signed.Make("https://app.test/files/42", time.Now().Add(10*time.Minute))

mux.Handle("GET /files/{id}", signed.Middleware()(handler)) // 403 if changed or expired
```
:::

## Check it works

Open the link: you get the file. Change one character of `42` or of the signature and open it again: you get `403`.

## Try it

<SignedUrls/>

Sign a link, change one character, and watch it fail. Set an expiry in the past to see `Expired` instead of `Invalid`.

:::: details How it matches Laravel

A lane can sign and verify the same links Laravel does. A link made in PHP verifies in Rust or Go, and the reverse, byte for byte. Use it for download links, email confirmations and anything else a visitor should open without logging in but must not be able to edit.

### Sign a link

The signature is the lowercase hex HMAC-SHA256 of the full URL, keyed by `APP_KEY`. Query keys are sorted (what `signedRoute` does with `ksort`) and `expires` is included for temporary links.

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
Route::get('/files/{id}', fn ($id) => /* ... */)->name('files.download')->middleware('signed');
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

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `APP_KEY` | `.env` / config `app_key` | none | Signs new links and verifies. Used as the raw string. |
| `APP_PREVIOUS_KEYS` | `.env` / config `previous_keys` | empty | Extra keys accepted when verifying; signing never uses them. |

### Gotchas

- The key is the raw `APP_KEY` string, `base64:` prefix included. Laravel hands it to `hash_hmac` undecoded, so the lanes do too. (Crypt is different, it does decode the prefix.)
- Rotating keys: put the old key in `APP_PREVIOUS_KEYS` and links already handed out keep working.
- A signature over `http://` does not verify against `https://`, same as Laravel. Behind the proxy, trust `X-Forwarded-Proto` and `X-Forwarded-Host`.
- Both failures should answer `403` (what Laravel's `signed` middleware does). Tell them apart only to say "your link expired".
- `Expired` needs a correct signature first. A tampered link is always `Invalid`.
- Absolute verification of a URL without a scheme and host fails in Go; use `VerifyRelative` for those.

### Go deeper

- Contract: [ARCHITECTURE.md §24](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md)
- Demo: <a href="/demo/signed" target="_self">/demo/signed</a> signs in PHP, Rust or Go, verifies in another lane, and tampers with the link.
- [Rust API](/reference/rust) and [Go API](/reference/go)
- Related: [Storage](/features/storage) uses signed URLs for local-disk temporary links.

::::
