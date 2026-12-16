# Send work

How to hand something from one side to another. **The app** is Laravel. **A lane** is another server next to it.
First start everything: [Quick start](/quick-start).

## What works

| Send | PHP, Rust, Go |
|---|---|
| [Web request](#web-request) | yes |
| [Queued job](/send-jobs#queued-job) | yes |
| [Event to browsers](/send-jobs#event) | yes |
| [Cache value](/send-jobs#cache-value) | yes |
| [Logged-in user](#logged-in-user) | yes |

Jobs and cache values go from any side to any other. Only Laravel logs people in, unless the lane is a [Laravel Rust or Go app](/features/laravel-frameworks). One lane cannot listen for another lane's events.

Do the set-up on this page once. Then: web requests and the logged-in user are below; [jobs, events and cache values](/send-jobs) are on the next page.

## Set up once {#set-up}

After the [Quick start](/quick-start). These examples also need the PHP `redis` extension and a Redis server on `127.0.0.1:6379`.

In `.env`, set these (replace the lines that are already there):

```ini
SESSION_DRIVER=redis
CACHE_STORE=redis
QUEUE_CONNECTION=redis
REDIS_PREFIX=
CACHE_PREFIX=shop_cache_
REDIS_URL=redis://127.0.0.1:6379
DATABASE_URL=sqlite:///full/path/to/shop/database/database.sqlite
```

`REDIS_URL` and `DATABASE_URL` are for the lanes. Use your own full path.

In `config/laneshift.php`, make these the two routes:

```php
'routes' => [
    ['path' => '/rust/*', 'lane' => 'rust'],
    ['path' => '/go/*', 'lane' => 'go'],
],
```

Then add the libraries to your lanes, from the Laravel folder:

::: code-group

```bash [Rust]
cd lanes/rust
cargo add --path ../../vendor/dply-io/laneshift/crates/laneshift
cargo add axum serde_json
cargo add tokio --features rt-multi-thread,macros
cargo add reqwest --no-default-features
```

```bash [Go]
cd lanes/go
go mod edit -require=github.com/dply-io/laneshift/go@v0.0.0 \
  -replace=github.com/dply-io/laneshift/go=../../vendor/dply-io/laneshift/go
# first save main.go (see "Lane files"), then:
go mod tidy
```

:::

The snippets come from three full files: the PHP routes, the Rust lane and the Go lane. They are on one page, [Lane files](/send-lane-files). Copy the ones you use, then start `php artisan laneshift:dev` again, and `php artisan queue:work` in a second terminal.


## Web request

Call the **proxy**, not the lane. The route map picks who answers. Send the `Cookie` header on, or the other side sees a guest.
For a POST to a Laravel route, send the `X-XSRF-TOKEN` header on too.

::: code-group

```php [PHP]
$reply = Http::withHeaders(['Cookie' => $request->header('Cookie', '')])
    ->get('http://127.0.0.1:8080/go/whoami')->body();
```

```rust [Rust]
let cookie = headers.get("cookie").and_then(|v| v.to_str().ok()).unwrap_or("");
let body = reqwest::Client::new()
    .get("http://127.0.0.1:8080/go/whoami")
    .header("cookie", cookie)
    .send().await.expect("send")
    .text().await.expect("body");
```

```go [Go]
req, err := http.NewRequest("GET", "http://127.0.0.1:8080/rust/whoami", nil)
must(err)
req.Header.Set("Cookie", r.Header.Get("Cookie"))
res, err := http.DefaultClient.Do(req)
must(err)
defer res.Body.Close()
body, _ := io.ReadAll(res.Body)
```

:::

## Logged-in user

Log in with Laravel as usual. Lanes read the same cookie. A job has no user, so put the id in its data.

::: code-group

```php [PHP]
auth()->id();
```

```rust [Rust]
let session = Session::load(&ls, &headers).await.expect("session");
session.user_id // None for a guest
```

```go [Go]
// the handler is wrapped in sessions.Middleware(mux)
s := laneshift.FromContext(r.Context()) // nil for a guest
userID := s.UserID
```

:::
