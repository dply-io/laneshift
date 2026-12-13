# Crypt and Hash

Encrypt a value in one lane and read it in another, or check a password that Laravel saved. Use it for shared cookies, tokens, and logins outside PHP.

## Do this

All lanes use the same `APP_KEY` (see [Before you start](/quick-start#before-you-start)).

::: code-group
```php [PHP]
$payload = Crypt::encryptString('secret');   // or Crypt::encrypt(['id' => 7])
$text = Crypt::decryptString($payload);
```
```rust [Rust]
let crypt = ls.crypt(); // key, previous keys and cipher from config
let payload = crypt.encrypt_string("secret")?;
let text = crypt.decrypt_string(&payload_from_php)?;
let v = crypt.decrypt(&payload_from_crypt_encrypt)?; // laneshift::Value, e.g. an array
```
```go [Go]
crypt, _ := laneshift.NewCryptFromConfig(cfg)
payload, _ := crypt.EncryptString("secret")
text, err := crypt.DecryptString(payloadFromPHP) // error on a bad MAC or payload
v, err := crypt.Decrypt(payloadFromCryptEncrypt) // arrays come back as *laneshift.Array
```
:::

## Check it works

Encrypt `secret` in PHP (`php artisan tinker`), paste the result into your Rust or Go lane and decrypt it. You get `secret` back.

## Try it

<CryptHash/>

Paste a payload or a hash. The widget parses them rather than computing them, because bcrypt and argon2id are intentionally expensive.

:::: details How it matches Laravel

Lanes can read and write Laravel's encrypted payloads and check its password hashes. That means a value encrypted in PHP can be decrypted in Rust or Go, and the reverse, and a password hashed by Laravel can be checked by a lane. Use it for shared cookies, tokens in transit, and logins handled outside PHP.

### Encrypt and decrypt

Payloads are base64 JSON `{iv, value, mac, tag}`: AES-256-CBC with an HMAC-SHA256 mac, or AES-256-GCM. `APP_PREVIOUS_KEYS` still decrypt. `encrypt_string` carries raw text (`Crypt::encryptString`); `encrypt` PHP-serializes the value first (`Crypt::encrypt`), so PHP gets its string, int or array back. Use the string pair when only text crosses the lane boundary.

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
```
```go [Go]
hash := laneshift.NewHash() // reads HASH_COST
h, _ := hash.Make("pw")
ok := hash.Check("pw", hashFromPHP)
rehash := hash.NeedsRehash(h)
```
:::

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `APP_KEY` | `.env` / config `app_key` | none | Encryption key. A `base64:` prefix is decoded; must be 32 bytes in Rust. |
| `APP_PREVIOUS_KEYS` | `.env` / config `previous_keys` | empty | Extra keys tried when decrypting. |
| `APP_CIPHER` | `.env` / config `cipher` | `AES-256-CBC` | Rust: `AES-256-GCM` switches encryption to GCM. Go: set `crypt.Cipher = "aes-256-gcm"`. |
| `HASH_COST` | environment | `12` | bcrypt cost for `make` and `needs_rehash`. Laravel's own name is `BCRYPT_ROUNDS`. |
| `Hash.MaxCost` | Go field | `14` | Highest bcrypt cost `Check` will verify. |

### Gotchas

- Decrypting accepts both CBC and GCM payloads whatever the configured cipher is; the cipher only picks what `encrypt` produces. Go also reads 128-bit keys, Rust only 32-byte keys.
- Bcrypt at cost 12 takes a couple of hundred milliseconds. In Rust run it on `tokio::task::spawn_blocking` so it does not stall the executor.
- A hash from a client (not your database) can carry a huge cost. Go refuses above `MaxCost`; Rust does not cap, so check the cost yourself first.
- Passwords longer than 72 bytes are truncated by bcrypt, as in PHP.
- Do not expose an open encrypt or decrypt endpoint on the real `APP_KEY`: anyone could read or forge your encrypted cookies. The demo derives a key from `APP_KEY` (HMAC-SHA256 with a fixed label); do the same.
- Signed URLs use `APP_KEY` differently: raw string, no `base64:` decoding. See [Signed URLs](/features/signed-urls).

### Go deeper

- Contract: [ARCHITECTURE.md §25](https://github.com/dply-io/laneshift/blob/main/ARCHITECTURE.md)
- Demo: <a href="/demo/crypt" target="_self">/demo/crypt</a> (payloads, a cookie set in one lane and read in another, hashes checked across PHP, Rust and Go).
- [Rust API](/reference/rust) and [Go API](/reference/go)

::::
