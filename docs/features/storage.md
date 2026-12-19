# Storage and Broadcasting

A Rust or Go lane can use the same files as Laravel and send the same live events. Use it for uploads, download links and push updates that should not go through PHP.

::: info At a glance
- **Does:** gives Rust and Go the same disks as Laravel, and lets them send the same live events.
- **Need it when:** uploads, download links or push updates should not go through PHP.
- **Start with:** `php artisan laneshift:export-config`
:::

## Set it up in 5 minutes

The disks are the ones in your own `config/filesystems.php`, so `laneshift:add` generates nothing for it. It prints the steps and changes no file.

1. Preview: `php artisan laneshift:add storage --dry-run`. It prints `Nothing is generated for this feature: the steps below are all it needs.` and the one step: `php artisan laneshift:export-config` (the lanes read your disks from the file it writes).
2. Run it: `php artisan laneshift:export-config` prints `Wrote .../storage/laneshift/config.json`, with a `disks` section holding your `local`, `public` and any other disk.
3. Check it: [Check it works](#check-it-works) has what a lane's upload and signed link do.
4. Undo: there is nothing to undo; delete `storage/laneshift/config.json` if you want it gone.

## Do this

First, a disk for the files. Laravel's default `local` and `public` disks work as they are. This page uses one named `uploads`, which you add to `config/filesystems.php`:

```php
'uploads' => [
    'driver' => 'local',
    'root' => storage_path('app/uploads'),
    'url' => env('APP_URL').'/uploads',   // not under /storage/: Laravel's own `local` disk serves that
    'visibility' => 'private',
    'serve' => true,                      // Laravel answers signed links to it
    'throw' => false,
],
```

Set `APP_URL` to the address people use (the proxy's: `http://127.0.0.1:8080` in development). It is part of every link a disk signs. For events, install and start Reverb as on [Jobs, events and cache values](/send-jobs#event).

Run `php artisan laneshift:export-config` (`laneshift:dev` does it for you) so the lanes get your disks and broadcast settings. Then save a file and send an event (for the shared keys, see [Before you start](/quick-start#before-you-start)):

::: code-group
```php [PHP]
Storage::disk('uploads')->put('reports/q3.csv', $csv);
broadcast(new OrderShipped($order));
```
```rust [Rust]
ls.disk("uploads")?.put("reports/q3.csv", csv.as_bytes(), Default::default()).await?;
ls.broadcast().event(&["orders"], "OrderShipped", &json!({"id": 7}), None).await?;
```
```go [Go]
disk, _ := laneshift.NewStorage(cfg).Disk("uploads")
disk.Put(ctx, "reports/q3.csv", csv, nil)

bc, _ := laneshift.NewBroadcast(cfg)
bc.Event(ctx, []string{"orders"}, "OrderShipped", map[string]any{"id": 7}, "")
```
:::

What a lane cannot do (S3 coverage, upload size, Reverb): [Limits](/reference/limits#storage-and-broadcasting).

## Check it works

`Storage::disk('uploads')->exists('reports/q3.csv')` is `true` in PHP after a lane saved the file. A browser listening with `Echo.channel('orders').listen('.OrderShipped', ...)` receives the lane's event (the `listen.mjs` script on [Jobs, events and cache values](/send-jobs#check-it-works) shows it without a browser).

A link a lane signs is the link PHP signs. With the same `APP_KEY` and the same path, expiry and host, all three print the same line:

```text
http://127.0.0.1:8080/uploads/reports/q3.csv?expires=1797520133&signature=…
```

Open it: you get the file. Change a character of the signature, or drop it: you get `403`. A Rust lane's `disk.verify_signed_url(&url)` returns `Ok(())` for the full URL; Go's `disk.VerifySigned` takes the **request URI** (path and query: `r.RequestURI`), and a full URL gives `laneshift: invalid signature`.

Upload (a PNG, then a file that is HTML saved as `evil.php`), with the lane's handler from [Accept an upload](#accept-an-upload):

```text
stored avatars/liCtYMlOIEQNazhRYInJ6KYRZKR3Ekocqpry0uZa.png
error: storage: uploaded file type not allowed       (Rust)
error: laneshift: uploaded file type not allowed     (Go)
```

A 6 MB PNG against `max_size` of 5 MiB gives `error: storage: uploaded file too large` (Rust) or `error: laneshift: uploaded file too large` (Go), and nothing is written. A Rust handler that takes the body as `axum::body::Bytes` is also held to axum's own limit of 2 MB: a bigger upload never reaches `max_size`, the lane closes the connection, and the proxy answers `502 laneshift: lane rust unavailable`. Raise it on the route with `.layer(axum::extract::DefaultBodyLimit::max(10 << 20))`, above your `max_size`.

::: warning Common mistakes
- **A signed link to a disk answers `404` from PHP** — the disk's `url` is under `/storage/`, where Laravel's `local` disk answers first. Use another prefix such as `/uploads`.
- **`laneshift: invalid signature` from Go's `VerifySigned`** — pass the request URI, not the full URL.
- **`disk [uploads] is not configured` (Rust) or `laneshift: disk "uploads" is not configured` (Go)** — the export is older than the disk, or the name is wrong. Run `php artisan laneshift:export-config`.
- **Local disk URL fails to verify** — the link signs its path and query, so verify against the same disk `url` path and `APP_KEY`. [Gotchas](#gotchas)
- **Upload gets no extension, or Go stores it as `application/octet-stream`** — only a few passive types are kept. Set `allowed_extensions` (Rust) or `AllowedExtensions` (Go) to refuse the rest. [Accept an upload](#accept-an-upload)
:::

## Try it

Step through an S3 presigned URL and a Pusher auth signature and watch the real HMACs being built.

<TryIt>

<StorageBroadcast/>

</TryIt>

:::: details How it matches Laravel

A lane reads and writes the same files Laravel does, and it can push realtime events to the same Reverb or Pusher server. Disks and broadcast settings come from your Laravel config, so you configure them once. You care because uploads, signed download links and "order shipped" pushes can then be served from a Rust or Go lane without a PHP round trip.

Both halves are configured by `laneshift:export-config` (it writes `disks` and `broadcast` into the lane config, file mode `0600`, secrets included). In Rust, `ls` below is a connected `Laneshift` handle (`Laneshift::connect(Config::load_from_root(..)?)`). In Go, `cfg` comes from `laneshift.LoadConfig("")`.

### Storage

### Open a disk and read or write files

A lane opens a disk by name from the `disks` config. Paths follow Flysystem: relative to the disk root, `a//b` and `./a` are tidied, `..` that would leave the root is an error, control characters are rejected.

::: code-group
```php [PHP]
$disk = Storage::disk('uploads');
$disk->put('reports/q3.csv', $csv);
$disk->exists('reports/q3.csv');
$disk->url('reports/q3.csv');
```
```rust [Rust]
let disk = ls.disk("uploads")?;               // same as Storage::disk(ls.config(), "uploads")
disk.put("reports/q3.csv", csv.as_bytes(), PutOptions::default()).await?;
disk.exists("reports/q3.csv").await?;
disk.url("reports/q3.csv")?;
```
```go [Go]
st := laneshift.NewStorage(cfg)
disk, _ := st.Disk("uploads")
disk.Put(ctx, "reports/q3.csv", csv, nil)
ok, _ := disk.Exists(ctx, "reports/q3.csv")
u, _ := disk.URL("reports/q3.csv")
```
:::

The other calls are `get`, `delete`, `size` and `list(dir)` (`Get`, `Delete`, `Size`, `List` in Go).

### Temporary URLs

Ask a disk for a link that stops working at a given time.

::: code-group
```php [PHP]
$disk->temporaryUrl('reports/q3.csv', now()->addMinutes(5));
```
```rust [Rust]
// expires_at is a unix timestamp
let url = disk.temporary_url("reports/q3.csv", chrono::Utc::now().timestamp() + 300)?;
disk.verify_signed_url(&url)?;   // Err("invalid") or Err("expired")
```
```go [Go]
u, _ := disk.TemporaryURL(ctx, "reports/q3.csv", time.Now().Add(5*time.Minute))
err := disk.VerifySigned(r.RequestURI) // ErrSignature or ErrExpired
mux.Handle("/storage/", disk)          // Disk.ServeHTTP serves a local disk
```
:::

* **S3** disks return a SigV4 presigned URL, byte for byte what the AWS SDK for PHP (and so Laravel) produces. Works with a custom `endpoint` and `use_path_style_endpoint` (MinIO and friends).
* **Local** disks return a Laravel signed URL (`?expires=...&signature=...`, HMAC-SHA256 with `APP_KEY`, see [Signed URLs](/features/signed-urls)) under the disk's serve path (`/storage/...`, or the path of the disk's `url`). `APP_PREVIOUS_KEYS` are accepted when verifying.
* In Go, `Disk.ServeHTTP` serves a local disk: public disks are open, private ones need a valid, unexpired signature. It sends `nosniff`, and `application/octet-stream` for a file with no known extension.
* If your lane checks CSRF on an upload route, cap the body first (`http.MaxBytesReader`): Go's `VerifyCSRF` reads up to 8 MiB of a form or JSON body to find `_token`, which it checks before the headers.

### Accept an upload

`Upload` stores a multipart file the way `$request->file('avatar')->store('avatars', 'uploads')` does: `<dir>/<40 random chars>.<ext>`, and it returns the stored path.

::: code-group
```php [PHP]
$path = $request->file('avatar')->store('avatars', 'uploads');
```
```rust [Rust]
// body: the raw request bytes; content_type: the request's Content-Type header
let opts = UploadOptions { max_size: Some(5 << 20), allowed_extensions: vec!["png".into(), "jpg".into()] };
let path = Upload::from_multipart_with(&disk, "avatars", content_type, &body, "avatar", &opts).await?;
```
```go [Go]
path, err := laneshift.Upload{
    Disk:              disk,
    Dir:               "avatars",
    MaxSize:           5 << 20,
    AllowedExtensions: []string{"png", "jpg"},
}.FromMultipart(ctx, r, "avatar")
```
:::

Uploads are not trusted:

* The client's file name and `Content-Type` are ignored. In both lanes the extension and stored type come from the file's **content** (png, jpg, gif, webp, pdf, zip, or `txt` for plain text; anything else gets no extension), so a `.php` or `.html` name cannot reach the disk.
* Text that starts with a tag (HTML, SVG, any XML) is stored as `application/octet-stream` with no extension, in both lanes.* Both lanes limit the file: Rust with `UploadOptions { max_size, allowed_extensions }` passed to `Upload::from_multipart_with`, Go with `Upload.MaxSize` and `Upload.AllowedExtensions`. A file that is too big or of another type is an error and nothing is written. The extension checked is the one guessed from the content, so a file of unknown type (extension `""`) is refused whenever a list is set.

### Broadcasting

### Send an event

An event goes to one or more channels over the Pusher HTTP API, signed like Laravel's `PusherBroadcaster`. Pass a `socket_id` to leave the sender out (`toOthers()`).

::: code-group
```php [PHP]
broadcast(new OrderShipped($order))->toOthers();
```
```rust [Rust]
let b = ls.broadcast();
b.event(&["private-orders.1"], "OrderShipped", &json!({"id": 7}), Some("1234.5678")).await?;
```
```go [Go]
bc, _ := laneshift.NewBroadcast(cfg)
bc.Event(ctx, []string{"private-orders.1"}, "OrderShipped", map[string]any{"id": 7}, "1234.5678")
```
:::

### Authorise a private or presence channel

`POST /broadcasting/auth` receives `channel_name` and `socket_id` and answers `{"auth":"key:sig"}` (presence channels add `channel_data`). Whether the user may join is your decision, not the library's.

::: code-group
```php [PHP]
// routes/channels.php + POST /broadcasting/auth
Broadcast::channel('room.{id}', fn ($user, $id) => ['id' => $user->id, 'name' => $user->name]);
```
```rust [Rust]
use axum::{extract::State, http::StatusCode, response::{IntoResponse, Response}, Form, Json};
use laneshift::{broadcast::PresenceUser, Laneshift, Session};

#[derive(serde::Deserialize)]
struct AuthRequest { socket_id: String, channel_name: String }

// your rule, as in routes/channels.php: may this user join this channel?
async fn is_member(_user_id: &str, _channel: &str) -> bool { false }

async fn broadcasting_auth(State(ls): State<Laneshift>, session: Session, Form(req): Form<AuthRequest>) -> Response {
    let Some(user_id) = session.user_id else { return StatusCode::FORBIDDEN.into_response() };
    if !is_member(&user_id, &req.channel_name).await {
        return StatusCode::FORBIDDEN.into_response();
    }
    let me = PresenceUser { id: user_id.to_string(), info: None };
    match ls.broadcast().auth(&req.channel_name, &req.socket_id, Some(&me)) {
        Ok(signed) => Json(signed).into_response(),
        Err(_) => StatusCode::FORBIDDEN.into_response(),
    }
}
```
```go [Go]
// your rule, as in routes/channels.php: may this user join this channel?
isMember := func(userID, channel string) bool { return false }

// return ok=false for a 403: no signed-in user, or not a member of this channel
mux.Handle("POST /broadcasting/auth", bc.AuthHandler(
    func(r *http.Request, channel string) (*laneshift.ChannelUser, bool) {
        s := laneshift.FromContext(r.Context()) // behind the session middleware
        if s == nil || !s.Authenticated() || !isMember(s.UserID, channel) {
            return nil, false
        }
        return &laneshift.ChannelUser{ID: s.UserID}, true
    }))
```
:::

Only `private-` and `presence-` channels are authorised; public channels are refused, as in Laravel. Channel names must match `[-a-zA-Z0-9_=@,.;]+` (164 chars max) and socket ids look like `123.456`.

### Check a request without sending it

Useful in tests, or to stand in for the server.

::: code-group
```rust [Rust]
let reqs = b.prepare_event(&["orders"], "OrderShipped", &json!({"id": 7}), None, now)?; // url, body, string_to_sign, auth_signature
b.verify_request("POST", path, &query_pairs, &body, now)?;
b.verify_auth("presence-room.1", &socket_id, &auth, Some(&channel_data));
```
```go [Go]
path, rawQuery, body, err := bc.EventRequest([]string{"orders"}, "OrderShipped", data, "", time.Now())
err = laneshift.VerifyEventRequest(r, body, key, secret, time.Now())
```
:::

### What goes on the wire

`event` POSTs `{"name", "data", "channel" | "channels", "socket_id"}` to `/apps/{app_id}/events` with `auth_key`, `auth_timestamp`, `auth_version=1.0` and `body_md5` in the query, then `auth_signature = hmac_sha256(secret, "POST\n<path>\n<sorted k=v&...>")`. `data` is a JSON string encoded the way PHP does it (`/` escaped, non-ASCII as `\uXXXX`), so the bytes match what Laravel sends. More than 100 channels are split into several requests. `auth` signs `socket_id:channel` (plus `:channel_data` for presence channels); `user_info` is left out when empty, like pusher-php-server.

### Config

| Option | Where | Default | Meaning |
|---|---|---|---|
| `disks.<name>.driver` | lane config (`config/filesystems.php`) | `local` | `local` or `s3` |
| `disks.<name>.root`, `url`, `visibility` | same | none | Local directory (S3: key prefix), public base URL, `public` or `private` |
| `disks.<name>.bucket`, `region`, `key`, `secret` | same | none | S3 credentials and location |
| `disks.<name>.endpoint`, `use_path_style_endpoint` | same | none, `false` | Custom S3 endpoint (MinIO) |
| `disks.<name>.serve` | same (Go) | `false` | Local disk is served by Laravel (signed URLs for private disks) |
| `broadcast.driver` | lane config (`config/broadcasting.php`) | `reverb` | `reverb` or `pusher` |
| `broadcast.app_id`, `key`, `secret`, `host`, `port`, `scheme` | same, else `REVERB_*` / `PUSHER_*` env | env | Server address and credentials |
| `APP_KEY`, `APP_PREVIOUS_KEYS` | env | none | Sign and verify local temporary URLs |
| `APP_URL` | env (Go) | none | Host prepended to local temporary URLs (`Storage.BaseURL`) |
| `Upload.MaxSize`, `AllowedExtensions`, `MaxMemory` | Go struct fields | 2 MiB (negative: unlimited), any, 32 MiB | Upload limits |
| `UploadOptions.max_size`, `allowed_extensions` | Rust struct fields | unlimited, any | Upload limits |

### Gotchas

* Rust has no static `Storage::disk("s3")`: use `ls.disk("s3")` or `Storage::disk(&config, "s3")`. `temporary_url` takes a unix timestamp, Go takes a `time.Time`.
* A local disk's signed URL covers the path and query, not the host, as in Laravel, so each language accepts the others' links. The host differs: Go prepends `APP_URL` (or `Storage.BaseURL`) as Laravel uses the app's root; Rust uses the disk `url`'s own host, or none.
* `Upload::from_multipart` (Rust) takes the whole body in memory; the caller still caps the request body, because `max_size` is checked after the body has been read.
* S3: large `Put`s go out as a multipart upload (16 MiB threshold, 8 MiB parts, aborted if a part fails).
* The Rust and Go presence user types are `PresenceUser` and `ChannelUser` respectively; `info` is omitted when empty.
* Not in the wrapped helpers yet (see [helpers](/reference/helpers)), so there is no `[Helpers]` variant.
* Tested: local URLs, `url()` and path normalisation against real Laravel and Flysystem; S3 presigns against `aws-sdk-php`; event requests and channel auth byte for byte against `pusher-php-server`. S3 operations run against an in-process fake; MinIO and a real Reverb were not used.

### Go deeper

* Details: the storage and broadcasting section of ARCHITECTURE.md, and [Signed URLs](/features/signed-urls) for the local URL signature.
* Demos: <a href="/demo/storage" target="_self">/demo/storage</a> (upload through PHP, Rust or Go, list the same disk from all three, open valid, tampered and expired links) and <a href="/demo/broadcast" target="_self">/demo/broadcast</a> (signed request and delivery over WebSocket; the Rust or Go lane hosts a small Pusher-protocol receiver unless `REVERB_*` is set and Reverb is running).
* [Rust API](/reference/rust) and [Go API](/reference/go).

::::
