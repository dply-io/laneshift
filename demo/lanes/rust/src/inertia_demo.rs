//! Inertia demo (feature 32), Rust lane: `GET /lane/rust/inertia` and `POST /lane/rust/inertia/items`.
//! Same page as PHP's `/demo/inertia`: items in Redis, validation errors and a toast through the shared session.
use crate::AppState;
use axum::{
    body::Bytes,
    extract::State,
    http::{HeaderMap, HeaderValue, Method, StatusCode, Uri},
    response::{IntoResponse, Response},
    routing::{get, post},
    Router,
};
use laneshift::{
    inertia::{Inertia, InertiaConfig, InertiaRequest, InertiaResponse, Page, Prop, Props, SessionState},
    verify_csrf, Session, Value,
};
use serde_json::{json, Value as J};
use std::{sync::{Arc, OnceLock}, time::{Duration, Instant}};

const KEY: &str = "demo:inertia:items";
const BASE: &str = "/lane/rust/inertia";

fn inertia() -> &'static Inertia {
    static I: OnceLock<Inertia> = OnceLock::new();
    I.get_or_init(|| {
        let manifest: J = std::fs::read("public/build/manifest.json").ok().and_then(|b| serde_json::from_slice(&b).ok()).unwrap_or(J::Null);
        let root_view = Arc::new(move |p: &Page| {
            let e = &manifest["resources/js/inertia.js"];
            let css: String = e["css"].as_array().into_iter().flatten().filter_map(|c| c.as_str())
                .map(|c| format!("<link rel=\"stylesheet\" href=\"/build/{c}\">\n")).collect();
            let js = e["file"].as_str().map(|f| format!("<script type=\"module\" src=\"/build/{f}\"></script>\n")).unwrap_or_default();
            format!("{css}{js}{}", p.tag()) // goes into the exported shell (page)
        });
        Inertia::new(InertiaConfig { public_dir: Some("public".into()), root_view, ..Default::default() })
    })
}

pub fn routes() -> Router<AppState> {
    Router::new().route(BASE, get(page)).route(&format!("{BASE}/items"), post(store))
}

fn origin(h: &HeaderMap) -> String {
    let g = |k: &str| h.get(k).and_then(|v| v.to_str().ok()).unwrap_or("");
    format!("{}://{}", if g("x-forwarded-proto").is_empty() { "http" } else { g("x-forwarded-proto") }, if g("x-forwarded-host").is_empty() { g("host") } else { g("x-forwarded-host") })
}

fn out(r: InertiaResponse) -> Response {
    let mut r = r.into_response();
    r.headers_mut().insert("x-served-by", HeaderValue::from_static("rust"));
    r.headers_mut().insert("cache-control", HeaderValue::from_static("no-cache, private")); // what PHP sends
    r
}

async fn items(s: &AppState) -> Vec<J> {
    let v = s.ls.cache().unwrap().get(KEY).await.ok().flatten();
    v.as_ref().and_then(|v| v.as_str()).and_then(|s| serde_json::from_str::<Vec<J>>(s).ok()).unwrap_or_default()
}

async fn auth_user(s: &AppState, session: &Session) -> J {
    let Some(id) = &session.user_id else { return J::Null };
    let row: Option<(i64, String, String)> = sqlx::query_as("SELECT id, name, email FROM users WHERE id = ?").bind(id).fetch_optional(&s.pool).await.ok().flatten();
    row.map(|(id, name, email)| json!({"id": id, "name": name, "email": email})).unwrap_or(J::Null)
}

/// Lanes cannot create a session: send the visitor through PHP once (it sets the cookie and comes back).
fn need_session(req: &InertiaRequest, back: &str) -> Response {
    let to = format!("/demo/inertia/start?to={}", back.replace('?', "%3F").replace('&', "%26"));
    out(inertia().finish(req, inertia().location(req, &to)))
}

async fn page(State(s): State<AppState>, uri: Uri, headers: HeaderMap) -> Response {
    let t = Instant::now();
    let (session, st) = match SessionState::read(&s.ls, &headers).await {
        Ok(x) => x,
        Err(e) => return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response(),
    };
    let url = uri.path_and_query().map(|p| p.as_str()).unwrap_or(BASE);
    let req = InertiaRequest::new("GET", url, headers.clone()).with_origin(&origin(&headers));
    if !session.exists {
        return need_session(&req, &req.url);
    }
    let user = auth_user(&s, &session).await;
    let all = items(&s).await;
    let mut by_lane = serde_json::Map::new();
    for i in &all {
        let l = i["lane"].as_str().unwrap_or("?").to_string();
        let n = by_lane.get(&l).and_then(|n| n.as_i64()).unwrap_or(0) + 1;
        by_lane.insert(l, n.into());
    }
    let req = req.with_session(st.clone()).with_shared(Props::new().set("auth", Prop::value(json!({"user": user}))));
    let old = J::Object(st.old.clone());
    let props = Props::new()
        .value("lane", "rust")
        .value("base", BASE)
        .value("items", all.clone())
        .value("total", all.len())
        .set("server_time", Prop::lazy(|| json!(chrono::Utc::now().to_rfc3339_opts(chrono::SecondsFormat::Secs, false))))
        .set("stats", Prop::defer(move || json!({"by_lane": by_lane}), "default"))
        .value("old", if old.as_object().is_some_and(|o| o.is_empty()) { json!({}) } else { old })
        .value("served_ms", (t.elapsed().as_secs_f64() * 100_000.0).round() / 100.0);
    let res = inertia().finish(&req, inertia().render(&req, "Demo/Items", props));
    if res.headers.get("content-type").and_then(|v| v.to_str().ok()).is_some_and(|c| c.starts_with("text/html")) {
        // a full page load, not an Inertia visit: PHP renders the page
        return axum::response::Redirect::to("/demo/inertia").into_response();
    }
    if let Err(e) = st.commit(&s.ls, &session.id, &res).await {
        eprintln!("inertia commit: {e}");
    }
    out(res)
}

fn validate(b: &J) -> (Option<(String, i64)>, Vec<(String, Vec<String>)>) {
    let mut errs = vec![];
    let name = b["name"].as_str().unwrap_or("").trim().to_string();
    match name.chars().count() {
        0 => errs.push(("name".to_string(), vec!["The name field is required.".to_string()])),
        n if n < 3 => errs.push(("name".into(), vec!["The name field must be at least 3 characters.".into()])),
        n if n > 40 => errs.push(("name".into(), vec!["The name field must not be greater than 40 characters.".into()])),
        _ => {}
    }
    let qty = match &b["qty"] {
        J::Number(n) if n.is_i64() => n.as_i64(),
        J::String(s) if !s.trim().is_empty() => s.trim().parse::<i64>().ok(),
        _ => None,
    };
    match (&b["qty"], qty) {
        (J::Null, _) | (J::String(_), None) if b["qty"].as_str().map_or(true, |s| s.trim().is_empty()) => {
            errs.push(("qty".into(), vec!["The qty field is required.".into()]))
        }
        (_, None) => errs.push(("qty".into(), vec!["The qty field must be an integer.".into()])),
        (_, Some(q)) if !(1..=99).contains(&q) => errs.push(("qty".into(), vec!["The qty field must be between 1 and 99.".into()])),
        _ => {}
    }
    (qty.filter(|_| errs.is_empty()).map(|q| (name, q)), errs)
}

async fn store(State(s): State<AppState>, method: Method, uri: Uri, headers: HeaderMap, body: Bytes) -> Response {
    let (session, st) = match SessionState::read(&s.ls, &headers).await {
        Ok(x) => x,
        Err(e) => return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response(),
    };
    let req = InertiaRequest::new(method.as_str(), uri.path(), headers.clone()).with_origin(&origin(&headers)).with_session(st.clone());
    if !session.exists {
        return need_session(&req, BASE); // a POST URL cannot be revisited
    }
    if !verify_csrf(&s.ls, &headers, None, &session) {
        return (StatusCode::from_u16(419).unwrap(), "CSRF token mismatch.").into_response();
    }
    let is_json = headers.get("content-type").and_then(|v| v.to_str().ok()).is_some_and(|c| c.contains("json"));
    let input: J = if is_json {
        serde_json::from_slice(&body).unwrap_or(J::Null)
    } else {
        serde_urlencoded::from_bytes::<std::collections::HashMap<String, String>>(&body).map(|m| json!(m)).unwrap_or(J::Null)
    };
    let (ok, errs) = validate(&input);
    let flash = match ok {
        Some((name, qty)) => {
            let mut all = items(&s).await;
            all.push(json!({"id": all.len() + 1, "name": name, "qty": qty, "lane": "rust"}));
            let keep = all.split_off(all.len().saturating_sub(20));
            let _ = s.ls.cache().unwrap().put(KEY, &Value::str(&J::Array(keep).to_string()), Duration::from_secs(300)).await;
            SessionState { flash: json!({"toast": format!("Added {name} (rust lane)")}).as_object().unwrap().clone(), ..Default::default() }
        }
        None => SessionState {
            errors: vec![("default".into(), errs)],
            old: json!({"name": input["name"], "qty": input["qty"]}).as_object().unwrap().clone(),
            ..Default::default()
        },
    };
    if let Err(e) = flash.write_flash(&s.ls, &session.id).await {
        return (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()).into_response();
    }
    let res = inertia().finish(&req, inertia().redirect(&req, BASE));
    // what this request consumed (nothing the page needs again) is not re-flashed: `flash` above is the new state
    out(res)
}
