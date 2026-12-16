//! Laravel maintenance mode (`php artisan down`), honored the way `PreventRequestsDuringMaintenance` does:
//! secret path -> bypass cookie, valid bypass cookie -> pass, `redirect`, then the `template`/503 response
//! with `Retry-After` / `Refresh`. Reads the `file` driver (`storage/framework/down`) or the `cache` driver
//! (PHP-serialized payload at `illuminate:foundation:down`).
use crate::{Laneshift, Result, Value};
use hmac::{Hmac, Mac};
use http::HeaderMap;
use sha2::Sha256;

pub const DEFAULT_BODY: &str = "Service Unavailable";
pub const COOKIE: &str = "laravel_maintenance";
/// Never held back, so health checks keep working while the app is down.
const ALWAYS: &[&str] = &["__laneshift/health"];

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Down {
    pub status: u16,
    pub retry: Option<String>,
    pub refresh: Option<String>,
    pub redirect: Option<String>,
    pub template: Option<String>,
    pub secret: Option<String>,
    pub except: Vec<String>,
}

#[derive(Debug, Clone, PartialEq)]
pub enum Decision {
    Pass,
    /// Request path was the secret: 302 to `/` and set this `Set-Cookie` value.
    Bypass { set_cookie: String },
    Redirect(String),
    Down { status: u16, headers: Vec<(&'static str, String)>, body: String },
}

fn s(v: &serde_json::Value) -> Option<String> {
    match v {
        serde_json::Value::String(x) => Some(x.clone()),
        serde_json::Value::Number(n) => Some(n.to_string()),
        _ => None,
    }
}

impl Down {
    pub fn from_json(v: &serde_json::Value) -> Self {
        Down {
            status: v["status"].as_u64().filter(|n| (100..600).contains(n)).unwrap_or(503) as u16,
            retry: s(&v["retry"]),
            refresh: s(&v["refresh"]),
            redirect: s(&v["redirect"]),
            template: v["template"].as_str().map(String::from),
            secret: v["secret"].as_str().map(String::from),
            except: v["except"].as_array().map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect()).unwrap_or_default(),
        }
    }
}

fn strip(mut d: Down, bypass: bool) -> Down {
    if !bypass {
        d.secret = None;
    }
    d
}

/// Sync check for `/__laneshift/health`'s `maintenance` field: is the down file (`LANESHIFT_DOWN_FILE`) present?
pub fn down_file_exists() -> bool {
    let f = std::env::var("LANESHIFT_DOWN_FILE").ok().filter(|v| !v.is_empty()).unwrap_or_else(|| "storage/framework/down".into());
    std::path::Path::new(&f).exists()
}

/// Current maintenance payload, if the app is down.
pub async fn load(ls: &Laneshift) -> Result<Option<Down>> {
    let cfg = &ls.config().maintenance;
    if cfg.driver == "cache" {
        let v: Option<Value> = ls.cache()?.get(&cfg.key).await?;
        return Ok(v.map(|v| strip(Down::from_json(&v.to_json()), cfg.bypass)));
    }
    match std::fs::read_to_string(&cfg.file) {
        Ok(t) => Ok(Some(Down::from_json(&serde_json::from_str(&t)?)).map(|d| strip(d, cfg.bypass))),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(e.into()),
    }
}

fn mac(secret: &str, expires_at: &str) -> String {
    let mut m = Hmac::<Sha256>::new_from_slice(secret.as_bytes()).unwrap();
    m.update(expires_at.as_bytes());
    hex::encode(m.finalize().into_bytes())
}

/// `MaintenanceModeBypassCookie::create`, as a `Set-Cookie` value (12 h, HttpOnly, Lax).
pub fn bypass_cookie(secret: &str, now: i64) -> String {
    use base64::{engine::general_purpose::STANDARD as B64, Engine};
    let exp = now + 12 * 3600;
    let payload = format!(r#"{{"expires_at":{exp},"mac":"{}"}}"#, mac(secret, &exp.to_string()));
    let b64 = B64.encode(payload);
    let v = percent_encoding::utf8_percent_encode(&b64, percent_encoding::NON_ALPHANUMERIC);
    format!("{COOKIE}={v}; Max-Age=43200; Path=/; HttpOnly; SameSite=Lax")
}

/// `MaintenanceModeBypassCookie::isValid`.
pub fn bypass_cookie_valid(cookie: &str, secret: &str, now: i64) -> bool {
    use base64::{engine::general_purpose::STANDARD as B64, Engine};
    let raw = percent_encoding::percent_decode_str(cookie).decode_utf8_lossy().to_string();
    let Ok(bytes) = B64.decode(raw.trim_end_matches('=')).or_else(|_| B64.decode(&raw)) else { return false };
    let Ok(p) = serde_json::from_slice::<serde_json::Value>(&bytes) else { return false };
    let exp = match &p["expires_at"] {
        serde_json::Value::Number(n) => n.to_string(),
        serde_json::Value::String(x) if x.parse::<f64>().is_ok() => x.clone(),
        _ => return false,
    };
    let Some(m) = p["mac"].as_str() else { return false };
    use subtle::ConstantTimeEq;
    bool::from(mac(secret, &exp).as_bytes().ct_eq(m.as_bytes())) && exp.parse::<f64>().is_ok_and(|e| e as i64 >= now)
}

/// `Str::is`: `*` matches any run of characters.
fn glob(pat: &str, path: &str) -> bool {
    str_is(if pat == "/" { pat } else { pat.trim_matches('/') }.as_bytes(), path.as_bytes())
}

pub(crate) fn str_is(p: &[u8], t: &[u8]) -> bool {
    match p.split_first() {
        None => t.is_empty(),
        Some((b'*', rest)) => (0..=t.len()).any(|i| str_is(rest, &t[i..])),
        Some((c, rest)) => t.first() == Some(c) && str_is(rest, &t[1..]),
    }
}

/// Laravel's decision for a request. `path` is `Request::path()`: no leading slash, `/` for the root.
pub fn decide(down: &Down, path: &str, headers: &HeaderMap, now: i64) -> Decision {
    let path = if path == "/" { path } else { path.trim_matches('/') };
    // axum routes on the raw path: one with dot segments or an encoded slash never rides on an exclusion
    let raw = path.to_ascii_lowercase().replace("%2e", ".");
    let clean = !raw.contains("%2f") && !raw.contains("%5c") && !raw.split('/').any(|s| s == "." || s == "..");
    if clean && (ALWAYS.contains(&path) || down.except.iter().any(|e| glob(e, path))) {
        return Decision::Pass;
    }
    if let Some(secret) = &down.secret {
        if path == secret {
            return Decision::Bypass { set_cookie: bypass_cookie(secret, now) };
        }
        let cookie = headers
            .get_all(http::header::COOKIE)
            .iter()
            .filter_map(|h| h.to_str().ok())
            .flat_map(|h| h.split(';'))
            .find_map(|p| p.trim().split_once('=').filter(|(k, _)| *k == COOKIE).map(|(_, v)| v.to_string()));
        if cookie.is_some_and(|c| !c.is_empty() && bypass_cookie_valid(&c, secret, now)) {
            return Decision::Pass;
        }
    }
    if let Some(r) = &down.redirect {
        let target = if r == "/" { r.clone() } else { r.trim_matches('/').to_string() };
        if path != target {
            return Decision::Redirect(if target == "/" { target } else { format!("/{target}") });
        }
    }
    let mut headers = vec![];
    if let Some(r) = &down.retry {
        headers.push(("Retry-After", r.clone()));
    }
    if let Some(r) = &down.refresh {
        headers.push(("Refresh", r.clone()));
    }
    let body = down.template.clone().unwrap_or_else(|| DEFAULT_BODY.into());
    Decision::Down { status: down.status, headers, body }
}

/// Load the payload and decide. [`Decision::Pass`] when the app is up.
pub async fn check(ls: &Laneshift, path: &str, headers: &HeaderMap) -> Result<Decision> {
    let now = chrono::Utc::now().timestamp();
    Ok(match load(ls).await? {
        Some(d) => decide(&d, path, headers, now),
        None => Decision::Pass,
    })
}
