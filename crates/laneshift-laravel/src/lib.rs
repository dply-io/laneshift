//! A [`SessionStore`] for [Laravel Rust](https://github.com/laravel/rust) over the sessions PHP Laravel writes: a
//! lane sees who is logged in, checks the same CSRF token, and can log users in and out, in the format PHP reads.
//!
//! ```no_run
//! # fn main() {
//! use laneshift_laravel::PhpSessions;
//!
//! laravel::Application::configure().with_services(|app| {
//!     // "redis" or "database", whatever SESSION_DRIVER is: this replaces the framework's own store
//!     app.sessions().extend("redis", |_| async {
//!         let config = laneshift::Config::load_from_root("/var/www/app")?;
//!         let shift = laneshift::Laneshift::connect(config).await?;
//!         // the user's stored password hash, which the framework's login check needs
//!         PhpSessions::new(shift, |_user_id| async { Ok(None) })
//!     });
//! });
//! # }
//! ```

use std::future::Future;
use std::marker::PhantomData;
use std::pin::Pin;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use axum::extract::FromRequestParts as _;
use base64::Engine as _;
use base64::engine::general_purpose::STANDARD as B64;
use hmac::{Hmac, Mac};
use laneshift::inertia::SessionState;
use laneshift::session::{LOGIN_KEY, REMEMBER_COOKIE, Session};
use laneshift::session_write::{self, SessionWrite};
use laneshift::{Laneshift, Value as Php};
use laravel::auth::{Auth, Authenticatable};
use laravel::cookie::Cookie;
use laravel::http::{Middleware, Next, Request, Response};
use laravel::session::{Identity, Session as LaneSession, SessionStore, Write};
use serde_json::{Map, Value, json};
use sha2::Sha256;
use subtle::ConstantTimeEq as _;

type Lookup = Arc<dyn Fn(String) -> Pin<Box<dyn Future<Output = laravel::Result<Option<String>>> + Send>> + Send + Sync>;

/// Holds, inside the framework's payload, what `read` presented and the bytes PHP had stored, so that `write` can
/// tell what the request changed. A flushed session loses it.
const CARRIED: &str = "_laneshift";
/// The user the framework's guard holds, signed by [`guard`]: what lets a user without a password log in.
const LOGGED_IN: &str = "_laneshift_login";
/// PHP's session names a user whose login no longer counts, so no remember cookie may log one in.
const HELD: &str = "_laneshift_held";
const HASH: &str = "password_hash_web";
/// How long PHP's remember cookie lasts: `SessionGuard::$rememberDuration`, 576000 minutes.
const REMEMBER_FOR: Duration = Duration::from_secs(576_000 * 60);

#[derive(Clone)]
pub struct PhpSessions {
    shift: Laneshift,
    key: Vec<u8>,
    password_hash: Lookup,
    read_only: bool,
}

fn hmac_hex(key: &[u8], data: &[u8]) -> laravel::Result<String> {
    let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(key)?;
    mac.update(data);
    Ok(hex::encode(mac.finalize().into_bytes()))
}

/// Call [`Remember::me`] after a login to set PHP's "remember me" cookie. Needs [`guard`].
#[derive(Clone, Default)]
pub struct Remember(Arc<AtomicBool>);

impl Remember {
    pub fn me(&self) {
        self.0.store(true, Ordering::Relaxed);
    }
}

impl<S: Send + Sync> axum::extract::FromRequestParts<S> for Remember {
    type Rejection = laravel::Error;

    async fn from_request_parts(parts: &mut http::request::Parts, _: &S) -> laravel::Result<Self> {
        parts.extensions.get::<Self>().cloned().ok_or_else(|| laravel::Error::msg("laneshift: add the laneshift_laravel::guard middleware"))
    }
}

/// PHP's "remember me" and password-less logins on the lane. Append `PhpGuard::<User>::default()` to the `web`
/// group and register [`PhpSessions`] as a singleton.
///
/// A visitor PHP's remember cookie names is logged in as `SessionGuard` does it; a logout removes that cookie; a
/// login followed by [`Remember::me`] sets it.
pub struct PhpGuard<U>(PhantomData<fn() -> U>);

impl<U> Default for PhpGuard<U> {
    fn default() -> Self {
        Self(PhantomData)
    }
}

impl<U: Authenticatable> Middleware for PhpGuard<U> {
    async fn handle(&self, request: Request, next: Next) -> laravel::Result<Response> {
        guard::<U>(request, next).await
    }
}

async fn guard<U: Authenticatable>(mut request: Request, next: Next) -> laravel::Result<Response> {
    let Some(session) = request.extensions_mut().get::<LaneSession>().cloned() else { return Ok(next.run(request).await) };
    let sessions = laravel::container::resolve::<PhpSessions>().await?;
    // the request's own `Auth`, which the handler shares; it loads nobody yet
    let mut parts = http::Request::new(()).into_parts().0;
    parts.headers = request.headers().clone();
    parts.extensions = request.extensions_mut().clone();
    let auth = Auth::<U>::from_request_parts(&mut parts, &()).await?;
    let sent = request.cookie(REMEMBER_COOKIE);
    let mut had = session.get::<Value>("_auth.web").is_some() || session.get::<bool>(HELD).is_some();
    if !had
        && let Some(value) = &sent
        && let Some(id) = laneshift::session::recall(&sessions.shift, value).await?
        && let Some(hash) = (sessions.password_hash)(id.clone()).await?.filter(|hash| !hash.is_empty())
    {
        session.regenerate()?;
        let user = id.parse::<i64>().map_or_else(|_| json!(id), |n| json!(n));
        session.put("_auth.web", json!({"id": user, "fingerprint": hmac_hex(&sessions.key, hash.as_bytes())?}));
        had = true;
    }
    // Loaded before the handler runs: afterwards this is who the guard logged in, whatever the session says.
    auth.id().await?;
    let remember = Remember::default();
    request.extensions_mut().insert(remember.clone());

    let response = next.run(request).await;

    let user = auth.id().await?.map(serde_json::to_value).transpose()?.as_ref().and_then(id_string);
    if let Some(id) = &user {
        session.put(LOGGED_IN, hmac_hex(&sessions.key, format!("laneshift-login\0{id}").as_bytes())?);
    }
    if sessions.read_only {
        return Ok(response);
    }
    Ok(match user {
        None if had && sent.is_some() => response.without_cookie(REMEMBER_COOKIE),
        Some(id) if remember.0.load(Ordering::Relaxed) => match laneshift::session::recaller(&sessions.shift, &id).await? {
            Some(value) => response.with_cookie(Cookie::new(REMEMBER_COOKIE, value).max_age(REMEMBER_FOR)),
            None => response,
        },
        _ => response,
    })
}

impl PhpSessions {
    /// `password_hash` returns the `password` column of the user with this id, or `None` for no such user.
    ///
    /// # Errors
    ///
    /// Fails when the PHP app encrypts its sessions (`SESSION_ENCRYPT`), uses a store this adapter cannot read,
    /// or `APP_KEY` is not valid base64.
    pub fn new<F, Fut>(shift: Laneshift, password_hash: F) -> laravel::Result<Self>
    where
        F: Fn(String) -> Fut + Send + Sync + 'static,
        Fut: Future<Output = laravel::Result<Option<String>>> + Send + 'static,
    {
        let config = shift.config();
        if config.session.encrypt {
            return Err(laravel::Error::msg("laneshift: SESSION_ENCRYPT must be off to share sessions with Laravel Rust"));
        }
        if !matches!(config.session.driver.as_str(), "redis" | "database") {
            return Err(laravel::Error::msg("laneshift: only the redis and database session drivers can be shared"));
        }
        // the framework signs password fingerprints with the key's bytes
        let key = match config.app_key.strip_prefix("base64:") {
            Some(b64) => B64.decode(b64)?,
            None => config.app_key.clone().into_bytes(),
        };
        Ok(Self { shift, key, password_hash: Arc::new(move |id| Box::pin(password_hash(id))), read_only: false })
    }

    /// Never write or delete: for a lane marked `read_only_session`.
    #[must_use]
    pub fn read_only(mut self) -> Self {
        self.read_only = true;
        self
    }

    fn mac(&self, body: &[u8]) -> laravel::Result<Hmac<Sha256>> {
        let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(&self.key)?;
        mac.update(b"laneshift-carried\0");
        mac.update(body);
        Ok(mac)
    }

    /// Checks and reads what `read` carried. The lane's own code can write any session key, this one included,
    /// and its bytes end up in PHP's store: so only what `read` signed is taken.
    fn open(&self, sealed: &Value) -> laravel::Result<Value> {
        let changed = || laravel::Error::msg("laneshift: the session key _laneshift was changed; it is reserved");
        let (body, mac) = sealed.as_str().and_then(|s| s.split_once('.')).ok_or_else(changed)?;
        let body = B64.decode(body).map_err(|_| changed())?;
        self.mac(&body)?.verify_slice(&hex::decode(mac).map_err(|_| changed())?).map_err(|_| changed())?;
        Ok(serde_json::from_slice(&body)?)
    }

}

/// Keys that are PHP's or the adapter's. A session write by name never changes them: a route that lets a visitor
/// pick a key must not let them pick who they are. Login and logout go through `_auth`, checked.
/// `_token`, `_flash` and `_previous` are the framework's own here, in the same map.
fn reserved(key: &str) -> bool {
    // password_hash_<guard>, and SessionGuard::getName(): login_<guard>_<sha1>
    key == CARRIED
        || key == LOGGED_IN
        || key == HELD
        || key == "_auth"
        || key.starts_with("password_hash_")
        || (key.starts_with("login_") && key.rsplit('_').next().is_some_and(|hash| hash.len() == 40))
}

/// An id as the framework and the user lookup take it.
fn id_string(id: &Value) -> Option<String> {
    match id {
        Value::String(s) if !s.is_empty() => Some(s.clone()),
        Value::Number(n) => Some(n.to_string()),
        _ => None,
    }
}

/// A list PHP may have left with gaps in its keys, which then reads as a map.
fn list(v: Option<&Php>) -> Value {
    match v {
        Some(Php::Array(a)) => a.iter().map(|(_, v)| v.to_json()).collect(),
        _ => json!([]),
    }
}

impl SessionStore for PhpSessions {
    async fn read(&self, id: &str, _lifetime: Duration) -> laravel::Result<Option<String>> {
        // A store failure must fail the request: answering "no session" would send the browser a new cookie.
        let session = Session::load_by_id(&self.shift, id).await?;
        if !session.exists {
            return Ok(None);
        }
        let mut data = match session.data().to_json() {
            Value::Object(data) => data,
            _ => Map::new(),
        };
        data.retain(|k, _| !["_token", "_auth", CARRIED, LOGGED_IN, HELD, LOGIN_KEY, HASH].contains(&k.as_str()));
        if session.login_refused {
            data.insert(HELD.into(), json!(true));
        }
        if let Some(token) = &session.csrf_token {
            data.insert("_token".into(), json!(token));
        }
        let flash = session.get("_flash");
        data.insert("_flash".into(), json!({"old": list(flash.and_then(|f| f.get("old"))), "new": list(flash.and_then(|f| f.get("new")))}));
        data.remove("errors");
        let bags: Map<String, Value> = SessionState::from_session(&session)
            .errors
            .into_iter()
            .map(|(bag, fields)| (bag, Value::Object(fields.into_iter().map(|(f, m)| (f, json!(m))).collect())))
            .collect();
        if !bags.is_empty() {
            data.insert("errors".into(), Value::Object(bags));
        }
        // `user_id` is None for a guest, including a changed password or a deleted user. A number stays a number.
        let user = session.user_id.as_deref().map(|id| id.parse::<i64>().map_or_else(|_| json!(id), |n| json!(n)));
        if let Some(user) = user
            && let Some(key) = id_string(&user)
            && let Some(hash) = (self.password_hash)(key).await?
        {
            // a user without a password too, whose fingerprint the framework takes over ""
            data.insert("_auth".into(), json!({"web": {"id": user, "fingerprint": hmac_hex(&self.key, hash.as_bytes())?}}));
        }
        let body = json!({"view": data.clone(), "raw": B64.encode(session.raw())}).to_string();
        let sealed = format!("{}.{}", B64.encode(&body), hex::encode(self.mac(body.as_bytes())?.finalize().into_bytes()));
        data.insert(CARRIED.into(), json!(sealed));
        Ok(Some(Value::Object(data).to_string()))
    }

    async fn write(&self, id: &str, payload: String, _: Duration, identity: &Identity, write: Write) -> laravel::Result<()> {
        if self.read_only {
            return Ok(());
        }
        let Value::Object(mut now) = serde_json::from_str(&payload)? else {
            return Err(laravel::Error::msg("laneshift: the session payload is not an object"));
        };
        let mut w = SessionWrite::default();
        w.existing = matches!(write, Write::Existing);
        w.ip = identity.ip_address().map(|ip| ip.to_string());
        w.user_agent = identity.user_agent().map(str::to_string);
        let was = match now.remove(CARRIED) {
            Some(sealed) => {
                let mut carried = self.open(&sealed)?;
                w.base = B64.decode(carried["raw"].as_str().unwrap_or_default())?;
                match carried["view"].take() {
                    Value::Object(view) => view,
                    _ => Map::new(),
                }
            }
            None => {
                w.replace = true; // a new session, or one this request flushed
                Map::new()
            }
        };
        w.remove = was.keys().filter(|k| !reserved(k) && !now.contains_key(*k)).cloned().collect();
        for (k, v) in &now {
            if reserved(k) || was.get(k) == Some(v) {
                continue;
            }
            if k == "errors"
                && let Ok(bags) = serde_json::from_value::<std::collections::BTreeMap<String, std::collections::BTreeMap<String, Vec<String>>>>(v.clone())
            {
                w.errors = Some(bags.into_iter().map(|(bag, fields)| (bag, fields.into_iter().collect())).collect());
                continue;
            }
            w.set.push((k.clone(), v.into()));
        }

        let web = |m: &Map<String, Value>| m.get("_auth").and_then(|a| a.get("web")).cloned();
        let (login, before) = (web(&now), web(&was));
        let mut user = login.as_ref().and_then(|web| web.get("id")).and_then(id_string);
        // `_auth` is a session key like any other to the lane's code. Only the framework's own login can compute
        // the fingerprint, so anything else ends the login instead of naming a user. Users without a password all
        // share one fingerprint: for them the guard middleware must also have seen the framework log this one in.
        let mut hash = String::new();
        if login != before
            && let Some(id) = user.clone()
        {
            let claimed = login.as_ref().and_then(|web| web.get("fingerprint")).and_then(Value::as_str).unwrap_or_default();
            let seen = now.get(LOGGED_IN).and_then(Value::as_str).unwrap_or_default();
            let proof = hmac_hex(&self.key, format!("laneshift-login\0{id}").as_bytes())?;
            match (self.password_hash)(id).await? {
                Some(stored)
                    if bool::from(hmac_hex(&self.key, stored.as_bytes())?.as_bytes().ct_eq(claimed.as_bytes()))
                        && (!stored.is_empty() || bool::from(proof.as_bytes().ct_eq(seen.as_bytes()))) =>
                {
                    hash = stored;
                }
                _ => user = None,
            }
        }
        w.user_id = user.clone();
        // A login the request did not touch is left as PHP stored it: a lane visit must not re-sign a password
        // hash that changed, or log out an id it cannot read.
        if login != before {
            match user {
                Some(user) => {
                    w.set.push((LOGIN_KEY.into(), user.parse().map_or_else(|_| Php::str(&user), Php::Int)));
                    // AuthenticateSession keys this one with APP_KEY as written; login() keeps none without a password
                    if hash.is_empty() {
                        w.remove.push(HASH.to_string());
                    } else {
                        w.set.push((HASH.into(), Php::str(&hmac_hex(self.shift.config().app_key.as_bytes(), hash.as_bytes())?)));
                    }
                }
                None => w.remove.extend([LOGIN_KEY.to_string(), HASH.to_string()]),
            }
        }
        Ok(session_write::write(&self.shift, id, w).await?)
    }

    async fn destroy(&self, id: &str) -> laravel::Result<()> {
        if self.read_only {
            return Ok(());
        }
        Ok(session_write::destroy(&self.shift, id).await?)
    }

    async fn destroy_others(&self, user_id: &Value, except: &str) -> laravel::Result<()> {
        match id_string(user_id) {
            Some(user) if !self.read_only => Ok(session_write::destroy_others(&self.shift, &user, except).await?),
            _ => Ok(()),
        }
    }
}
