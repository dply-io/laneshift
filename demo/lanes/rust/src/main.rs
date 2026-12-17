//! Rust lane of the laneshift demo shop. Serves /search, /cart and /lane/rust/* (and the shadowed /api/v2/*).
mod canary;
mod contracts;
mod contracts_impl;
mod info;
mod inertia_demo;
mod lab;
mod media;
mod models;
mod parity;
mod r3;
mod shop;
mod widgets;

use axum::{
    extract::{ws::{Message, WebSocket, WebSocketUpgrade}, FromRef, Query, State},
    http::{HeaderMap, HeaderValue, StatusCode},
    response::{sse::{Event, KeepAlive, Sse}, IntoResponse, Response},
    routing::{get, post},
    middleware, Json, Router,
};
use laneshift::{prelude::{boot, App, Ctx, RouterExt}, Laneshift, Lock};
use models::Product;
use serde::Deserialize;
use serde_json::{json, Value as J};
use sqlx::SqlitePool;
use std::{collections::HashMap, time::Duration};

#[derive(Clone)]
pub(crate) struct AppState {
    pub(crate) app: App,
    pub(crate) ls: Laneshift,
    pub(crate) pool: SqlitePool,
}

impl FromRef<AppState> for Laneshift {
    fn from_ref(s: &AppState) -> Laneshift {
        s.ls.clone()
    }
}

/// JSON response tagged with the lane that produced it.
pub(crate) fn reply(status: u16, body: J) -> Response {
    let mut r = (StatusCode::from_u16(status).unwrap(), Json(body)).into_response();
    r.headers_mut().insert("x-served-by", HeaderValue::from_static("rust"));
    r
}

pub(crate) fn fail(e: impl std::fmt::Display) -> Response {
    reply(500, json!({"lane": "rust", "error": e.to_string()}))
}

#[tokio::main]
async fn main() {
    info::boot();
    // HELPER: one line boots config (LANESHIFT_CONFIG, SESSION_*), Redis and the DB from the env Laravel reads.
    std::sync::LazyLock::force(&parity::STARTED);
    let app = boot().await.expect("boot (LANESHIFT_CONFIG, REDIS_URL, DATABASE_URL, APP_KEY)");
    let ls = app.raw().clone();
    media::init_secret(&ls.config().app_key);
    let db_url = std::env::var("DATABASE_URL").expect("DATABASE_URL");
    let pool = SqlitePool::connect(&db_url).await.expect("open sqlite");
    lab::ensure_tables(&pool).await;
    let state = AppState { app: app.clone(), ls: ls.clone(), pool };

    // Worker for jobs addressed to the rust lane (queue "rust").
    let worker = state.clone();
    tokio::spawn(async move {
        // HELPER: register a handler by name, then work the queue (raw: `queue.work("rust", |job| ..)`).
        let q = worker.app.queue();
        let pool = worker.pool.clone();
        q.handle("record_event", move |job| {
            let pool = pool.clone();
            async move {
                    let origin = job.args.get("origin").and_then(|v| v.as_str()).unwrap_or("unknown").to_string();
                    let kind = job.args.get("kind").and_then(|v| v.as_str()).unwrap_or(&job.handler).to_string();
                    sqlx::query("INSERT INTO lane_events (origin, ran_in, kind, payload, created_at) VALUES (?,?,?,?,?)")
                        .bind(origin)
                        .bind("rust")
                        .bind(kind)
                        .bind(job.args.to_string())
                        .bind(chrono::Utc::now().format("%Y-%m-%d %H:%M:%S").to_string())
                        .execute(&pool)
                        .await
                        .map(|_| ())
                        .map_err(|e| e.to_string())
            }
        });
        let pool = worker.pool.clone();
        let app = worker.app.clone();
        q.handle("fulfil_order", move |job| {
            let (pool, app) = (pool.clone(), app.clone());
            async move { fulfil_order(&pool, &app, job.args).await }
        });
        let r = q.work("rust").await;
        eprintln!("queue worker stopped: {r:?}");
    });

    // Everything that does real work is held back while `php artisan down` is active; the lab page, the
    // maintenance status and the logs stay reachable so you can watch it happen.
    // RAW (fast path): the hot, session-less routes use the raw layers directly: no session lookup, no Ctx.
    let hot = Router::new()
        .route("/search", get(search))
        .route("/lane/rust/search", get(search))
        .route("/lane/rust/info", get(info::info))
        .route("/demo/canary-live/hit-rust", get(parity::canary_hit))
        .route("/export/products.csv", get(parity::export_csv))
        .route("/export/products.json", get(parity::export_json))
        .route("/lane/rust/export/products.csv", get(parity::export_csv))
        .route("/lane/rust/export/products.json", get(parity::export_json))
        .route("/lane/rust/tagged", get(parity::tagged))
        .route("/lane/rust/tagged/forget", post(parity::forget))
        .route("/lane/rust/rcache/catalog", get(parity::catalog))
        .route("/lane/rust/rcache/product", post(parity::update_product))
        .route("/demo/rcache/catalog", get(parity::catalog))
        .route("/api/v2/products", get(api_products))
        .layer(middleware::from_fn_with_state(ls.clone(), laneshift::axum_support::maintenance_layer))
        .layer(middleware::from_fn(laneshift::axum_support::trace_layer));
    // HELPER: `.web_api(&app)` = trace + maintenance + session in one call; handlers take `Ctx`.
    // Endpoints that sign, decrypt or store for whoever asks: signed-in visitors only outside a local stack.
    let private = Router::new()
        .route("/lane/rust/cache", get(cache_get).post(cache_put))
        .route("/lane/rust/signed/link", get(r3::signed_link))
        .route("/lane/rust/crypt/encrypt", post(r3::crypt_encrypt))
        .route("/lane/rust/crypt/decrypt", post(r3::crypt_decrypt))
        .route("/lane/rust/crypt/cookie", post(r3::cookie_set))
        .route_layer(middleware::from_fn_with_state(ls.clone(), parity::private_layer));
    let guarded = Router::new()
        .merge(private)
        .route("/cart", get(shop::cart)) // the mixed-lane shop's cart page (shop.rs), read from the PHP session
        .route("/lane/rust/session", get(session_info))
        .route("/lane/rust/csrf", post(csrf))
        .route("/lane/rust/cache/remember", get(cache_remember))
        .route("/lane/rust/lock", post(lock))
        .route("/lane/rust/queue", post(queue_push))
        .route("/lane/rust/products", get(products))
        .route("/lane/rust/whoami", get(lab::whoami))
        .route("/lane/rust/tokens", post(lab::mint))
        .route("/lane/rust/protected", get(lab::protected))
        .route("/lane/rust/limited", get(lab::limited).delete(lab::limited_reset))
        .route("/lane/rust/trace", get(lab::trace_info))
        .route("/lane/rust/flags", get(lab::flags))
        .route("/lane/rust/signed/download/{id}", get(r3::signed_download))
        .route("/lane/rust/signed/verify", post(r3::signed_verify))
        .route("/lane/rust/crypt/cookie", get(r3::cookie_get))
        .route("/lane/rust/hash/make", post(r3::hash_make))
        .route("/lane/rust/hash/check", post(r3::hash_check))
        .route("/lane/rust/validate", post(r3::validate))
        .route("/lane/rust/products/page", get(r3::products_page))
        .route("/lane/rust/upload", post(media::upload))
        .route("/lane/rust/uploads", get(media::uploads))
        .route("/lane/rust/uploads/delete", post(media::delete_upload))
        .route("/lane/rust/signed/{*path}", get(media::signed_file))
        .route("/lane/rust/s3/presign", get(media::s3_presign))
        .route("/lane/rust/broadcast", post(media::send))
        .route("/lane/rust/broadcast/auth", post(media::auth))
        .route("/lane/rust/broadcast/log", get(media::log))
        .route("/lane/rust/broadcast/ws", get(media::ws))
        .route("/apps/{app_id}/events", post(media::receive))
        .route("/lane/rust/ping", get(ping))
        .route("/lane/rust/sse", get(sse))
        .route("/lane/rust/ws", get(ws))
        .web_api(&app);
    let app = Router::new()
        .merge(laneshift::axum_support::health_router())
        .route("/lane/rust/canary/state", get(canary::state))
        .route("/lane/rust/canary/{action}", post(canary::act))
        .route("/lane/rust/features", get(parity::features))
        .route("/lane/rust/maintenance/down", post(parity::down))
        .route("/lane/rust/maintenance/up", post(parity::up))
        .route("/lane/rust/canary/failing", get(parity::canary_get).post(parity::canary_set))
        .route("/demo/canary-live/hit", get(parity::canary_hit))
        .route("/lane/rust/maintenance", get(lab::maintenance_status))
        .route("/lane/rust/logs", get(lab::logs))
        .merge(inertia_demo::routes())
        .merge(widgets::routes())
        .layer(middleware::from_fn(laneshift::axum_support::trace_layer))
        .merge(hot)
        .merge(guarded)
        .merge(contracts_impl::router())
        .with_state(state);

    let port = std::env::var("PORT").unwrap_or_else(|_| "7001".into());
    let l = tokio::net::TcpListener::bind(format!("127.0.0.1:{port}")).await.unwrap();
    println!("rust lane listening on 127.0.0.1:{port}");
    axum::serve(l, app).await.unwrap();
}

#[derive(Deserialize)]
struct SearchQ {
    q: Option<String>,
    limit: Option<i64>,
}

pub(crate) const COLS: &str = "id, name, slug, description, printf('%.2f', price) AS price, stock, featured, tags, released_at, created_at, updated_at";

async fn find(pool: &SqlitePool, q: &str, limit: i64) -> Result<Vec<Product>, sqlx::Error> {
    let like = format!("%{}%", q.replace('\\', "\\\\").replace('%', "\\%").replace('_', "\\_"));
    sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!(
        "SELECT {COLS} FROM products WHERE name LIKE ?1 ESCAPE '\\' OR description LIKE ?1 ESCAPE '\\' ORDER BY name LIMIT ?2"
    )))
    .bind(like)
    .bind(limit.clamp(1, 100))
    .fetch_all(pool)
    .await
}

/// Same JSON shape as the PHP lane's Product::toApi().
pub(crate) fn api(p: &Product) -> J {
    json!({"id": p.id, "name": p.name, "slug": p.slug, "price": p.price, "stock": p.stock, "featured": p.featured,
           "tags": p.tags, "released": p.released_at.format("%Y-%m-%d").to_string()})
}

async fn search(State(s): State<AppState>, Query(q): Query<SearchQ>) -> Response {
    let t = std::time::Instant::now();
    let term = q.q.unwrap_or_default();
    match find(&s.pool, &term, q.limit.unwrap_or(20)).await {
        Ok(rows) => reply(200, json!({"lane": "rust", "q": term, "ms": t.elapsed().as_secs_f64() * 1000.0, "count": rows.len(),
            "results": rows.iter().map(api).collect::<Vec<_>>()})),
        Err(e) => fail(e),
    }
}

/// Shadowed route: no "lane" field in the body, so the diff against PHP compares only real data.
async fn api_products(State(s): State<AppState>, Query(q): Query<SearchQ>) -> Response {
    match find(&s.pool, &q.q.unwrap_or_default(), 10).await {
        Ok(rows) => reply(200, json!({"count": rows.len(), "data": rows.iter().map(api).collect::<Vec<_>>()})),
        Err(e) => fail(e),
    }
}

async fn products(State(s): State<AppState>, Query(q): Query<SearchQ>) -> Response {
    let t = std::time::Instant::now();
    let n = q.limit.unwrap_or(5).clamp(1, 50);
    let rows = sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!("SELECT {COLS} FROM products ORDER BY id LIMIT ?1"))).bind(n).fetch_all(&s.pool).await;
    match rows {
        Ok(rows) => reply(200, json!({"lane": "rust", "source": "generated models::Product (lanes/rust/src/models.rs)",
            "ms": t.elapsed().as_secs_f64() * 1000.0, "products": rows.iter().map(api).collect::<Vec<_>>()})),
        Err(e) => fail(e),
    }
}

/// HELPER: `Ctx` carries the session already loaded by `.web_api(&app)`.
// raw: Session::load(&s.ls, &headers).await?
async fn session_info(ctx: Ctx) -> Response {
    let sess = ctx.session();
    let cart = sess.get("cart").map(|v| v.to_json()).unwrap_or_else(|| json!({}));
    reply(200, json!({"lane": "rust", "session_id": sess.exists.then(|| sess.id.clone()), "user_id": ctx.user_id(),
        "authenticated": ctx.check(), "csrf_token": sess.csrf_token, "cart": cart}))
}

// HELPER: `ctx.csrf_ok()`.  raw: laneshift::verify_csrf(&s.ls, &headers, None, &sess)
async fn csrf(ctx: Ctx) -> Response {
    if ctx.csrf_ok() {
        reply(200, json!({"lane": "rust", "csrf": "valid"}))
    } else {
        reply(419, json!({"lane": "rust", "csrf": "invalid", "message": "CSRF token mismatch."}))
    }
}

#[derive(Deserialize, Default)]
struct KeyQ {
    key: Option<String>,
}

// RAW (fast path): explicit key, `Value` in/out, no serde.
async fn cache_get(State(s): State<AppState>, Query(q): Query<KeyQ>) -> Response {
    let key = format!("demo:{}", q.key.unwrap_or_else(|| "greeting".into()));
    match s.ls.cache().unwrap().get(&key).await {
        Ok(v) => reply(200, json!({"lane": "rust", "key": key, "found": v.is_some(), "value": v.map(|v| v.to_json())})),
        Err(e) => fail(e),
    }
}

#[derive(Deserialize)]
struct PutBody {
    key: Option<String>,
    value: Option<String>,
}

// HELPER: typed, seconds as an int.  raw: cache.put(&key, &Value::str(..), Duration::from_secs(300))
async fn cache_put(State(s): State<AppState>, Json(b): Json<PutBody>) -> Response {
    let key = format!("demo:{}", b.key.unwrap_or_else(|| "greeting".into()));
    match s.app.cache().put(&key, &b.value.unwrap_or_default(), 300).await {
        Ok(()) => reply(200, json!({"lane": "rust", "key": key, "stored": true})),
        Err(e) => fail(e),
    }
}

// HELPER: remember with a typed value.  raw: cache.remember(key, Duration, || async { Value::str(..) })
async fn cache_remember(State(s): State<AppState>) -> Response {
    let computed = std::sync::atomic::AtomicBool::new(false);
    let r = s
        .app
        .cache()
        .remember("demo:remember", 20, || async {
            computed.store(true, std::sync::atomic::Ordering::SeqCst);
            tokio::time::sleep(Duration::from_millis(400)).await;
            json!({"computed_by": "rust", "at": chrono::Local::now().to_rfc3339()}).to_string()
        })
        .await;
    match r {
        Ok(v) => {
            let val: J = serde_json::from_str(&v).unwrap_or(J::Null);
            reply(200, json!({"lane": "rust", "hit": !computed.load(std::sync::atomic::Ordering::SeqCst), "value": val, "ttl_s": 20}))
        }
        Err(e) => fail(e),
    }
}

// RAW (fast path): Lock::acquire + guard.release, kept explicit so you can compare with `app.lock(..).get(..)`.
async fn lock(State(s): State<AppState>, Json(b): Json<HashMap<String, serde_json::Value>>) -> Response {
    let hold = b.get("hold_ms").and_then(|v| v.as_i64()).unwrap_or(0).clamp(0, 8000) as u64;
    let cache = s.ls.cache().unwrap();
    match Lock::acquire(&cache, "demo-lock", Duration::from_secs(10)).await {
        Ok(Some(guard)) => {
            tokio::time::sleep(Duration::from_millis(hold)).await;
            let _ = guard.release().await;
            reply(200, json!({"lane": "rust", "acquired": true, "held_ms": hold}))
        }
        Ok(None) => reply(200, json!({"lane": "rust", "acquired": false})),
        Err(e) => fail(e),
    }
}

#[derive(Deserialize)]
struct QueueBody {
    target: String,
    note: Option<String>,
}

async fn queue_push(State(s): State<AppState>, Json(b): Json<QueueBody>) -> Response {
    if !["php", "rust", "go"].contains(&b.target.as_str()) {
        return reply(422, json!({"lane": "rust", "error": "unknown lane"}));
    }
    let queue = if b.target == "php" { "default".to_string() } else { b.target.clone() };
    let data = json!({"origin": "rust", "kind": "ping", "note": b.note});
    // HELPER: raw: queue.push_to(&target, &queue, "LaneJob:ping", "record_event", &data, None)
    match s.app.queue().push(&queue, "record_event", &data).to(&b.target).await {
        Ok(id) => reply(200, json!({"lane": "rust", "pushed": true, "target": b.target, "queue": queue, "job": id})),
        Err(e) => fail(e),
    }
}

// ---- streaming: SSE, WebSocket and /ping, used by the demo's "Edge" page ----

fn hdr(h: &HeaderMap, name: &str) -> Option<String> {
    h.get(name).and_then(|v| v.to_str().ok()).map(str::to_string)
}

/// Echoes the ids the proxy attached, proving they reached the lane.
async fn ping(headers: HeaderMap) -> Response {
    reply(200, json!({"lane": "rust", "pong": true, "request_id": hdr(&headers, "x-laneshift-request-id"),
        "traceparent": hdr(&headers, "traceparent"), "forwarded_for": hdr(&headers, "x-forwarded-for")}))
}

#[derive(Deserialize)]
struct SseQ {
    count: Option<u32>,
    interval: Option<u64>,
}

/// `count` events, one every `interval` ms, then an explicit `done` event.
async fn sse(headers: HeaderMap, Query(q): Query<SseQ>) -> Response {
    let count = q.count.unwrap_or(8).clamp(1, 60);
    let every = Duration::from_millis(q.interval.unwrap_or(500).clamp(50, 5000));
    let rid = hdr(&headers, "x-laneshift-request-id");
    let stream = futures_util::stream::unfold(0u32, move |i| {
        let rid = rid.clone();
        async move {
            if i > count {
                return None;
            }
            tokio::time::sleep(every).await;
            let ev = if i == count {
                Event::default().event("done").data("{}")
            } else {
                let now = chrono::Utc::now().timestamp_millis();
                Event::default().id((i + 1).to_string()).event("tick")
                    .data(json!({"lane": "rust", "n": i + 1, "of": count, "at": now, "request_id": rid}).to_string())
            };
            Some((Ok::<_, std::convert::Infallible>(ev), i + 1))
        }
    });
    let mut r = Sse::new(stream).keep_alive(KeepAlive::default()).into_response();
    r.headers_mut().insert("x-served-by", HeaderValue::from_static("rust"));
    r
}

async fn ws(headers: HeaderMap, up: WebSocketUpgrade) -> Response {
    let rid = hdr(&headers, "x-laneshift-request-id");
    let tp = hdr(&headers, "traceparent");
    up.on_upgrade(move |mut sock: WebSocket| async move {
        let hello = json!({"lane": "rust", "hello": true, "request_id": rid, "traceparent": tp});
        if sock.send(Message::Text(hello.to_string().into())).await.is_err() {
            return;
        }
        let mut n = 0u32;
        while let Some(Ok(msg)) = sock.recv().await {
            if let Message::Text(t) = msg {
                n += 1;
                let out = json!({"lane": "rust", "echo": t.as_str(), "n": n, "at": chrono::Utc::now().timestamp_millis()});
                if sock.send(Message::Text(out.to_string().into())).await.is_err() {
                    break;
                }
            }
        }
    })
}

fn now_ms() -> f64 {
    chrono::Utc::now().timestamp_micros() as f64 / 1000.0
}

/// One row of the order's shared trace (`order_steps`); a redelivered job replaces its own row.
async fn record_step(pool: &sqlx::SqlitePool, id: i64, key: &str, title: &str, status: &str, at: f64, data: serde_json::Value) -> Result<(), sqlx::Error> {
    sqlx::query("INSERT OR REPLACE INTO order_steps (order_id, key, lane, title, status, at_ms, ms, data) VALUES (?,?,'rust',?,?,?,?,?)")
        .bind(id).bind(key).bind(title).bind(status).bind(at).bind(now_ms() - at).bind(data.to_string()).execute(pool).await?;
    Ok(())
}

/// What Rust writes to the shared cache for PHP and Go to read back.
fn summary(id: i64, items: &str, total: i64) -> serde_json::Value {
    let lines: Vec<serde_json::Value> = serde_json::from_str(items).unwrap_or_default();
    let units: i64 = lines.iter().map(|l| l["qty"].as_i64().unwrap_or(0)).sum();
    let sum: i64 = lines.iter().map(|l| l["qty"].as_i64().unwrap_or(0) * l["cents"].as_i64().unwrap_or(0)).sum();
    json!({"order_id": id, "lines": lines.len(), "units": units, "total_cents": total, "total_matches": sum == total,
           "items": lines.iter().map(|l| format!("{} x {}", l["qty"], l["name"].as_str().unwrap_or("?"))).collect::<Vec<_>>(),
           "packed_by": format!("rust pid {}", std::process::id())})
}

/// Step 2 of the order pipeline (php -> RUST -> go -> php): pack the order, write the shared cache key
/// `order:{id}:summary`, then hand the receipt to the go queue. A failure is recorded as a failed step, not hidden.
async fn fulfil_order(pool: &sqlx::SqlitePool, app: &laneshift::helpers::App, args: serde_json::Value) -> Result<(), String> {
    let id = args.get("order_id").and_then(|v| v.as_i64()).unwrap_or(0);
    let start = now_ms();
    match pack(pool, app, id, start).await {
        Ok(()) => Ok(()),
        Err(e) => {
            let _ = record_step(pool, id, "packed", "Rust could not pack the order", "failed", start, json!({"error": e})).await;
            Err(e)
        }
    }
}

async fn pack(pool: &sqlx::SqlitePool, app: &laneshift::helpers::App, id: i64, start: f64) -> Result<(), String> {
    let e = |e: &dyn std::fmt::Display| e.to_string();
    // at-least-once queue: a job delivered twice must not push the receipt twice
    if sqlx::query_scalar::<_, i64>("SELECT COUNT(*) FROM order_steps WHERE order_id = ? AND key = 'packed' AND status = 'ok'").bind(id).fetch_one(pool).await.map_err(|x| e(&x))? > 0 {
        return Ok(());
    }
    sqlx::query("UPDATE orders SET picked_at_ms = ?, worker = ? WHERE id = ?").bind(start).bind(format!("rust pid {}", std::process::id())).bind(id).execute(pool).await.map_err(|x| e(&x))?;
    let (items, total): (String, i64) = sqlx::query_as("SELECT items, total_cents FROM orders WHERE id = ?").bind(id).fetch_one(pool).await.map_err(|x| e(&x))?;
    let sum = summary(id, &items, total);
    let key = format!("order:{id}:summary");
    app.cache().put(&key, &sum.to_string(), 600).await.map_err(|x| e(&x))?;
    let job = app.queue().push("go", "send_receipt", &json!({"order_id": id, "origin": "rust", "kind": "order_pipeline"})).to("go").await.map_err(|x| e(&x))?;
    sqlx::query("UPDATE orders SET result = ? WHERE id = ?").bind(sum.to_string()).bind(id).execute(pool).await.map_err(|x| e(&x))?;
    record_step(pool, id, "packed", "Rust packed the order and wrote the summary to the shared cache", "ok", start,
        json!({"packed": sum["units"], "total_matches": sum["total_matches"], "cache_key": key, "pushed": {"queue": "go", "handler": "send_receipt", "job_id": job}})).await.map_err(|x| e(&x))?;
    sqlx::query("INSERT INTO lane_events (origin, ran_in, kind, payload, created_at) VALUES ('php','rust','checkout',?,?)")
        .bind(json!({"order_id": id}).to_string()).bind(chrono::Utc::now().format("%Y-%m-%d %H:%M:%S").to_string()).execute(pool).await.map_err(|x| e(&x))?;
    Ok(())
}

#[cfg(test)]
mod pipeline_tests {
    use super::*;

    #[test]
    fn summary_adds_the_lines_up() {
        let s = summary(7, r#"[{"qty":2,"cents":1250,"name":"Mug"},{"qty":1,"cents":500,"name":"Pen"}]"#, 3000);
        assert_eq!((s["lines"].as_i64(), s["units"].as_i64(), s["total_matches"].as_bool()), (Some(2), Some(3), Some(true)));
        assert_eq!(s["items"][0], "2 x Mug");
        assert_eq!(summary(7, "[]", 5)["total_matches"], false);
    }

    #[tokio::test]
    async fn a_step_is_replaced_not_duplicated() {
        let pool = SqlitePool::connect("sqlite::memory:").await.unwrap();
        sqlx::query("CREATE TABLE order_steps (order_id INT, key TEXT, lane TEXT, title TEXT, status TEXT, at_ms REAL, ms REAL, data TEXT, UNIQUE(order_id, key))").execute(&pool).await.unwrap();
        record_step(&pool, 1, "packed", "t", "failed", now_ms(), json!({})).await.unwrap();
        record_step(&pool, 1, "packed", "t", "ok", now_ms(), json!({"a": 1})).await.unwrap();
        let (n, st): (i64, String) = sqlx::query_as("SELECT COUNT(*), MAX(status) FROM order_steps").fetch_one(&pool).await.unwrap();
        assert_eq!((n, st.as_str()), (1, "ok"));
    }
}
