# Lane files

The whole file behind the snippets in [Send work](/send-work) and [Jobs, events, cache](/send-jobs), for the side you pick: Laravel's routes, the Rust lane or the Go lane. Do the [set-up](/send-work#set-up) first, save the file, then start `php artisan laneshift:dev` again, and `php artisan queue:work` in a second terminal.

::: code-group

```php [PHP routes]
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
