//! Round-2 lab: Sanctum tokens, shared rate limit, tracing, maintenance mode and shared feature flags,
//! served by the real laneshift crate.
use crate::{fail, reply, AppState};
use axum::{
    extract::{Extension, Query, State},
    http::{HeaderMap, HeaderName, HeaderValue},
    response::Response,
    Json,
};
use laneshift::{maintenance, prelude::Ctx, Session, ratelimit::named_key, trace::{self, TraceContext}};
use serde::Deserialize;
use serde_json::{json, Value as J};
use std::time::Duration;

const RATE_LIMITER: &str = "rust-demo";
const RATE_MAX: i64 = 5;
const RATE_DECAY_S: u64 = 30;

/// Sanctum's table, created only if the demo DB doesn't have it (the demo app doesn't install Sanctum).
pub async fn ensure_tables(pool: &sqlx::SqlitePool) {
    for ddl in [
        "CREATE TABLE IF NOT EXISTS personal_access_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, tokenable_type VARCHAR NOT NULL, tokenable_id INTEGER NOT NULL, name TEXT NOT NULL, token VARCHAR(64) NOT NULL UNIQUE, abilities TEXT, last_used_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)",
    ] {
        sqlx::query(ddl).execute(pool).await.expect("create demo tables");
    }
}

fn now() -> String {
    chrono::Utc::now().format("%Y-%m-%d %H:%M:%S").to_string()
}

fn crc32b(data: &[u8]) -> String {
    let mut crc = !0u32;
    for b in data {
        crc ^= *b as u32;
        for _ in 0..8 {
            crc = if crc & 1 == 1 { (crc >> 1) ^ 0xEDB8_8320 } else { crc >> 1 };
        }
    }
    format!("{:08x}", !crc)
}

fn who(c: &Ctx) -> J {
    match (c.token(), c.user_id()) {
        (Some(t), _) => json!({"auth": "token", "user_id": t.user_id, "token": t.name, "token_id": t.id, "abilities": t.abilities}),
        (None, Some(u)) => json!({"auth": "session", "user_id": u, "abilities": ["*"]}),
        _ => json!({"auth": "guest", "user_id": null}),
    }
}

/// Logged-in cookie session + valid CSRF, for the few routes that write.
pub(crate) async fn session_user(s: &AppState, h: &HeaderMap) -> Result<Session, Response> {
    let sess = Session::load(&s.ls, h).await.map_err(fail)?;
    if sess.user_id.is_none() {
        return Err(reply(401, json!({"lane": "rust", "error": "log in first (demo@example.com / password), then reload"})));
    }
    if !laneshift::verify_csrf(&s.ls, h, None, &sess) {
        return Err(reply(419, json!({"lane": "rust", "error": "CSRF token mismatch"})));
    }
    Ok(sess)
}

// HELPER: `Ctx` already ran Sanctum's guard order (session first, then bearer).  raw: s.ls.authenticate(&method, &headers)
pub async fn whoami(ctx: Ctx) -> Response {
    reply(200, json!({"lane": "rust", "who": who(&ctx)}))
}

#[derive(Deserialize)]
pub struct Mint {
    name: Option<String>,
    abilities: Option<Vec<String>>,
}

/// Issues a token exactly like `HasApiTokens::createToken` (demo convenience: real apps mint in PHP).
pub async fn mint(State(s): State<AppState>, h: HeaderMap, Json(b): Json<Mint>) -> Response {
    let sess = match session_user(&s, &h).await {
        Ok(x) => x,
        Err(r) => return r,
    };
    let uid = sess.user_id.unwrap();
    let entropy: String = {
        use rand::{distributions::Alphanumeric, Rng};
        rand::thread_rng().sample_iter(Alphanumeric).take(40).map(char::from).collect()
    };
    let plain = format!("{entropy}{}", crc32b(entropy.as_bytes()));
    let abilities = b.abilities.filter(|a| !a.is_empty()).unwrap_or_else(|| vec!["*".into()]);
    let name = b.name.filter(|n| !n.is_empty()).unwrap_or_else(|| "demo".into());
    let r = sqlx::query("INSERT INTO personal_access_tokens (tokenable_type, tokenable_id, name, token, abilities, created_at, updated_at) VALUES (?,?,?,?,?,?,?)")
        .bind("App\\Models\\User")
        .bind(uid)
        .bind(&name)
        .bind(laneshift::sanctum::hash_token(&plain))
        .bind(json!(abilities).to_string())
        .bind(now())
        .bind(now())
        .execute(&s.pool)
        .await;
    match r {
        Ok(done) => reply(200, json!({"lane": "rust", "token": format!("{}|{plain}", done.last_insert_rowid()), "name": name, "abilities": abilities,
            "note": "shown once; stored as sha256 in personal_access_tokens, same as Sanctum"})),
        Err(e) => fail(e),
    }
}

#[derive(Deserialize)]
pub struct Ability {
    ability: Option<String>,
}

// HELPER: `ctx.check()` / `ctx.can(..)`.  raw: Auth::can(&need) on `s.ls.authenticate(&method, &h)`
pub async fn protected(ctx: Ctx, Query(q): Query<Ability>) -> Response {
    let need = q.ability.unwrap_or_else(|| "read".into());
    if ctx.guest() {
        reply(401, json!({"lane": "rust", "error": "Unauthenticated.", "need": need}))
    } else if !ctx.can(&need) {
        reply(403, json!({"lane": "rust", "error": "token lacks ability", "need": need, "who": who(&ctx)}))
    } else {
        reply(200, json!({"lane": "rust", "ok": true, "need": need, "who": who(&ctx)}))
    }
}

fn limiter_key(h: &HeaderMap) -> String {
    let ip = h.get("x-forwarded-for").and_then(|v| v.to_str().ok()).and_then(|v| v.split(',').next()).map(str::trim).unwrap_or("local");
    named_key(RATE_LIMITER, ip)
}

pub async fn limited(State(s): State<AppState>, h: HeaderMap) -> Response {
    let key = limiter_key(&h);
    let t = match s.ls.rate_limiter().unwrap().throttle(&key, RATE_MAX, Duration::from_secs(RATE_DECAY_S)).await {
        Ok(t) => t,
        Err(e) => return fail(e),
    };
    let mut r = reply(if t.allowed { 200 } else { 429 }, json!({"lane": "rust", "allowed": t.allowed, "limit": t.limit, "remaining": t.remaining,
        "retry_after": t.retry_after, "redis_key": format!("{}{}", s.ls.config().cache_key(""), key),
        "php": format!("RateLimiter::hit('{key}', {RATE_DECAY_S}); RateLimiter::attempts('{key}');")}));
    for (k, v) in t.headers() {
        r.headers_mut().insert(HeaderName::from_bytes(k.to_lowercase().as_bytes()).unwrap(), HeaderValue::from_str(&v).unwrap());
    }
    r
}

pub async fn limited_reset(State(s): State<AppState>, h: HeaderMap) -> Response {
    match s.ls.rate_limiter().unwrap().clear(&limiter_key(&h)).await {
        Ok(()) => reply(200, json!({"lane": "rust", "cleared": true})),
        Err(e) => fail(e),
    }
}

pub async fn trace_info(Extension(ctx): Extension<TraceContext>, h: HeaderMap) -> Response {
    let hv = |n: &str| h.get(n).and_then(|v| v.to_str().ok()).map(String::from);
    trace::log("info", &ctx, "trace probe", json!({"note": "handler log line"}));
    reply(200, json!({"lane": "rust", "request_id": ctx.request_id, "trace_id": ctx.trace_id, "span_id": ctx.span_id,
        "parent_span_id": ctx.parent_span_id, "traceparent_out": ctx.traceparent(),
        "received": {"x-laneshift-request-id": hv("x-laneshift-request-id"), "traceparent": hv("traceparent"), "x-laneshift-lane": hv("x-laneshift-lane")},
        "otlp_export": trace::exporter().is_some()}))
}

#[derive(Deserialize)]
pub struct LogQ {
    request_id: Option<String>,
}

pub async fn logs(Query(q): Query<LogQ>) -> Response {
    let mut l = trace::recent_logs(q.request_id.as_deref());
    let skip = l.len().saturating_sub(50);
    reply(200, json!({"lane": "rust", "logs": l.split_off(skip)}))
}

/// Not behind the maintenance layer, so the lab can still show what the lane sees while the app is down.
pub async fn maintenance_status(State(s): State<AppState>, h: HeaderMap, Query(q): Query<ProbeQ>) -> Response {
    let down = match maintenance::load(&s.ls).await {
        Ok(d) => d,
        Err(e) => return fail(e),
    };
    let probe = q.path.unwrap_or_else(|| "search".into());
    let decision = down.as_ref().map(|d| match maintenance::decide(d, &probe, &h, chrono::Utc::now().timestamp()) {
        maintenance::Decision::Pass => json!({"decision": "pass"}),
        maintenance::Decision::Bypass { .. } => json!({"decision": "bypass (secret path): sets the laravel_maintenance cookie"}),
        maintenance::Decision::Redirect(to) => json!({"decision": "redirect", "to": to}),
        maintenance::Decision::Down { status, headers, .. } => json!({"decision": "down", "status": status, "headers": headers}),
    });
    reply(200, json!({"lane": "rust", "down": down.is_some(), "file": s.ls.config().maintenance.file,
        "payload": down.map(|d| json!({"status": d.status, "retry": d.retry, "refresh": d.refresh, "redirect": d.redirect,
            "secret": d.secret.is_some(), "except": d.except, "template": d.template.is_some()})),
        "probe": probe, "for_this_request": decision}))
}

#[derive(Deserialize, Default)]
pub struct ProbeQ {
    path: Option<String>,
}

pub async fn flags(State(s): State<AppState>) -> Response {
    let f = match s.ls.flags() {
        Ok(f) => f,
        Err(e) => return fail(e),
    };
    // The record is `{enabled, ..}` or a bare bool; a whole record is always "truthy", so read the field.
    let on = |v: &serde_json::Value| laneshift::flags::truthy(v.get("enabled").unwrap_or(v));
    let (all, banner) = (f.all().await, f.value("lane-banner").await.map(|v| v.as_ref().is_some_and(on)));
    match (all, banner) {
        (Ok(rows), Ok(banner)) => reply(200, json!({"lane": "rust", "banner": banner, "redis_hash": format!("{}laneshift:feature:*", s.ls.config().cache_key("")),
            "flags": rows.iter().map(|(n, v)| json!({"name": n, "value": v, "active": on(v)})).collect::<Vec<_>>()})),
        (Err(e), _) | (_, Err(e)) => fail(e),
    }
}

#[cfg(test)]
mod tests {
    #[test]
    fn crc32b_matches_php_hash() {
        // php -r 'echo hash("crc32b","abc");'
        assert_eq!(super::crc32b(b"abc"), "352441c2");
        assert_eq!(super::crc32b(b""), "00000000");
    }
}
