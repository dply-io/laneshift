//! GET /lane/rust/info?path=/search&method=GET: this lane's own view of the stack (same shape as the php and go lanes).
//! The route match runs in this process over the exported config the proxy also reads.
use crate::{reply, AppState};
use axum::{extract::{Query, State}, response::Response};
use laneshift::maintenance;
use serde::Deserialize;
use serde_json::json;
use std::{sync::OnceLock, time::Instant};

#[derive(Deserialize)]
pub struct Q {
    path: Option<String>,
    method: Option<String>,
}

fn booted() -> &'static Instant {
    static B: OnceLock<Instant> = OnceLock::new();
    B.get_or_init(Instant::now)
}
/// Call once at startup so uptime counts from boot, not from the first request.
pub fn boot() {
    booted();
}

/// `*` matches any characters including `/` (ARCHITECTURE.md section 1).
fn glob(p: &str, s: &str) -> bool {
    match p.split_once('*') {
        None => p == s,
        Some((head, rest)) => {
            let Some(mut tail) = s.strip_prefix(head) else { return false };
            if !rest.contains('*') {
                return tail.ends_with(rest) && tail.len() >= rest.len();
            }
            let (mid, last) = rest.rsplit_once('*').unwrap();
            for part in mid.split('*') {
                match tail.find(part) {
                    Some(i) => tail = &tail[i + part.len()..],
                    None => return false,
                }
            }
            tail.ends_with(last)
        }
    }
}

pub async fn info(State(s): State<AppState>, Query(q): Query<Q>) -> Response {
    let path = q.path.unwrap_or_else(|| "/search".into());
    let method = q.method.unwrap_or_else(|| "GET".into()).to_uppercase();
    let routes = &s.ls.config().routes;
    let lane = routes
        .iter()
        .find(|r| {
            r["methods"].as_array().map_or(true, |m| m.iter().any(|x| x.as_str().is_some_and(|x| x.eq_ignore_ascii_case(&method))))
                && glob(r["path"].as_str().unwrap_or(""), &path)
        })
        .and_then(|r| r["lane"].as_str())
        .unwrap_or("php")
        .to_string();
    let redis = match s.ls.cache() {
        Ok(c) => c.get("demo:__info").await.is_ok(),
        Err(_) => false,
    };
    let database = sqlx::query("SELECT 1").execute(&s.pool).await.is_ok();
    let down = maintenance::load(&s.ls).await.map(|d| d.is_some()).unwrap_or(false);
    let flags = match s.ls.flags() { Ok(f) => f.all().await.map(|a| a.len()).unwrap_or(0), Err(_) => 0 };
    reply(200, json!({"lane": "rust", "runtime": "Rust / axum", "pid": std::process::id(),
        "uptime_s": booted().elapsed().as_secs(), "checks": {"redis": redis, "database": database}, "maintenance": down,
        // parity fields (demo/lanes/PARITY.md)
        "version": env!("CARGO_PKG_VERSION"), "flags": flags, "siblings": ["/search", "/lane/rust/session", "/lane/rust/inertia"],
        "routes": routes.len(), "route_for": {"method": method, "path": path, "lane": lane}}))
}
