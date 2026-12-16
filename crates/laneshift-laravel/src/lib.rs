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
use std::pin::Pin;
use std::time::Duration;

use base64::Engine as _;
use base64::engine::general_purpose::STANDARD as B64;
use hmac::{Hmac, Mac};
use laneshift::inertia::SessionState;
use laneshift::session::{LOGIN_KEY, Session};
use laneshift::session_write::{self, SessionWrite};
use laneshift::{Laneshift, Value as Php};
use laravel::session::{Identity, SessionStore, Write};
use serde_json::{Map, Value, json};
use sha2::Sha256;
use subtle::ConstantTimeEq as _;

type Lookup = Box<dyn Fn(String) -> Pin<Box<dyn Future<Output = laravel::Result<Option<String>>> + Send>> + Send + Sync>;

/// Holds, inside the framework's payload, what `read` presented and the bytes PHP had stored, so that `write` can
/// tell what the request changed. A flushed session loses it.
const CARRIED: &str = "_laneshift";
const HASH: &str = "password_hash_web";

pub struct PhpSessions {
    shift: Laneshift,
    key: Vec<u8>,
    password_hash: Lookup,
    read_only: bool,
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
        Ok(Self { shift, key, password_hash: Box::new(move |id| Box::pin(password_hash(id))), read_only: false })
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

    /// The user's password hash signed with `key`, or `None` for no such user or no password.
    async fn sign(&self, user_id: String, key: &[u8]) -> laravel::Result<Option<String>> {
        let Some(hash) = (self.password_hash)(user_id).await?.filter(|hash| !hash.is_empty()) else { return Ok(None) };
        let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(key)?;
        mac.update(hash.as_bytes());
        Ok(Some(hex::encode(mac.finalize().into_bytes())))
    }
}

/// Keys that are PHP's or the adapter's. A session write by name never changes them: a route that lets a visitor
/// pick a key must not let them pick who they are. Login and logout go through `_auth`, checked.
/// `_token`, `_flash` and `_previous` are the framework's own here, in the same map.
fn reserved(key: &str) -> bool {
    // password_hash_<guard>, and SessionGuard::getName(): login_<guard>_<sha1>
    key == CARRIED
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
        data.retain(|k, _| !["_token", "_auth", CARRIED, LOGIN_KEY, HASH].contains(&k.as_str()));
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
            && let Some(fingerprint) = self.sign(key, &self.key).await?
        {
            data.insert("_auth".into(), json!({"web": {"id": user, "fingerprint": fingerprint}}));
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
        // the fingerprint, so anything else ends the login instead of naming a user.
        if login != before
            && let Some(id) = user.clone()
        {
            let claimed = login.as_ref().and_then(|web| web.get("fingerprint")).and_then(Value::as_str).unwrap_or_default();
            let mine = self.sign(id, &self.key).await?;
            if mine.is_none_or(|mine| !bool::from(mine.as_bytes().ct_eq(claimed.as_bytes()))) {
                user = None;
            }
        }
        w.user_id = user.clone();
        // A login the request did not touch is left as PHP stored it: a lane visit must not re-sign a password
        // hash that changed, or log out an id it cannot read.
        if login != before {
            match user {
                Some(user) => {
                    w.set.push((LOGIN_KEY.into(), user.parse().map_or_else(|_| Php::str(&user), Php::Int)));
                    // AuthenticateSession keys this one with APP_KEY as written
                    if let Some(hash) = self.sign(user, self.shift.config().app_key.as_bytes()).await? {
                        w.set.push((HASH.into(), Php::str(&hash)));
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
