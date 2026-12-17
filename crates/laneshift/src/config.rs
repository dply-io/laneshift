//! Reads `storage/laneshift/config.json` (the file written by `laneshift:export-config`).
//!
//! Besides `lanes`/`routes` from the route map, the exporter may add the runtime sections below;
//! every one of them falls back to the matching Laravel env var so a lane can run from `.env` alone.
//! ```json
//! { "lanes": {...}, "routes": [...],
//!   "app_key": "base64:...", "previous_keys": [], "cipher": "AES-256-CBC",
//!   "session": {"driver": "redis", "cookie": "laravel_session", "table": "sessions", "lifetime": 120},
//!   "cache": {"prefix": "laravel-cache-"}, "redis": {"url": "redis://127.0.0.1", "prefix": "", "default_db": 0, "session_db": 0, "cache_db": 1, "lock_db": 0},
//!   "database": {"url": "sqlite://db.sqlite"},
//!   "queue": {"failed_table": "failed_jobs", "retry_after": 60},
//!   "sanctum": {"expiration": null, "track_last_used_at": true},
//!   "maintenance": {"driver": "file", "file": "/abs/storage/framework/down"},
//!   "flags": {"key": "laneshift:flags"} }
//! ```
use std::net::IpAddr;
use crate::{Error, Result};
use serde::Deserialize;
use std::{collections::HashMap, path::Path};

#[derive(Debug, Clone, Deserialize, Default)]
pub struct Lane {
    pub url: String,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct SessionCfg {
    pub driver: String,
    pub cookie: String,
    pub table: String,
    pub lifetime: i64,
    /// Written by `export-config` when the app uses `AuthenticateSession`: a logged-in session then counts only
    /// while its `password_hash_web` matches the user's password. No `users`: nobody can be checked.
    pub authenticate_session: bool,
    /// Written by `export-config` when Sanctum is installed: `config('sanctum.stateful')` with `statefulApi()`,
    /// else empty. In `authenticate` and the `web_api` group the session cookie then counts for requests from
    /// these frontends only, as on Laravel's `api` group. Absent (no Sanctum): no such limit.
    pub sanctum_stateful: Option<Vec<String>>,
    /// Sanctum runs its password check for those requests.
    pub sanctum_authenticate_session: bool,
    pub users: Option<UsersTable>,
    /// Written by `export-config` when the app runs Laravel 13's `PreventRequestForgery`: an unsafe request the
    /// browser marks `Sec-Fetch-Site: same-origin` then needs no token. None: tokens only.
    pub origin_check: Option<OriginCheck>,
    /// `session.encrypt`: the stored payload is `Crypt::encrypt(payload)`, in every store.
    pub encrypt: bool,
    /// `file` driver: `session.files`, which must be the same filesystem PHP writes (`LANESHIFT_SESSION_FILES`
    /// overrides the path, e.g. for another mount point).
    pub files: String,
    /// `file` driver: `session.lottery`, the odds of sweeping expired files on a request. Empty: never.
    pub lottery: Vec<u32>,
    /// `cookie` driver: the attributes of the cookie that holds the session.
    pub path: String,
    pub domain: Option<String>,
    /// null: `Secure` when the request came over https.
    pub secure: Option<bool>,
    pub same_site: Option<String>,
    pub expire_on_close: bool,
    /// `session.serialization`, `php` or `json`: how a new session is written.
    pub serialization: String,
}
impl Default for SessionCfg {
    fn default() -> Self {
        Self {
            driver: "redis".into(),
            cookie: "laravel_session".into(),
            table: "sessions".into(),
            lifetime: 120,
            authenticate_session: false,
            sanctum_stateful: None,
            sanctum_authenticate_session: false,
            users: None,
            origin_check: None,
            encrypt: false,
            files: "storage/framework/sessions".into(),
            lottery: vec![],
            path: "/".into(),
            domain: None,
            secure: None,
            same_site: Some("lax".into()),
            expire_on_close: false,
            serialization: "php".into(),
        }
    }
}

/// Where the guard's users keep their password.
#[derive(Debug, Clone, Deserialize)]
pub struct UsersTable {
    pub table: String,
    pub id: String,
    pub password: String,
    /// The soft-delete column, "" when the user model does not soft delete.
    #[serde(default)]
    pub deleted_at: String,
    /// The `remember_token` column, "" for no "remember me".
    #[serde(default)]
    pub remember_token: String,
}

/// `PreventRequestForgery::hasValidOrigin` and its two switches.
#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct OriginCheck {
    pub allow_same_site: bool,
    pub origin_only: bool,
}

#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct Url {
    pub url: String,
    pub prefix: String,
    /// `redis` only, written by `export-config`: Laravel's database numbers for the default connection
    /// (queues), sessions, the cache and its locks. Each replaces the database in `url`.
    pub default_db: Option<i64>,
    /// Absent: the default connection's.
    pub lock_db: Option<i64>,
    pub session_db: Option<i64>,
    pub cache_db: Option<i64>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct QueueCfg {
    pub failed_table: String,
    pub retry_after: i64,
}
impl Default for QueueCfg {
    fn default() -> Self {
        Self { failed_table: "failed_jobs".into(), retry_after: 60 }
    }
}

/// Sanctum: `expiration` is `config('sanctum.expiration')` in minutes (null = never).
#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct SanctumCfg {
    pub expiration: Option<i64>,
    pub track_last_used_at: bool,
    pub table: String,
    /// `tokenable_type` of the users this lane may treat as the logged-in user (morph alias or class name).
    pub user_model: String,
    pub users_table: String,
    /// `config('sanctum.token_prefix')`, put in front of newly created tokens.
    pub token_prefix: String,
}
impl Default for SanctumCfg {
    fn default() -> Self {
        Self {
            expiration: None,
            track_last_used_at: true,
            table: "personal_access_tokens".into(),
            user_model: "App\\Models\\User".into(),
            users_table: "users".into(),
            token_prefix: String::new(),
        }
    }
}

/// Maintenance mode: `file` driver reads `storage/framework/down`; `cache` driver reads the
/// serialized payload Laravel's `CacheBasedMaintenanceMode` stores under `key` in the cache.
#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct MaintenanceCfg {
    pub driver: String,
    pub file: String,
    pub key: String,
    /// Honor the `secret` bypass cookie like Laravel does. Off by default: ARCHITECTURE.md §12 leaves bypass to the proxy/PHP tier.
    pub bypass: bool,
}
impl Default for MaintenanceCfg {
    fn default() -> Self {
        Self { driver: "file".into(), file: "storage/framework/down".into(), key: "illuminate:foundation:down".into(), bypass: false }
    }
}

/// Feature flags hash (see `flags`): field name inside the Redis hash key `<redis.prefix><key>`.
#[derive(Debug, Clone, Deserialize)]
#[serde(default)]
pub struct FlagsCfg {
    pub key: String,
}
impl Default for FlagsCfg {
    fn default() -> Self {
        Self { key: "laneshift:flags".into() }
    }
}

fn nullable<'de, D: serde::Deserializer<'de>, T: serde::de::DeserializeOwned + Default>(d: D) -> std::result::Result<T, D::Error> {
    Ok(Option::<T>::deserialize(d)?.unwrap_or_default())
}
/// Ports and flags come out of `.env` as strings or numbers depending on who wrote the file.
fn loose_u16<'de, D: serde::Deserializer<'de>>(d: D) -> std::result::Result<u16, D::Error> {
    Ok(match serde_json::Value::deserialize(d)? {
        serde_json::Value::Number(n) => n.as_u64().unwrap_or(0) as u16,
        serde_json::Value::String(s) => s.trim().parse().unwrap_or(0),
        _ => 0,
    })
}
fn loose_bool<'de, D: serde::Deserializer<'de>>(d: D) -> std::result::Result<bool, D::Error> {
    Ok(match serde_json::Value::deserialize(d)? {
        serde_json::Value::Bool(b) => b,
        serde_json::Value::String(s) => matches!(s.to_ascii_lowercase().as_str(), "1" | "true" | "on" | "yes"),
        serde_json::Value::Number(n) => n.as_i64().unwrap_or(0) != 0,
        _ => false,
    })
}

/// One entry of `config('filesystems.disks')` (feature 28). `driver` is `local` or `s3`.
#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct DiskCfg {
    #[serde(deserialize_with = "nullable")] pub driver: String,
    #[serde(deserialize_with = "nullable")] pub root: String,
    #[serde(deserialize_with = "nullable")] pub url: String,
    #[serde(deserialize_with = "nullable")] pub visibility: String,
    #[serde(deserialize_with = "nullable")] pub bucket: String,
    #[serde(deserialize_with = "nullable")] pub region: String,
    #[serde(deserialize_with = "nullable")] pub key: String,
    #[serde(deserialize_with = "nullable")] pub secret: String,
    #[serde(deserialize_with = "nullable")] pub token: String,
    #[serde(deserialize_with = "nullable")] pub endpoint: String,
    #[serde(deserialize_with = "loose_bool")] pub use_path_style_endpoint: bool,
}

/// `config('broadcasting.connections.reverb|pusher')` flattened (feature 28).
#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct BroadcastCfg {
    #[serde(deserialize_with = "nullable")] pub driver: String,
    #[serde(deserialize_with = "nullable")] pub app_id: String,
    #[serde(deserialize_with = "nullable")] pub key: String,
    #[serde(deserialize_with = "nullable")] pub secret: String,
    #[serde(deserialize_with = "nullable")] pub host: String,
    #[serde(deserialize_with = "loose_u16")] pub port: u16,
    #[serde(deserialize_with = "nullable")] pub scheme: String,
}
impl BroadcastCfg {
    /// `scheme://host:port` the events API lives at (defaults: http, 127.0.0.1, 80/443; Reverb's own default port is 8080).
    pub fn base_url(&self) -> String {
        let scheme = if self.scheme.is_empty() { "http" } else { &self.scheme };
        let host = if self.host.is_empty() { "127.0.0.1" } else { &self.host };
        let port = if self.port != 0 { self.port } else if scheme == "https" { 443 } else { 80 };
        format!("{scheme}://{host}:{port}")
    }
}

#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct AppCfg {
    /// `config('app.timezone')`: the zone Laravel stores timestamps in; empty = UTC.
    pub timezone: String,
}

#[derive(Debug, Clone, Deserialize, Default)]
#[serde(default)]
pub struct Config {
    pub app: AppCfg,
    pub lanes: HashMap<String, Lane>,
    pub routes: Vec<serde_json::Value>,
    pub app_key: String,
    pub previous_keys: Vec<String>,
    pub cipher: String,
    pub session: SessionCfg,
    pub cache: Url,
    pub redis: Url,
    pub database: Url,
    pub queue: QueueCfg,
    pub sanctum: SanctumCfg,
    pub maintenance: MaintenanceCfg,
    pub flags: FlagsCfg,
    pub disks: HashMap<String, DiskCfg>,
    pub broadcast: BroadcastCfg,
    /// Proxies whose `X-Forwarded-For` is read (addresses or CIDRs; `*`: whoever connects, for a lane only a proxy
    /// can reach). Empty: loopback. `LANESHIFT_TRUSTED_PROXIES` (comma separated) replaces it.
    pub trusted_proxies: Vec<String>,
}

/// `10.0.0.0/8` or a bare address.
fn cidr(s: &str) -> Option<(IpAddr, u32)> {
    let (ip, len) = s.split_once('/').map_or((s, None), |(i, l)| (i, Some(l)));
    let ip: IpAddr = ip.parse().ok()?;
    let max = if ip.is_ipv4() { 32 } else { 128 };
    let len = match len {
        Some(l) => l.parse().ok().filter(|l| *l <= max)?,
        None => max,
    };
    Some((ip, len))
}

/// Is `ip` a proxy whose `X-Forwarded-For` is read? An empty list means loopback. `*` is the caller's business.
#[cfg_attr(not(feature = "axum"), allow(dead_code))] // only the axum helpers read client addresses
pub(crate) fn trusted(list: &[String], ip: IpAddr) -> bool {
    if list.is_empty() {
        return ip.is_loopback();
    }
    let bits = |a: IpAddr| match a {
        IpAddr::V4(a) => (u128::from(u32::from(a)) << 96, true),
        IpAddr::V6(a) => (u128::from(a), false),
    };
    list.iter().filter_map(|p| cidr(p)).any(|(net, len)| {
        let ((a, v4), (b, net_v4)) = (bits(ip), bits(net));
        v4 == net_v4 && (len == 0 || (a ^ b) >> (128 - len) == 0)
    })
}

fn env(k: &str) -> Option<String> {
    std::env::var(k).ok().filter(|v| !v.is_empty())
}

impl Config {
    /// `<laravel root>/storage/laneshift/config.json`.
    pub fn load_from_root(root: impl AsRef<Path>) -> Result<Self> {
        Self::load(root.as_ref().join("storage/laneshift/config.json"))
    }

    pub fn load(path: impl AsRef<Path>) -> Result<Self> {
        let p = path.as_ref();
        let s = std::fs::read_to_string(p).map_err(|e| Error::Config(format!("{}: {e}", p.display())))?;
        Self::from_json(&s)
    }

    pub fn from_json(s: &str) -> Result<Self> {
        let mut c: Config = serde_json::from_str(s)?;
        let given: serde_json::Value = serde_json::from_str(s)?;
        c.apply_env(given["redis"]["prefix"].is_string(), given["cache"]["prefix"].is_string());
        for p in &c.trusted_proxies {
            if p != "*" && cidr(p).is_none() {
                return Err(Error::Config(format!("trusted_proxies: '{p}' is not an address or CIDR")));
            }
        }
        Ok(c)
    }

    /// An exported `""` is a prefix, not a missing one: only an absent prefix is taken from the env.
    fn apply_env(&mut self, redis_prefix: bool, cache_prefix: bool) {
        let fill = |f: &mut String, k: &str| {
            if f.is_empty() {
                if let Some(v) = env(k) {
                    *f = v;
                }
            }
        };
        fill(&mut self.app_key, "APP_KEY");
        fill(&mut self.redis.url, "REDIS_URL");
        if !redis_prefix {
            fill(&mut self.redis.prefix, "REDIS_PREFIX");
        }
        if !cache_prefix {
            fill(&mut self.cache.prefix, "CACHE_PREFIX");
        }
        fill(&mut self.database.url, "DATABASE_URL");
        let b = &mut self.broadcast;
        let reverb = b.driver != "pusher";
        let (id, key, secret, host, port, scheme) = if reverb {
            ("REVERB_APP_ID", "REVERB_APP_KEY", "REVERB_APP_SECRET", "REVERB_HOST", "REVERB_PORT", "REVERB_SCHEME")
        } else {
            ("PUSHER_APP_ID", "PUSHER_APP_KEY", "PUSHER_APP_SECRET", "PUSHER_HOST", "PUSHER_PORT", "PUSHER_SCHEME")
        };
        fill(&mut b.app_id, id);
        fill(&mut b.key, key);
        fill(&mut b.secret, secret);
        fill(&mut b.host, host);
        fill(&mut b.scheme, scheme);
        if b.port == 0 {
            b.port = env(port).and_then(|p| p.parse().ok()).unwrap_or(0);
        }
        if self.previous_keys.is_empty() {
            self.previous_keys = env("APP_PREVIOUS_KEYS").map(|v| v.split(',').map(str::to_string).collect()).unwrap_or_default();
        }
        if let Some(v) = env("LANESHIFT_TRUSTED_PROXIES") {
            self.trusted_proxies = v.split(',').map(str::trim).filter(|s| !s.is_empty()).map(str::to_string).collect();
        }
        if let Some(f) = env("LANESHIFT_SESSION_FILES") {
            self.session.files = f;
        }
        if let Some(f) = env("LANESHIFT_DOWN_FILE") {
            self.maintenance.file = f;
        }
        if self.cipher.is_empty() {
            self.cipher = env("APP_CIPHER").unwrap_or_else(|| "AES-256-CBC".into());
        }
    }

    /// Key as Redis sees it for the cache store: connection prefix + cache prefix + name.
    pub fn cache_key(&self, name: &str) -> String {
        format!("{}{}{}", self.redis.prefix, self.cache.prefix, name)
    }
}
