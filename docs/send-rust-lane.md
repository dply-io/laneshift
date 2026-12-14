# Rust lane file

The whole Rust lane behind the snippets in [Send work](/send-work). Do the [set-up](/send-work#set-up) first, save this file, then start `php artisan laneshift:dev` again.

```rust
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
