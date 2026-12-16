//! The whole lane with helpers. Run: LANESHIFT_CONFIG=storage/laneshift/config.json REDIS_URL=... cargo run
use axum::{routing::{get, post}, Json, Router};
use laneshift::prelude::*;
use serde::{Deserialize, Serialize};

#[derive(Serialize, Deserialize)]
struct Product {
    id: i64,
    name: String,
}

#[tokio::main]
async fn main() -> laneshift::Result<()> {
    let app = boot().await?;

    app.queue().handle("thumb", |job| async move { println!("resize {}", job.args); Ok(()) });
    let q = app.queue();
    tokio::spawn(async move { let _ = q.work("rust").await; });

    let router = Router::new()
        .route("/product/7", get({
            let app = app.clone();
            move |ctx: Ctx| async move {
                // cache + typed value + lock in one expression each
                let p: Product = app.cache().remember("product:7", 60, || async { Product { id: 7, name: "Lamp".into() } }).await.unwrap();
                ctx.log().info("served", json!({"id": p.id}));
                Json(json!({"product": p.name, "user": ctx.user_id(), "beta": ctx.flag("beta").await.unwrap_or(false)}))
            }
        }))
        .route("/save", post(|_: Csrf, auth: Auth| async move { format!("saved by {}", auth.id()) })) // 419 / 401
        .throttle(&app, "api", 60)
        .web(&app); // trace + maintenance + session + CSRF
    let l = tokio::net::TcpListener::bind("127.0.0.1:7001").await?;
    // connect info gives `throttle` the peer address
    axum::serve(l, router.into_make_service_with_connect_info::<std::net::SocketAddr>()).await?;
    Ok(())
}
