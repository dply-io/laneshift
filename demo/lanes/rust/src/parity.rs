//! Lane-parity endpoints (demo/lanes/PARITY.md): export, tagged response cache, canary switch, info/features/maintenance,
//! so every demo page can be driven through the rust lane with the same shapes as the go lane.
use crate::{fail, models::Product, reply, AppState, COLS};
use axum::{extract::{Request, State}, middleware::Next, http::{header, HeaderMap, HeaderValue}, response::{IntoResponse, Response}, Json};
use serde::Deserialize;
use serde_json::{json, Value as J};
use std::sync::{atomic::{AtomicBool, Ordering}, LazyLock};
use std::time::Instant;

pub static STARTED: LazyLock<Instant> = LazyLock::new(Instant::now);
static CANARY_FAILING: AtomicBool = AtomicBool::new(false);
const DEMO_FLAGS: [&str; 2] = ["new-checkout", "dark-banner"];

/// POSTs that change shared state need the custom header (forces a CORS preflight we never answer), like the go lane's demoPost.
fn guard(h: &HeaderMap) -> Option<Response> {
    (h.get("x-laneshift-demo").and_then(|v| v.to_str().ok()) != Some("1")).then(|| reply(400, json!({"lane": "rust", "error": "missing X-Laneshift-Demo header"})))
}

async fn all_products(s: &AppState) -> Result<Vec<Product>, sqlx::Error> {
    sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!("SELECT {COLS} FROM products ORDER BY id"))).fetch_all(&s.pool).await
}

fn tags(p: &Product) -> String {
    p.tags.as_array().map(|a| a.iter().filter_map(|t| t.as_str()).collect::<Vec<_>>().join("|")).unwrap_or_default()
}

fn cell(s: &str) -> String {
    if s.contains([',', '"', '\n', '\r']) { format!("\"{}\"", s.replace('"', "\"\"")) } else { s.to_string() }
}

pub async fn export_json(State(s): State<AppState>) -> Response {
    match all_products(&s).await {
        Ok(ps) => {
            let mut r = reply(200, json!({"lane": "rust", "count": ps.len(), "products": ps.iter().map(crate::api).collect::<Vec<_>>()}));
            r.headers_mut().insert(header::CONTENT_DISPOSITION, HeaderValue::from_static("inline; filename=\"products.json\""));
            r
        }
        Err(e) => fail(e),
    }
}

pub async fn export_csv(State(s): State<AppState>) -> Response {
    let ps = match all_products(&s).await {
        Ok(p) => p,
        Err(e) => return fail(e),
    };
    let mut out = String::from("id,name,slug,price,stock,featured,tags,released\n");
    for p in &ps {
        out += &format!("{},{},{},{},{},{},{},{}\n", p.id, cell(&p.name), cell(&p.slug), p.price, p.stock, p.featured, cell(&tags(p)), p.released_at.format("%Y-%m-%d"));
    }
    ([(header::CONTENT_TYPE, "text/csv; charset=utf-8"), (header::CONTENT_DISPOSITION, "attachment; filename=\"products.csv\""), (header::HeaderName::from_static("x-served-by"), "rust")], out).into_response()
}

/// Cacheable, tagged response: the proxy caches it until `forget` drops the tag.
pub async fn tagged() -> Response {
    let mut r = reply(200, json!({"lane": "rust", "generated_at": chrono::Local::now().format("%H:%M:%S%.3f").to_string(), "tags": ["demo-tagged"]}));
    laneshift::rcache::tag_response(r.headers_mut(), &["demo-tagged"]);
    r.headers_mut().insert(header::CACHE_CONTROL, HeaderValue::from_static("public, max-age=60"));
    r
}

pub async fn forget(State(s): State<AppState>, h: HeaderMap) -> Response {
    if let Some(r) = guard(&h) { return r; }
    match s.ls.response_cache() {
        Ok(rc) => match rc.forget_tag("demo-tagged").await {
            Ok(n) => reply(200, json!({"lane": "rust", "tag": "demo-tagged", "forgot_entries": n})),
            Err(e) => fail(e),
        },
        Err(e) => fail(e),
    }
}

/// /demo/rcache/catalog as PHP answers it: tagged `products`.
pub async fn catalog(State(s): State<AppState>) -> Response {
    match sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!("SELECT {COLS} FROM products ORDER BY id LIMIT 4"))).fetch_all(&s.pool).await {
        Ok(ps) => {
            let mut r = reply(200, json!({"lane": "rust", "generated_at": chrono::Local::now().format("%H:%M:%S%.3f").to_string(),
                "products": ps.iter().map(|p| json!({"id": p.id, "name": p.name, "price": p.price})).collect::<Vec<_>>()}));
            laneshift::rcache::tag_response(r.headers_mut(), &["products"]);
            r
        }
        Err(e) => fail(e),
    }
}

#[derive(Deserialize, Default)]
pub struct IdBody {
    id: Option<i64>,
}

/// PHP's updateProduct: price + 1, then drop every cached response tagged `products`.
pub async fn update_product(State(s): State<AppState>, h: HeaderMap, body: Option<Json<IdBody>>) -> Response {
    if let Some(r) = guard(&h) { return r; }
    let id = body.and_then(|b| b.0.id);
    let row = sqlx::query_as::<_, Product>(sqlx::AssertSqlSafe(format!("SELECT {COLS} FROM products WHERE id = COALESCE(?1, (SELECT MIN(id) FROM products))"))).bind(id).fetch_optional(&s.pool).await;
    let p = match row { Ok(Some(p)) => p, Ok(None) => return reply(404, json!({"lane": "rust", "error": "no such product"})), Err(e) => return fail(e) };
    if let Err(e) = sqlx::query("UPDATE products SET price = price + 1 WHERE id = ?1").bind(p.id).execute(&s.pool).await { return fail(e); }
    let removed = match s.ls.response_cache() { Ok(rc) => rc.forget_tag("products").await.unwrap_or(0), Err(_) => 0 };
    let price = p.price.parse::<f64>().unwrap_or(0.0) + 1.0;
    reply(200, json!({"lane": "rust", "product": p.name, "price": format!("{price:.2}"), "cached_responses_removed": removed}))
}

/// The canary lane for /demo/canary-live/hit: 500s while the switch is on, so the proxy counts errors and rolls back.
pub async fn canary_hit() -> Response {
    if CANARY_FAILING.load(Ordering::Relaxed) {
        reply(500, json!({"lane": "rust", "ok": false, "error": "induced failure"}))
    } else {
        reply(200, json!({"lane": "rust", "ok": true}))
    }
}

pub async fn canary_get() -> Response {
    reply(200, json!({"lane": "rust", "failing": CANARY_FAILING.load(Ordering::Relaxed)}))
}

pub async fn canary_set(h: HeaderMap, axum::extract::Query(q): axum::extract::Query<std::collections::HashMap<String, String>>) -> Response {
    if let Some(r) = guard(&h) { return r; }
    CANARY_FAILING.store(q.get("on").is_some_and(|v| v == "1"), Ordering::Relaxed);
    canary_get().await
}

/// Same shape as the go lane's GET /lane/go/features (read side; flags are written by PHP, see flags.rs).
pub async fn features(State(s): State<AppState>) -> Response {
    let f = match s.ls.flags() { Ok(f) => f, Err(e) => return fail(e) };
    let mut out = vec![];
    for name in DEMO_FLAGS {
        let v = f.value(name).await.ok().flatten();
        let field = |k: &str| v.as_ref().and_then(|v| v.get(k)).cloned().unwrap_or(J::Null);
        out.push(json!({"name": name, "exists": v.is_some(), // the record is `{enabled, percentage, ..}` (or a bare bool): read the field, an object is always "truthy"
            "enabled": v.as_ref().is_some_and(|v| laneshift::flags::truthy(v.get("enabled").unwrap_or(v))),
            "percentage": field("percentage"), "users": field("users"), "lanes": field("lanes"),
            "cache_key": format!("{}laneshift:feature:{name}", s.ls.config().cache_key(""))}));
    }
    reply(200, json!({"lane": "rust", "flags": out}))
}

pub async fn down(State(s): State<AppState>, h: HeaderMap) -> Response {
    if let Some(r) = guard(&h) { return r; }
    let signed_in = match laneshift::Session::load(&s.ls, &h).await {
        Ok(sess) => sess.user_id.is_some(),
        Err(e) => return fail(e),
    };
    if !local_or_signed_in(std::env::var("APP_ENV").ok().as_deref(), signed_in) {
        return reply(403, json!({"lane": "rust", "error": "sign in to take the site down"}));
    }
    let file = s.ls.config().maintenance.file.clone();
    // demo/bootstrap/app.php's preventRequestsDuringMaintenance list, so a down written here keeps the ops page usable.
    let except = ["demo/ops*", "demo/*.js", "demo/*.css", "shared/*", "art/*", "up", "__laneshift/*", "lane/*/maintenance*", "lane/*/features", "lane/*/flags", "lane/*/info"];
    let payload = json!({"except": except, "redirect": null, "retry": 30, "refresh": null, "secret": "letmein", "status": 503, "template": null});
    if let Some(dir) = std::path::Path::new(&file).parent() { let _ = std::fs::create_dir_all(dir); }
    match std::fs::write(&file, serde_json::to_string_pretty(&payload).unwrap()) {
        Ok(()) => crate::lab::maintenance_status(State(s), HeaderMap::new(), axum::extract::Query(Default::default())).await,
        Err(e) => fail(e),
    }
}

/// PHP's LocalOrSignedIn middleware, for the routes that sign, decrypt or store.
pub async fn private_layer(State(ls): State<laneshift::Laneshift>, req: Request, next: Next) -> Response {
    let app_env = std::env::var("APP_ENV").ok();
    let signed_in = laneshift::Session::load(&ls, req.headers()).await.is_ok_and(|s| s.user_id.is_some());
    if !local_or_signed_in(app_env.as_deref(), signed_in) {
        return reply(403, json!({"lane": "rust", "error": "sign in to the demo to use this (demo@example.com / password)", "sign_in_required": true}));
    }
    next.run(req).await
}

/// Keeps a passer-by off a public demo's write and signing endpoints; a local stack stays open.
fn local_or_signed_in(app_env: Option<&str>, signed_in: bool) -> bool {
    app_env == Some("local") || signed_in
}

pub async fn up(State(s): State<AppState>, h: HeaderMap) -> Response {
    if let Some(r) = guard(&h) { return r; }
    let _ = std::fs::remove_file(&s.ls.config().maintenance.file);
    crate::lab::maintenance_status(State(s), HeaderMap::new(), axum::extract::Query(Default::default())).await
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn csv_cells_quote_like_go() {
        assert_eq!(cell("plain"), "plain");
        assert_eq!(cell(r#"a,"b""#), r#""a,""b""""#);
    }

    #[test]
    fn mutating_posts_need_the_demo_header() {
        let mut h = HeaderMap::new();
        assert_eq!(guard(&h).unwrap().status(), 400);
        h.insert("x-laneshift-demo", HeaderValue::from_static("1"));
        assert!(guard(&h).is_none());
    }

    #[test]
    fn only_local_or_signed_in_passes() {
        assert!(!local_or_signed_in(None, false));
        assert!(!local_or_signed_in(Some("production"), false));
        assert!(local_or_signed_in(Some("local"), false));
        assert!(local_or_signed_in(Some("production"), true));
    }

    #[tokio::test]
    async fn canary_switch_flips_hit_status() {
        let mut h = HeaderMap::new();
        h.insert("x-laneshift-demo", HeaderValue::from_static("1"));
        let q = |on: &str| axum::extract::Query(std::collections::HashMap::from([("on".to_string(), on.to_string())]));
        canary_set(h.clone(), q("1")).await;
        assert_eq!(canary_hit().await.status(), 500);
        canary_set(h, q("0")).await;
        assert_eq!(canary_hit().await.status(), 200);
    }
}
