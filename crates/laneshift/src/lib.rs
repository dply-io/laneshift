//! laneshift: serve selected Laravel routes from Rust while sharing sessions, cache, locks and queues.
pub mod broadcast;
pub mod cache;
pub mod config;
pub mod crypt;
mod error;
pub mod php;
mod entities;
pub mod flags;
pub mod hash;
pub mod inertia;
pub mod maintenance;
pub mod queue;
pub mod ratelimit;
pub mod rcache;
pub mod resource;
pub mod sanctum;
pub mod session;
pub mod session_write;
pub mod signed;
pub mod storage;
pub mod validation;
pub mod trace;

pub use cache::{Cache, Guard, Lock};
pub use config::Config;
pub use error::{Error, Result};
pub use php::Value;
pub use queue::{Job, Queue};
pub use ratelimit::RateLimiter;
pub use broadcast::Broadcast;
pub use rcache::ResponseCache;
pub use sanctum::{Auth, AccessToken};
pub use storage::{Disk, Storage, Upload, UploadOptions};
pub use session::{verify_csrf, Session};
pub use crypt::Crypt;
pub use hash::Hash;
pub use resource::Resource;
pub use signed::{Signed, SignedError};
pub use validation::{Validated, ValidationErrors, Validator};

pub mod helpers;
pub mod prelude;

use sqlx::AnyPool;
use std::sync::Arc;

pub const LANE: &str = "rust";

struct Inner {
    config: Config,
    enc: crypt::Encrypter,
    redis: Option<redis::aio::ConnectionManager>,
    session_redis: Option<redis::aio::ConnectionManager>,
    cache_redis: Option<redis::aio::ConnectionManager>,
    lock_redis: Option<redis::aio::ConnectionManager>,
    db: Option<AnyPool>,
    postgres: bool,
}

/// Shared handle (cheap to clone) holding config, decrypter, Redis and DB connections.
#[derive(Clone)]
pub struct Laneshift(Arc<Inner>);

impl Laneshift {
    /// Connects to Redis and the database for whichever of them the config names.
    pub async fn connect(config: Config) -> Result<Self> {
        sqlx::any::install_default_drivers();
        let cipher = if config.cipher.to_ascii_uppercase().ends_with("-GCM") { crypt::Cipher::Gcm } else { crypt::Cipher::Cbc };
        let enc = crypt::Encrypter::new(&config.app_key, &config.previous_keys, cipher)?;
        let (redis, session_redis, cache_redis, lock_redis) = match config.redis.url.as_str() {
            "" => (None, None, None, None),
            url => {
                let r = &config.redis;
                let default = redis_on(url, r.default_db).await?;
                let on = |db: Option<i64>| {
                    let default = default.clone();
                    async move {
                        match db {
                            Some(_) if db != r.default_db => redis_on(url, db).await,
                            _ => Ok(default),
                        }
                    }
                };
                let (session, cache) = (on(r.session_db).await?, on(r.cache_db).await?);
                let lock = on(r.lock_db).await?;
                (Some(default), Some(session), Some(cache), Some(lock))
            }
        };
        let db = match config.database.url.as_str() {
            "" => None,
            url => Some(AnyPool::connect(url).await?),
        };
        let postgres = config.database.url.starts_with("postgres");
        Ok(Self(Arc::new(Inner { config, enc, redis, session_redis, cache_redis, lock_redis, db, postgres })))
    }

    pub fn config(&self) -> &Config {
        &self.0.config
    }
    /// `Crypt::encrypt` / `encrypt_string` with this app's key(s) and cipher.
    pub fn crypt(&self) -> crypt::Crypt {
        crypt::Crypt(self.0.enc.clone())
    }
    /// Signed URLs keyed with `APP_KEY` (+ `APP_PREVIOUS_KEYS` when verifying).
    pub fn signed(&self) -> Signed {
        Signed::new(&self.0.config.app_key, &self.0.config.previous_keys)
    }
    pub fn encrypter(&self) -> &crypt::Encrypter {
        &self.0.enc
    }
    pub fn db(&self) -> Option<&AnyPool> {
        self.0.db.as_ref()
    }
    /// Laravel's default connection: queues.
    pub(crate) fn redis(&self) -> Result<redis::aio::ConnectionManager> {
        connected(&self.0.redis)
    }
    pub(crate) fn session_redis(&self) -> Result<redis::aio::ConnectionManager> {
        connected(&self.0.session_redis)
    }
    pub(crate) fn lock_redis(&self) -> Result<redis::aio::ConnectionManager> {
        connected(&self.0.lock_redis)
    }
    pub(crate) fn cache_redis(&self) -> Result<redis::aio::ConnectionManager> {
        connected(&self.0.cache_redis)
    }
    /// SQL placeholder for the nth bind parameter (1-based).
    pub(crate) fn is_postgres(&self) -> bool {
        self.0.postgres
    }
    pub(crate) fn ph(&self, n: usize) -> String {
        if self.0.postgres { format!("${n}") } else { "?".into() }
    }
    pub fn cache(&self) -> Result<Cache> {
        Cache::new(self)
    }
    pub fn rate_limiter(&self) -> Result<RateLimiter> {
        RateLimiter::new(self)
    }
    /// Sanctum guard: session cookie (with CSRF proof on unsafe methods), else bearer token.
    pub async fn authenticate(&self, method: &http::Method, headers: &http::HeaderMap) -> Result<Auth> {
        sanctum::authenticate(self, method, headers).await
    }
    /// `createToken()`: returns the plain text (`<id>|<token>`, shown once) and the stored token.
    pub async fn create_token(
        &self, tokenable_type: &str, tokenable_id: impl std::fmt::Display, name: &str, abilities: Option<&[&str]>,
        expires_at: Option<chrono::DateTime<chrono::Utc>>,
    ) -> Result<(String, AccessToken)> {
        sanctum::create_token(self, tokenable_type, tokenable_id, name, abilities, expires_at).await
    }
    /// Deletes one token (`$token->delete()`); `Ok(false)` when there was none.
    pub async fn revoke_token(&self, id: i64) -> Result<bool> {
        sanctum::revoke(self, id).await
    }
    /// Deletes every token of one owner (`$user->tokens()->delete()`); returns how many.
    pub async fn revoke_all_tokens(&self, tokenable_type: &str, tokenable_id: impl std::fmt::Display) -> Result<u64> {
        sanctum::revoke_all(self, tokenable_type, tokenable_id).await
    }
    pub fn flags(&self) -> Result<flags::Flags> {
        flags::Flags::new(self)
    }
    /// `Storage::disk($name)` from the exported `disks` config.
    pub fn disk(&self, name: &str) -> Result<Disk> {
        Storage::disk(&self.0.config, name)
    }
    pub fn broadcast(&self) -> Broadcast {
        Broadcast::new(&self.0.config.broadcast)
    }
    pub fn response_cache(&self) -> Result<ResponseCache> {
        ResponseCache::new(self)
    }
    pub fn queue(&self) -> Result<Queue> {
        Queue::new(self, LANE)
    }
}

fn connected(c: &Option<redis::aio::ConnectionManager>) -> Result<redis::aio::ConnectionManager> {
    c.clone().ok_or_else(|| Error::Config("redis.url (or REDIS_URL) not set".into()))
}

async fn redis_on(url: &str, db: Option<i64>) -> Result<redis::aio::ConnectionManager> {
    let mut info = redis::IntoConnectionInfo::into_connection_info(url)?;
    if let Some(db) = db {
        info.redis.db = db;
    }
    Ok(redis::aio::ConnectionManager::new(redis::Client::open(info)?).await?)
}

/// Body for `GET /__laneshift/health`.
pub fn health_json() -> serde_json::Value {
    serde_json::json!({"ok": true, "lane": LANE, "maintenance": maintenance::down_file_exists()})
}

#[cfg(feature = "axum")]
pub mod axum_support {
    //! `health_router()` and a `Session` extractor (needs `Laneshift: FromRef<State>`).
    use super::*;
    use axum::{
        extract::{FromRef, FromRequestParts, Request, State},
        http::{request::Parts, HeaderMap, HeaderName, HeaderValue, StatusCode},
        middleware::Next,
        response::{IntoResponse, Response},
        routing::get,
        Json, Router,
    };
    use crate::{maintenance::{self, Decision}, trace::{self, Span, TraceContext}};

    pub fn health_router<S: Clone + Send + Sync + 'static>() -> Router<S> {
        Router::new().route("/__laneshift/health", get(|| async { Json(health_json()) }))
    }

    impl<S> FromRequestParts<S> for Session
    where
        Laneshift: FromRef<S>,
        S: Send + Sync,
    {
        type Rejection = (StatusCode, String);
        async fn from_request_parts(parts: &mut Parts, state: &S) -> std::result::Result<Self, Self::Rejection> {
            Session::load(&Laneshift::from_ref(state), &parts.headers)
                .await
                .map_err(|e| (StatusCode::INTERNAL_SERVER_ERROR, e.to_string()))
        }
    }

    /// Tracing middleware: `axum::middleware::from_fn(laneshift::axum_support::trace_layer)`.
    /// Adopts/creates the request id + traceparent (handlers read `Extension<TraceContext>`), echoes both on the
    /// response, writes one JSON log line, and exports a span when OTLP is configured and the trace is sampled.
    /// The health probe and `LANESHIFT_TRACE_SKIP_PATHS` are neither logged nor exported ([`trace::skip_paths`]).
    pub async fn trace_layer(mut req: Request, next: Next) -> Response {
        let ctx = TraceContext::from_headers(req.headers());
        let (method, path) = (req.method().to_string(), req.uri().path().to_string());
        req.extensions_mut().insert(ctx.clone());
        let (start, t0) = (trace::now_ns(), std::time::Instant::now());
        let mut res = next.run(req).await;
        let status = res.status().as_u16();
        ctx.inject(res.headers_mut());
        if trace::skip_paths().contains(&path) {
            return res;
        }
        trace::log("info", &ctx, "request", serde_json::json!({
            "method": method, "path": path, "status": status, "ms": t0.elapsed().as_secs_f64() * 1000.0,
            "parent_span_id": ctx.parent_span_id,
        }));
        if let Some(o) = trace::exporter().filter(|_| ctx.sampled()) {
            let span = Span {
                name: format!("{method} {path}"), start_ns: start, end_ns: trace::now_ns(), error: status >= 500, ctx,
                attrs: vec![("http.request.method".into(), method), ("url.path".into(), path), ("http.response.status_code".into(), status.to_string())],
            };
            tokio::spawn(async move {
                if let Err(e) = o.export(&[span]).await {
                    eprintln!("{}", serde_json::json!({"level": "error", "lane": LANE, "msg": format!("otlp export failed: {e}")}));
                }
            });
        }
        res
    }

    /// Laravel's `redirect()` is a 302.
    fn found(to: &str) -> Response {
        (StatusCode::FOUND, [(axum::http::header::LOCATION, to)]).into_response()
    }

    /// Maintenance middleware: `from_fn_with_state(ls, laneshift::axum_support::maintenance_layer)`.
    pub async fn maintenance_layer(State(ls): State<Laneshift>, req: Request, next: Next) -> Response {
        let path = req.uri().path().to_string();
        let req_trace = req.extensions().get::<TraceContext>().cloned();
        let accept = req.headers().get("accept").and_then(|v| v.to_str().ok()).unwrap_or("").to_string();
        match maintenance::check(&ls, &path, req.headers()).await {
            Ok(Decision::Pass) => next.run(req).await,
            Ok(Decision::Bypass { set_cookie }) => {
                let mut r = found("/");
                r.headers_mut().insert("set-cookie", HeaderValue::from_str(&set_cookie).unwrap());
                r
            }
            Ok(Decision::Redirect(to)) => found(&to),
            Ok(Decision::Down { status, headers, body }) => {
                let code = StatusCode::from_u16(status).unwrap_or(StatusCode::SERVICE_UNAVAILABLE);
                let wants_json = accept.contains("json");
                let mut r = match (wants_json, body == maintenance::DEFAULT_BODY) {
                    (true, true) => (code, Json(serde_json::json!({"message": body}))).into_response(),
                    _ => (code, axum::response::Html(body)).into_response(),
                };
                for (k, v) in headers {
                    if let Ok(v) = HeaderValue::from_str(&v) {
                        r.headers_mut().insert(HeaderName::from_bytes(k.as_bytes()).unwrap(), v);
                    }
                }
                r
            }
            // fail closed, and keep the cause in the log (it can hold paths or server addresses)
            Err(e) => {
                let trace = req_trace.unwrap_or_else(|| TraceContext::from_headers(&HeaderMap::new()));
                trace::log("error", &trace, &e.to_string(), serde_json::json!({}));
                (StatusCode::SERVICE_UNAVAILABLE, "Service Unavailable").into_response()
            }
        }
    }
}
