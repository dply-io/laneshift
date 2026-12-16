//! Round 3A demo endpoints (features 24-27): signed URLs, Crypt + Hash, validation, resources + pagination.
//! Each answers with the same shapes as `Round3aController` on the PHP lane, so pages can compare real Laravel
//! with the laneshift crate.
use crate::{api, fail, reply, AppState, COLS};
use axum::{
    extract::{Path, State},
    http::{header, HeaderMap, HeaderValue, StatusCode, Uri},
    response::{IntoResponse, Response},
    Json,
};
use laneshift::{resource::{self, Cursor}, signed::SignedError, Hash, Validator};
use serde_json::{json, Value as J};

/// The characters Laravel (Symfony's `getHost`) accepts in a host.
fn valid_host(h: &str) -> bool {
    !h.is_empty() && h.bytes().all(|b| b.is_ascii_alphanumeric() || b"._:[]-".contains(&b))
}

/// `scheme://host` the visitor used (the proxy sets X-Forwarded-*), like Laravel's `getSchemeAndHttpHost()`.
fn origin(h: &HeaderMap) -> String {
    let get = |k: &str| h.get(k).and_then(|v| v.to_str().ok()).map(str::to_string);
    // a host with a path or query in it would put them inside the signed URL
    let host = get("x-forwarded-host").filter(|h| valid_host(h)).or_else(|| get("host")).unwrap_or_else(|| "localhost".into());
    format!("{}://{host}", get("x-forwarded-proto").unwrap_or_else(|| "http".into()))
}

fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map_or(0, |d| d.as_secs() as i64)
}

fn enc(s: &str) -> String {
    s.bytes().map(|b| if b.is_ascii_alphanumeric() || b"-_.~".contains(&b) { (b as char).to_string() } else { format!("%{b:02X}") }).collect()
}
fn dec(s: &str) -> String {
    let b = s.replace('+', " ");
    let mut out = vec![];
    let raw = b.as_bytes();
    let mut i = 0;
    while i < raw.len() {
        match (raw[i], raw.get(i + 1..i + 3).and_then(|h| std::str::from_utf8(h).ok()).and_then(|h| u8::from_str_radix(h, 16).ok())) {
            (b'%', Some(v)) => { out.push(v); i += 3; }
            (c, _) => { out.push(c); i += 1; }
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

/// The query string as ordered pairs (PHP keeps the order, a HashMap would not).
fn pairs(uri: &Uri) -> Vec<(String, String)> {
    uri.query().unwrap_or("").split('&').filter(|p| !p.is_empty()).map(|p| p.split_once('=').map_or((dec(p), String::new()), |(k, v)| (dec(k), dec(v)))).collect()
}

// ---- 24 signed URLs ------------------------------------------------------------------------

pub async fn signed_link(State(s): State<AppState>, headers: HeaderMap, uri: Uri) -> Response {
    let q = pairs(&uri);
    let get = |k: &str| q.iter().find(|(n, _)| n == k).map(|(_, v)| v.clone());
    let ttl = get("ttl").and_then(|t| t.parse::<i64>().ok()).unwrap_or(60).clamp(1, 3600);
    let name = get("name").unwrap_or_else(|| "report.txt".into());
    let expires = now() + ttl;
    let url = s.ls.signed().make(&format!("{}/lane/rust/signed/download/42?name={}", origin(&headers), enc(&name)), Some(expires));
    reply(200, json!({"lane": "rust", "url": url, "expires_at": expires, "signed_by": "laneshift::Signed::make (same HMAC as temporarySignedRoute)"}))
}

pub async fn signed_download(State(s): State<AppState>, headers: HeaderMap, uri: Uri, Path(id): Path<i64>) -> Response {
    let full = format!("{}{}", origin(&headers), uri.path_and_query().map_or("", |p| p.as_str()));
    match s.ls.signed().verify(&full, &[]) {
        Ok(()) => {
            let name = pairs(&uri).into_iter().find(|(k, _)| k == "name").map(|p| p.1).unwrap_or_default();
            reply(200, json!({"lane": "rust", "file": name, "id": id, "content": format!("Report #{id}, served by rust after Signed::verify passed.\n")}))
        }
        // Laravel's `signed` middleware answers 403 for both
        Err(e @ (SignedError::Invalid | SignedError::Expired)) => reply(403, json!({"message": e.to_string().trim_end_matches('.')})),
    }
}

pub async fn signed_verify(State(s): State<AppState>, Json(b): Json<J>) -> Response {
    let url = b["url"].as_str().unwrap_or("");
    let (valid, reason) = match s.ls.signed().verify(url, &[]) {
        Ok(()) => (true, "ok"),
        Err(SignedError::Invalid) => (false, "invalid signature"),
        Err(SignedError::Expired) => (false, "expired"),
    };
    reply(200, json!({"lane": "rust", "valid": valid, "reason": reason}))
}

// ---- 25 Crypt and Hash ---------------------------------------------------------------------

/// The open demo endpoints never use `APP_KEY` itself: an open encrypt/decrypt endpoint on the real key would let
/// anyone read or forge Laravel's encrypted cookies. Same derivation as the PHP and Go demo lanes:
/// `hmac_sha256("laneshift-demo-crypt", raw APP_KEY)` used as an AES-256 key.
fn demo_crypt(s: &AppState) -> Result<laneshift::Crypt, laneshift::Error> {
    use base64::{engine::general_purpose::STANDARD as B64, Engine};
    use hmac::{Hmac, Mac};
    let key = s.ls.config().app_key.trim();
    let raw = match key.strip_prefix("base64:") {
        Some(b) => B64.decode(b).map_err(|e| laneshift::Error::Config(format!("APP_KEY base64: {e}")))?,
        None => key.as_bytes().to_vec(),
    };
    if raw.is_empty() {
        return Err(laneshift::Error::Config("APP_KEY is empty".into()));
    }
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(&raw).expect("hmac accepts any key length");
    m.update(b"laneshift-demo-crypt");
    let cipher = if s.ls.config().cipher.eq_ignore_ascii_case("AES-256-GCM") { laneshift::crypt::Cipher::Gcm } else { laneshift::crypt::Cipher::Cbc };
    laneshift::Crypt::new(&format!("base64:{}", B64.encode(m.finalize().into_bytes())), &[], cipher)
}

pub async fn crypt_encrypt(State(s): State<AppState>, Json(b): Json<J>) -> Response {
    match demo_crypt(&s).and_then(|c| c.encrypt_string(b["text"].as_str().unwrap_or(""))) {
        Ok(payload) => reply(200, json!({"lane": "rust", "payload": payload})),
        Err(e) => fail(e),
    }
}

pub async fn crypt_decrypt(State(s): State<AppState>, Json(b): Json<J>) -> Response {
    match demo_crypt(&s).and_then(|c| c.decrypt_string(b["payload"].as_str().unwrap_or(""))) {
        Ok(text) => reply(200, json!({"lane": "rust", "text": text})),
        Err(e) => reply(422, json!({"lane": "rust", "error": e.to_string()})),
    }
}

const COOKIE: &str = "lane_note";

/// Sets `lane_note` exactly as Laravel's EncryptCookies would (HMAC name prefix + encrypted payload).
pub async fn cookie_set(State(s): State<AppState>, Json(b): Json<J>) -> Response {
    let value = b["value"].as_str().unwrap_or("");
    match s.ls.encrypter().encrypt_cookie(COOKIE, value) {
        Ok(payload) => {
            let mut r = reply(200, json!({"lane": "rust", "set": value, "cookie_value": payload}));
            r.headers_mut().append(header::SET_COOKIE, HeaderValue::from_str(&format!("{COOKIE}={}; Max-Age=600; Path=/; HttpOnly; SameSite=Lax", enc(&payload))).unwrap());
            r
        }
        Err(e) => fail(e),
    }
}

/// Reads and validates `lane_note` (None if the MAC, key or cookie-name prefix does not check out).
pub async fn cookie_get(State(s): State<AppState>, headers: HeaderMap) -> Response {
    let raw = headers.get_all(header::COOKIE).iter().filter_map(|v| v.to_str().ok()).flat_map(|c| c.split(';')).find_map(|c| c.trim().strip_prefix(&format!("{COOKIE}=")).map(str::to_string));
    reply(200, json!({"lane": "rust", "value": raw.as_deref().and_then(|r| s.ls.encrypter().decrypt_cookie(COOKIE, r)), "raw": raw.is_some()}))
}

fn rounds() -> u32 {
    std::env::var("BCRYPT_ROUNDS").ok().and_then(|v| v.parse().ok()).unwrap_or(12)
}

pub async fn hash_make(Json(b): Json<J>) -> Response {
    let plain = b["plain"].as_str().unwrap_or("").to_string();
    let t = std::time::Instant::now();
    match tokio::task::spawn_blocking(move || Hash::make_with_cost(&plain, rounds())).await {
        Ok(Ok(hash)) => reply(200, json!({"lane": "rust", "hash": hash, "ms": t.elapsed().as_secs_f64() * 1000.0})),
        Ok(Err(e)) => fail(e),
        Err(e) => fail(e),
    }
}

/// The demo verifies a hash the *browser* sends, so refuse work factors a stored hash would never have
/// (bcrypt cost > 14, argon2 memory > 64 MiB, time > 6, lanes > 4): otherwise one request could pin a CPU.
fn affordable(hashed: &str) -> bool {
    if let Some(rest) = hashed.strip_prefix("$argon2id$") {
        let p = rest.split('$').find(|s| s.starts_with("m=")).unwrap_or("");
        let n = |k: &str| p.split(',').find_map(|x| x.strip_prefix(k)).and_then(|v| v.parse::<u64>().ok()).unwrap_or(u64::MAX);
        return n("m=") <= 65536 && n("t=") <= 6 && n("p=") <= 4;
    }
    hashed.get(4..6).and_then(|c| c.parse::<u32>().ok()).is_none_or(|c| c <= 14)
}

pub async fn hash_check(Json(b): Json<J>) -> Response {
    let (plain, hashed) = (b["plain"].as_str().unwrap_or("").to_string(), b["hashed"].as_str().unwrap_or("").to_string());
    if !affordable(&hashed) {
        return reply(422, json!({"lane": "rust", "error": "hash work factor too high for the demo (bcrypt cost <= 14, argon2 m <= 64 MiB)"}));
    }
    let check = tokio::task::spawn_blocking({ let h = hashed.clone(); move || Hash::check(&plain, &h) }).await.unwrap_or(false);
    reply(200, json!({"lane": "rust", "check": check, "needs_rehash": Hash::needs_rehash_with_cost(&hashed, rounds())}))
}

// ---- 26 validation -------------------------------------------------------------------------

/// Same rules, same order as `Round3aController::RULES`.
const RULES: [(&str, &str); 8] = [
    ("name", "required|string|min:3|max:40"),
    ("email", "required|email|unique:users,email"),
    ("age", "required|integer|between:18,120"),
    ("password", "required|string|min:8|confirmed"),
    ("role", "required|in:buyer,seller"),
    ("tos", "accepted"),
    ("tags", "array|max:4"),
    ("tags.*", "alpha_dash|max:10"),
];

/// What `TrimStrings` + `ConvertEmptyStringsToNull` do to a Laravel request before validation.
fn normalize(v: J) -> J {
    match v {
        J::String(s) => if s.trim().is_empty() { J::Null } else { J::String(s.trim().to_string()) },
        J::Array(a) => J::Array(a.into_iter().map(normalize).collect()),
        J::Object(o) => J::Object(o.into_iter().map(|(k, v)| (k, normalize(v))).collect()),
        v => v,
    }
}

pub async fn validate(State(s): State<AppState>, Json(b): Json<J>) -> Response {
    match Validator::make(normalize(b), RULES).with_db(&s.ls).validate().await {
        Ok(v) => reply(200, json!({"lane": "rust", "valid": true, "validated": v.0})),
        // exactly Laravel's 422 body: {"message": "... (and N more errors)", "errors": {...}}
        Err(e) => reply(StatusCode::UNPROCESSABLE_ENTITY.as_u16(), e.to_json()),
    }
}

// ---- 27 resources and pagination -----------------------------------------------------------

pub async fn products_page(State(s): State<AppState>, headers: HeaderMap, uri: Uri) -> Response {
    let all = pairs(&uri);
    let get = |k: &str| all.iter().find(|(n, _)| n == k).map(|(_, v)| v.as_str());
    let per = get("per_page").and_then(|v| v.parse::<i64>().ok()).unwrap_or(5).clamp(1, 50);
    let kind = get("kind").unwrap_or("length");
    // Laravel's withQueryString(): everything but the page / cursor parameter
    let skip = if kind == "cursor" { "cursor" } else { "page" };
    let query: Vec<(&str, &str)> = all.iter().filter(|(k, _)| k != skip).map(|(k, v)| (k.as_str(), v.as_str())).collect();
    let path = format!("{}{}", origin(&headers), uri.path());
    let page = get("page").and_then(|v| v.parse::<i64>().ok()).filter(|p| *p >= 1).unwrap_or(1);
    let pool = &s.pool;
    let fetch = |sql: String, binds: Vec<i64>| async move {
        let mut q = sqlx::query_as::<_, crate::Product>(sqlx::AssertSqlSafe(sql));
        for b in binds {
            q = q.bind(b);
        }
        q.fetch_all(pool).await
    };
    let result = match kind {
        "simple" => fetch(format!("SELECT {COLS} FROM products ORDER BY id LIMIT ?1 OFFSET ?2"), vec![per + 1, (page - 1) * per]).await
            .map(|rows| resource::simple_paginate(rows.iter().map(api).collect(), per, page, &path, &query)),
        "cursor" => {
            let cursor = get("cursor").and_then(Cursor::decode);
            let id = cursor.as_ref().and_then(|c| c.params.iter().find(|(k, _)| k == "id")).and_then(|(_, v)| v.as_i64());
            let sql = match (&cursor, id) {
                (Some(c), Some(_)) if !c.points_to_next => format!("SELECT {COLS} FROM products WHERE id < ?2 ORDER BY id DESC LIMIT ?1"),
                (Some(_), Some(_)) => format!("SELECT {COLS} FROM products WHERE id > ?2 ORDER BY id LIMIT ?1"),
                _ => format!("SELECT {COLS} FROM products WHERE ?2 = ?2 ORDER BY id LIMIT ?1"),
            };
            fetch(sql, vec![per + 1, id.unwrap_or(0)]).await
                .map(|rows| resource::cursor_paginate(rows.iter().map(api).collect(), per, cursor.as_ref().filter(|_| id.is_some()), &["id"], &path, &query))
        }
        _ => {
            let total: Result<(i64,), _> = sqlx::query_as("SELECT COUNT(*) FROM products").fetch_one(&s.pool).await;
            match total {
                Ok((total,)) => fetch(format!("SELECT {COLS} FROM products ORDER BY id LIMIT ?1 OFFSET ?2"), vec![per, (page - 1) * per]).await
                    .map(|rows| resource::paginate(rows.iter().map(api).collect(), total, per, page, &path, &query)),
                Err(e) => Err(e),
            }
        }
    };
    match result {
        Ok(body) => {
            let mut r = (StatusCode::OK, Json(body)).into_response();
            r.headers_mut().insert("x-served-by", HeaderValue::from_static("rust"));
            r
        }
        Err(e) => fail(e),
    }
}

#[cfg(test)]
mod origin_tests {
    use super::*;

    #[test]
    fn a_forwarded_host_cannot_carry_a_path_into_a_signed_url() {
        let mut h = HeaderMap::new();
        h.insert("host", HeaderValue::from_static("shop.test"));
        h.insert("x-forwarded-host", HeaderValue::from_static("shop.test/lane/php/files/local/x?y="));
        assert_eq!(origin(&h), "http://shop.test");
        h.insert("x-forwarded-host", HeaderValue::from_static("cdn.test:8443"));
        assert_eq!(origin(&h), "http://cdn.test:8443");
    }
}
