# Send work

How to hand something from one side to another. **The app** is Laravel. **A lane** is another server next to it.
First start everything: [Quick start](/quick-start).

## What works

| Send | PHP, Rust, Go |
|---|---|
| [Web request](#web-request) | yes |
| [Queued job](#queued-job) | yes |
| [Event to browsers](#event) | yes |
| [Cache value](#cache-value) | yes |
| [Logged-in user](#logged-in-user) | yes |

Jobs and cache values go from any side to any other. Only Laravel logs people in. One lane cannot listen for another lane's events.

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
# save main.go (below), then:
go mod tidy
```

:::

The snippets below come from these files. Copy a file, then start `php artisan laneshift:dev` again, and `php artisan queue:work` in a second terminal.

::::: details Full lane files
::: code-group

```php [PHP]
// routes/web.php (add to the end)
use Illuminate\Http\Request;
use Illuminate\Support\Facades\{Cache, Http};

Route::get('/php/call', fn (Request $request) => Http::withHeaders(['Cookie' => $request->header('Cookie', '')])
    ->get('http://127.0.0.1:8080/go/whoami')->body());
Route::get('/php/jobs', function () {
    foreach (['rust', 'go'] as $lane) {
        dispatch(new \Laneshift\Bridge\RunLaneJob($lane, 'ping', ['from' => 'php']))->onQueue($lane);
    }
    return "queued\n";
});
Route::get('/php/cache-put', function () {
    Cache::put('from-php', 'hello from php', 600);
    return "ok\n";
});
Route::get('/php/cache-get', fn () => [Cache::get('from-rust'), Cache::get('from-go')]);
Route::get('/php/broadcast', function () {
    broadcast(new \App\Events\OrderShipped); // only after "Event" below
    return "sent\n";
});
```

```rust [Rust]
// lanes/rust/src/main.rs
use axum::{extract::State, http::HeaderMap, routing::get, Router};
use laneshift::{Config, Laneshift, Session, Value};
use serde_json::json;
use std::time::Duration;

async fn whoami(State(ls): State<Laneshift>, headers: HeaderMap) -> String {
    let session = Session::load(&ls, &headers).await.expect("session");
    format!("rust sees user {:?}\n", session.user_id)
}

// web request to a route in another lane
async fn call(headers: HeaderMap) -> String {
    let cookie = headers.get("cookie").and_then(|v| v.to_str().ok()).unwrap_or("");
    let body = reqwest::Client::new()
        .get("http://127.0.0.1:8080/go/whoami")
        .header("cookie", cookie)
        .send().await.expect("send")
        .text().await.expect("body");
    format!("rust got: {body}")
}

async fn jobs(State(ls): State<Laneshift>) -> String {
    let queue = ls.queue().expect("queue");
    queue.push_to("go", "go", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push go");
    queue.push_to("php", "default", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push php");
    "queued\n".into()
}

async fn cache_put(State(ls): State<Laneshift>) -> String {
    ls.cache().expect("cache").put("from-rust", &Value::str("hello from rust"), Duration::from_secs(600)).await.expect("put");
    "ok\n".into()
}

async fn cache_get(State(ls): State<Laneshift>) -> String {
    let cache = ls.cache().expect("cache");
    let mut out = String::new();
    for key in ["from-php", "from-go", "from-rust", "number"] {
        out += &format!("{key}: {:?}\n", cache.get(key).await.expect("get"));
    }
    out
}

async fn broadcast(State(ls): State<Laneshift>) -> String {
    ls.broadcast().event(&["orders"], "shipped", &json!({"from": "rust"}), None).await.expect("broadcast");
    "sent\n".into()
}

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let ls = Laneshift::connect(Config::load("../../storage/laneshift/config.json")?).await?;

    let worker = ls.clone();
    tokio::spawn(async move {
        worker.queue()?.work("rust", |job| async move {
            println!("rust ran {} {}", job.handler, job.args);
            Ok(())
        }).await
    });

    let app = Router::new()
        .route("/__laneshift/health", get(|| async { r#"{"ok":true,"lane":"rust"}"# }))
        .route("/rust/whoami", get(whoami))
        .route("/rust/call", get(call))
        .route("/rust/jobs", get(jobs))
        .route("/rust/cache-put", get(cache_put))
        .route("/rust/cache-get", get(cache_get))
        .route("/rust/broadcast", get(broadcast))
        .with_state(ls);
    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let listener = tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await?;
    Ok(axum::serve(listener, app).await?)
}
```

```go [Go]
// lanes/go/main.go
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	cfg, err := laneshift.LoadConfig("../../storage/laneshift/config.json")
	must(err)
	rdb, err := cfg.NewRedis()
	must(err)
	sessions, err := laneshift.NewSessionManager(cfg, rdb, nil)
	must(err)
	cache := laneshift.NewCacheFromConfig(rdb, cfg)
	queue := laneshift.NewQueue(cfg, rdb, nil, "go")
	events, err := laneshift.NewBroadcast(cfg)
	if err != nil {
		log.Println("broadcast:", err)
	}

	go func() {
		must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
			log.Printf("go ran %s %s", job.Handler, job.Args)
			return nil
		}))
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"lane":"go"}`)
	})
	mux.HandleFunc("GET /go/whoami", func(w http.ResponseWriter, r *http.Request) {
		s := laneshift.FromContext(r.Context())
		if s == nil {
			fmt.Fprintln(w, "go sees a guest")
			return
		}
		fmt.Fprintln(w, "go sees user", s.UserID)
	})
	mux.HandleFunc("GET /go/call", func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequest("GET", "http://127.0.0.1:8080/rust/whoami", nil)
		must(err)
		req.Header.Set("Cookie", r.Header.Get("Cookie"))
		res, err := http.DefaultClient.Do(req)
		must(err)
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		fmt.Fprintf(w, "go got: %s", body)
	})
	mux.HandleFunc("GET /go/jobs", func(w http.ResponseWriter, r *http.Request) {
		data := map[string]any{"from": "go"}
		_, err := queue.PushTo(r.Context(), "rust", "rust", "Ping", "ping", data, 0)
		must(err)
		_, err = queue.PushTo(r.Context(), "default", "php", "Ping", "ping", data, 0)
		must(err)
		fmt.Fprintln(w, "queued")
	})
	mux.HandleFunc("GET /go/cache-put", func(w http.ResponseWriter, r *http.Request) {
		must(cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute))
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /go/cache-get", func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"from-php", "from-go", "from-rust", "number"} {
			v, ok, err := cache.Get(r.Context(), key)
			fmt.Fprintln(w, key, v, ok, err)
		}
	})
	mux.HandleFunc("GET /go/broadcast", func(w http.ResponseWriter, r *http.Request) {
		must(events.Event(r.Context(), []string{"orders"}, "shipped", map[string]any{"from": "go"}, ""))
		fmt.Fprintln(w, "sent")
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	log.Fatal(http.ListenAndServe("127.0.0.1:"+port, sessions.Middleware(mux)))
}
```

:::
:::::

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

## Queued job

Use one queue per lane, named like the lane: `rust`, `go`. Jobs for PHP go on `default`, run by `php artisan queue:work`.

**1.** Laravel needs this class. Save it as `app/Bridge/RunLaneJob.php`:

```php [PHP]
<?php

namespace Laneshift\Bridge;

use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

class RunLaneJob implements ShouldQueue
{
    use Queueable;

    public array $args;

    public function __construct(public string $lane, public string $handler, public array $payload = [])
    {
        $this->args = $payload;
    }

    public function handle(): void
    {
        if ($this->lane !== 'php') {
            $this->release(5);

            return;
        }
        // Go fills $payload, Rust fills $args
        logger("php ran {$this->handler}", $this->payload ?? $this->args);
    }
}
```

**2.** Add `"Laneshift\\Bridge\\": "app/Bridge/"` to `autoload.psr-4` in `composer.json`, then run `composer dump-autoload`.

**3.** Send. To reach another lane, change the lane and queue name.

::: code-group

```php [PHP]
dispatch(new \Laneshift\Bridge\RunLaneJob('rust', 'ping', ['from' => 'php']))->onQueue('rust');
```

```rust [Rust]
let queue = ls.queue().expect("queue");
// lane, then queue
queue.push_to("go", "go", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push");
queue.push_to("php", "default", "Ping", "ping", &json!({"from": "rust"}), None).await.expect("push");
```

```go [Go]
data := map[string]any{"from": "go"}
// queue, then lane
_, err := queue.PushTo(r.Context(), "rust", "rust", "Ping", "ping", data, 0)
must(err)
_, err = queue.PushTo(r.Context(), "default", "php", "Ping", "ping", data, 0)
must(err)
```

:::

**4.** Run them in the lane (the PHP side is step 1):

::: code-group

```rust [Rust]
ls.queue()?.work("rust", |job| async move {
    println!("rust ran {} {}", job.handler, job.args);
    Ok(())
}).await
```

```go [Go]
must(queue.Work(context.Background(), "go", func(ctx context.Context, job *laneshift.Job) error {
    log.Printf("go ran %s %s", job.Handler, job.Args)
    return nil
}))
```

:::

## Event

PHP, Rust and Go can send an event to **browsers**, through Laravel Reverb. Install it once:

```bash
php artisan install:broadcasting --reverb --without-node --no-interaction
```

Reverb wants port 8080, which the proxy has. In `.env`, set `REVERB_PORT=8081` and `REVERB_SERVER_PORT=8081`.
Then start `php artisan reverb:start`, and start `php artisan laneshift:dev` again.

Laravel also needs the event. Run `php artisan make:event OrderShipped` and make `app/Events/OrderShipped.php` this:

```php [PHP]
<?php

namespace App\Events;

use Illuminate\Broadcasting\Channel;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;

class OrderShipped implements ShouldBroadcastNow
{
    public function __construct(public string $from = 'php') {}

    public function broadcastOn(): array
    {
        return [new Channel('orders')];
    }

    public function broadcastAs(): string
    {
        return 'shipped';
    }
}
```

::: code-group

```php [PHP]
broadcast(new \App\Events\OrderShipped);
```

```rust [Rust]
ls.broadcast().event(&["orders"], "shipped", &json!({"from": "rust"}), None).await.expect("broadcast");
```

```go [Go]
events, err := laneshift.NewBroadcast(cfg)
must(err)
must(events.Event(r.Context(), []string{"orders"}, "shipped", map[string]any{"from": "go"}, ""))
```

:::

A browser listening on the `orders` channel gets `shipped`.

## Cache value

Everyone reads everyone's keys. Stick to strings and numbers.

::: code-group

```php [PHP]
Cache::put('from-php', 'hello from php', 600);
Cache::get('from-rust');
```

```rust [Rust]
let cache = ls.cache().expect("cache");
cache.put("from-rust", &Value::str("hello from rust"), Duration::from_secs(600)).await.expect("put");
cache.get("from-php").await.expect("get");
```

```go [Go]
must(cache.Put(r.Context(), "from-go", "hello from go", 10*time.Minute))
v, ok, err := cache.Get(r.Context(), "from-php")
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
s.UserID
```

:::
