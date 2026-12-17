//! Laravel session sharing: encrypted cookie -> session id -> payload (redis, database, file or cookie store)
//! -> user + CSRF token.
use crate::{php, Error, Laneshift, Result, Value};
use base64::{engine::general_purpose::STANDARD as B64, Engine};
use hmac::{Hmac, Mac};
use http::HeaderMap;
use sha2::Sha256;
use sqlx::Row;
use std::{
    io::Read,
    path::{Path, PathBuf},
    sync::{Arc, Mutex},
    time::{SystemTime, UNIX_EPOCH},
};
use subtle::ConstantTimeEq;

/// `SessionGuard::getName()` of the default `web` guard: `login_web_` + sha1 of the guard class.
pub const LOGIN_KEY: &str = "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d";

#[derive(Debug, Clone)]
pub struct Session {
    pub id: String,
    /// False for guests: no/invalid cookie, or the session is missing/expired in the store.
    pub exists: bool,
    /// The auth identifier as stored in the session: an integer, UUID or ULID.
    pub user_id: Option<String>,
    pub csrf_token: Option<String>,
    pub(crate) data: Value,
    /// `cookie` store only: the data as this request has changed it so far, which the next `Set-Cookie` carries.
    pub(crate) pending: Arc<Mutex<Option<Vec<(Value, Value)>>>>,
    pub(crate) json: bool,
    https: bool,
    raw: Vec<u8>,
    /// The user comes from PHP's remember cookie, not from the session.
    pub via_remember: bool,
    /// The session names a user who exists, but the login no longer counts (a changed password). Laravel ends such
    /// a session; a remember cookie must not get around it.
    pub login_refused: bool,
}

/// `SessionGuard::getRecallerName()` of the default `web` guard.
pub const REMEMBER_COOKIE: &str = "remember_web_59ba36addc2b2f9401580f014c7f58ea4e30989d";

impl Session {
    fn guest() -> Self {
        Self {
            id: String::new(),
            exists: false,
            user_id: None,
            csrf_token: None,
            data: Value::Array(vec![]),
            pending: Default::default(),
            json: false,
            https: false,
            raw: Vec::new(),
            via_remember: false,
            login_refused: false,
        }
    }

    /// The stored payload, PHP `serialize` or JSON; empty when `session.encrypt` is on. What
    /// [`SessionWrite::base`](crate::session_write::SessionWrite) takes.
    pub fn raw(&self) -> &[u8] {
        &self.raw
    }

    pub fn get(&self, key: &str) -> Option<&Value> {
        self.data.get(key)
    }

    /// Everything in the session, as PHP stored it.
    pub fn data(&self) -> &Value {
        &self.data
    }

    /// PHP's remember cookie logs its user in when the session names none, as `SessionGuard::user()` does; nothing
    /// is written. With no stored session such a `Session` has a `user_id` but no id or CSRF token (`exists` false).
    pub async fn load(ls: &Laneshift, headers: &HeaderMap) -> Result<Session> {
        let cfg = ls.config();
        let id = cookie(headers, &cfg.session.cookie).and_then(|raw| ls.encrypter().decrypt_cookie(&cfg.session.cookie, &raw));
        let mut session = match id {
            Some(id) => Self::read(ls, id, headers).await?,
            None => Self::guest(),
        };
        if session.user_id.is_none() && !session.login_refused {
            if let Some(value) = cookie(headers, REMEMBER_COOKIE).and_then(|raw| ls.encrypter().decrypt_cookie(REMEMBER_COOKIE, &raw)) {
                session.user_id = recall(ls, &value).await?;
                session.via_remember = session.user_id.is_some();
            }
        }
        Ok(session)
    }

    /// Reads a session by its raw id (the decrypted cookie value), for hosts that handle the cookie themselves.
    /// The `cookie` store lives in the request, so it needs [`Session::load`].
    pub async fn load_by_id(ls: &Laneshift, id: &str) -> Result<Session> {
        if ls.config().session.driver == "cookie" {
            return Err(Error::Config("the cookie session store cannot be read by id".into()));
        }
        Self::read(ls, id.to_string(), &HeaderMap::new()).await
    }

    async fn read(ls: &Laneshift, id: String, headers: &HeaderMap) -> Result<Session> {
        let cfg = ls.config();
        if !valid_id(&id) {
            return Ok(Self::guest());
        }
        let payload = match cfg.session.driver.as_str() {
            "redis" | "cache" => redis_payload(ls, &id).await?,
            "database" => db_payload(ls, &id).await?,
            "file" => file_payload(ls, &id)?,
            "cookie" => cookie_payload(ls, headers, &id),
            d => return Err(Error::Config(format!("session driver '{d}' not supported (redis, database, file, cookie)"))),
        };
        let Some(raw) = payload else { return Ok(Self::guest()) };
        let Some((data, _, json)) = open(ls, &raw)? else { return Ok(Self::guest()) };
        let mut user_id = match data.get(LOGIN_KEY) {
            Some(Value::Int(i)) => Some(i.to_string()),
            Some(v) => match v.as_str().filter(|s| !s.is_empty()) {
                Some(s) => Some(s.to_string()),
                // a float, bool, "" or array names somebody only if the users table has who PHP would find
                None => match (&cfg.session.users, ls.db()) {
                    (Some(users), Some(_)) => find_user_id(ls, users, v).await,
                    _ => None,
                },
            },
            None => None,
        };
        // SessionGuard::user() looks the id up: a deleted (or soft-deleted) user is a guest
        if let (Some(id), Some(users), Some(_)) = (&user_id, &cfg.session.users, ls.db()) {
            if !user_exists(ls, users, id).await? {
                user_id = None;
            }
        }
        let mut login_refused = false;
        if let Some(id) = &user_id {
            let stored = data.get("password_hash_web").and_then(|v| v.as_str()).unwrap_or("");
            if cfg.session.authenticate_session && !password_current(ls, id, stored).await? {
                user_id = None; // a guest here; the session itself is Laravel's to end
                login_refused = true;
            }
        }
        let csrf_token = data.get("_token").and_then(|v| v.as_str()).map(String::from);
        let https = headers.get("x-forwarded-proto").is_some_and(|v| v.as_bytes() == b"https");
        let raw = if cfg.session.encrypt { Vec::new() } else { unwrap(raw) };
        Ok(Session { id, exists: true, user_id, csrf_token, data, pending: Default::default(), json, https, raw, via_remember: false, login_refused })
    }
}

/// The user's password hash and remember token. `None` for no such (or a soft-deleted) user, or when the export
/// names no remember token column: nobody is remembered then.
async fn remember_row(ls: &Laneshift, user_id: &str) -> Result<Option<(Option<String>, Option<String>)>> {
    let (Some(users), Some(pool)) = (&ls.config().session.users, ls.db()) else { return Ok(None) };
    if users.remember_token.is_empty() {
        return Ok(None);
    }
    let deleted = &users.deleted_at;
    if ![&users.table, &users.id, &users.password, &users.remember_token].iter().all(|n| column(n)) || !deleted.is_empty() && !column(deleted) {
        return Err(Error::Config("bad users table or column name".into()));
    }
    let Some(ph) = id_placeholder(ls, &users.table, &users.id, 1).await? else { return Err(Error::Config("bad users table or column name".into())) };
    let mut sql = format!("SELECT {}, {} FROM {} WHERE {} = {ph}", users.password, users.remember_token, users.table, users.id);
    if !deleted.is_empty() {
        sql += &format!(" AND {deleted} IS NULL");
    }
    let Some(row) = sqlx::query(sqlx::AssertSqlSafe(sql)).bind(user_id.to_string()).fetch_optional(pool).await? else { return Ok(None) };
    Ok(Some((row.try_get(0)?, row.try_get(1)?)))
}

/// PHP's `trim($s) === ""`.
fn php_blank(s: &str) -> bool {
    s.trim_matches([' ', '\t', '\n', '\r', '\0', '\x0b']).is_empty()
}

/// An empty (or "0") token is falsy to PHP.
fn truthy_token(token: Option<String>) -> Option<String> {
    token.filter(|t| !t.is_empty() && t != "0")
}

/// The id of the user a remember cookie logs in, or `None`, as `SessionGuard::userFromRecaller` does. `value` is
/// the decrypted cookie, `id|token|HMAC(password hash)`.
pub async fn recall(ls: &Laneshift, value: &str) -> Result<Option<String>> {
    let mut parts = value.split('|');
    let (Some(id), Some(token), Some(hash)) = (parts.next(), parts.next(), parts.next()) else { return Ok(None) };
    if php_blank(id) || php_blank(token) {
        return Ok(None);
    }
    let Some((password, stored)) = remember_row(ls, id).await? else { return Ok(None) };
    let token_matches = truthy_token(stored).is_some_and(|stored| bool::from(stored.as_bytes().ct_eq(token.as_bytes())));
    // a user without a password is never remembered
    let matches = token_matches && password.is_some_and(|password| password_matches(&ls.config().app_key, &password, hash));
    Ok(matches.then(|| id.to_string()))
}

/// The remember cookie's value for a user who just logged in with "remember me", giving them a remember token if
/// they have none. `None` when Laravel could not remember them: no password, or no such user. Encrypt it as the
/// [`REMEMBER_COOKIE`] cookie, and only call this for a checked login.
pub async fn recaller(ls: &Laneshift, user_id: &str) -> Result<Option<String>> {
    let Some((Some(password), token)) = remember_row(ls, user_id).await? else { return Ok(None) };
    if password.is_empty() {
        return Ok(None);
    }
    let token = match truthy_token(token) {
        Some(token) => token,
        None => {
            let token = hex::encode(rand::random::<[u8; 30]>());
            if let (Some(users), Some(pool)) = (&ls.config().session.users, ls.db()) {
                let Some(ph) = id_placeholder(ls, &users.table, &users.id, 2).await? else { return Ok(None) };
                let sql = format!("UPDATE {} SET {} = {} WHERE {} = {ph}", users.table, users.remember_token, ls.ph(1), users.id);
                sqlx::query(sqlx::AssertSqlSafe(sql)).bind(token.clone()).bind(user_id.to_string()).execute(pool).await?;
            }
            token
        }
    };
    let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(ls.config().app_key.as_bytes()).expect("hmac takes any key length");
    mac.update(password.as_bytes());
    Ok(Some(format!("{user_id}|{token}|{}", hex::encode(mac.finalize().into_bytes()))))
}

fn column(n: &str) -> bool {
    !n.is_empty() && n.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'.')
}

/// Placeholder `n` for a user id compared with `table.column`. Ids are bound as text; SQLite and MySQL convert, and
/// Postgres is told the column's type (integer, uuid, ...). `None` when there is no such column.
pub(crate) async fn id_placeholder(ls: &Laneshift, table: &str, column: &str, n: usize) -> Result<Option<String>> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    Ok(crate::validation::column_type(pool, ls.is_postgres(), table, column).await.map(|ty| if ty.is_empty() { ls.ph(n) } else { format!("CAST({} AS {ty})", ls.ph(n)) }))
}

async fn user_exists(ls: &Laneshift, users: &crate::config::UsersTable, id: &str) -> Result<bool> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let deleted = &users.deleted_at;
    if !column(&users.table) || !column(&users.id) || !deleted.is_empty() && !column(deleted) {
        return Err(Error::Config("bad users table or column name".into()));
    }
    let Some(ph) = id_placeholder(ls, &users.table, &users.id, 1).await? else { return Err(Error::Config("bad users table or column name".into())) };
    let mut sql = format!("SELECT 1 FROM {} WHERE {} = {ph}", users.table, users.id);
    if !deleted.is_empty() {
        sql += &format!(" AND {deleted} IS NULL");
    }
    Ok(sqlx::query(sqlx::AssertSqlSafe(sql)).bind(id.to_string()).fetch_optional(pool).await?.is_some())
}

/// What `retrieveById` binds for a session value that is not an int or a string: `where()` takes the head of a
/// flattened array, PDO binds a bool as an int and a float as its string. `None` matches nobody.
fn id_binding(v: &Value) -> Option<String> {
    fn head(v: &Value) -> Option<&Value> {
        match v {
            Value::Array(a) => a.iter().find_map(|(_, v)| match v {
                Value::Array(inner) if inner.is_empty() => None,
                v => head(v),
            }),
            v => Some(v),
        }
    }
    let v = match v {
        Value::Array(_) => head(v).unwrap_or(&Value::Bool(false)), // head([]) is false
        v => v,
    };
    match v {
        Value::Bool(b) => Some(u8::from(*b).to_string()),
        Value::Int(i) => Some(i.to_string()),
        Value::Float(f) => Some(php::float_string(*f)),
        Value::Str(_) => v.as_str().map(String::from),
        _ => None,
    }
}

/// The id of the user PHP would load for such a value, read from its row. A database that refuses the value
/// (Postgres) or has no such row makes a guest.
async fn find_user_id(ls: &Laneshift, users: &crate::config::UsersTable, value: &Value) -> Option<String> {
    let binding = id_binding(value)?;
    let deleted = &users.deleted_at;
    if !column(&users.table) || !column(&users.id) || !deleted.is_empty() && !column(deleted) {
        return None;
    }
    let ph = id_placeholder(ls, &users.table, &users.id, 1).await.ok()??;
    let mut sql = format!("SELECT {} FROM {} WHERE {} = {ph}", users.id, users.table, users.id);
    if !deleted.is_empty() {
        sql += &format!(" AND {deleted} IS NULL");
    }
    let row = sqlx::query(sqlx::AssertSqlSafe(sql)).bind(binding).fetch_optional(ls.db()?).await.ok()??;
    row.try_get::<i64, _>(0).map(|i| i.to_string()).or_else(|_| row.try_get::<String, _>(0)).ok()
}

/// `AuthenticateSession`'s check against the stored password, made read-only.
async fn password_current(ls: &Laneshift, user_id: &str, stored: &str) -> Result<bool> {
    let Some(hash) = stored_password(ls, user_id).await? else { return Ok(false) };
    Ok(if hash.is_empty() {
        stored.is_empty() // no password: Laravel skips the check, and login() stored no hash
    } else {
        password_matches(&ls.config().app_key, &hash, stored)
    })
}

/// The user's password hash (`""` for none). `None` when there is no such user, or the export could not describe
/// where users are.
async fn stored_password(ls: &Laneshift, user_id: &str) -> Result<Option<String>> {
    let Some(users) = &ls.config().session.users else { return Ok(None) };
    let pool = ls.db().ok_or_else(|| Error::Config("this app uses AuthenticateSession: checking password_hash_web needs database.url (or DATABASE_URL)".into()))?;
    if ![&users.table, &users.id, &users.password].iter().all(|n| column(n)) {
        return Err(Error::Config("bad users table or column name".into()));
    }
    let Some(ph) = id_placeholder(ls, &users.table, &users.id, 1).await? else { return Err(Error::Config("bad users table or column name".into())) };
    let sql = format!("SELECT {} FROM {} WHERE {} = {ph}", users.password, users.table, users.id);
    let Some(row) = sqlx::query(sqlx::AssertSqlSafe(sql)).bind(user_id.to_string()).fetch_optional(pool).await? else { return Ok(None) };
    Ok(Some(row.try_get::<Option<String>, _>(0)?.unwrap_or_default()))
}

/// What the session cookie is worth on an API request.
pub(crate) enum SanctumCookie {
    Counts,
    /// Not from a stateful frontend: PHP starts no session, so the cookie logs nobody in.
    Ignored,
    /// The password has changed: the request ends here.
    Stale,
}

/// `EnsureFrontendRequestsAreStateful`, then Sanctum's `AuthenticateSession` where it is on: only a session that
/// holds a password hash can fail that (a user without a password is compared as the empty string, as PHP does).
pub(crate) async fn sanctum_cookie(ls: &Laneshift, headers: &HeaderMap, session: &Session) -> Result<SanctumCookie> {
    let cfg = &ls.config().session;
    let Some(user_id) = &session.user_id else { return Ok(SanctumCookie::Counts) };
    if cfg.sanctum_stateful.as_ref().is_some_and(|list| !from_stateful_frontend(list, headers)) {
        return Ok(SanctumCookie::Ignored);
    }
    if !cfg.sanctum_authenticate_session {
        return Ok(SanctumCookie::Counts);
    }
    let stored = match session.data.get("password_hash_web") {
        None | Some(Value::Null) => return Ok(SanctumCookie::Counts),
        Some(v) => v.as_str().unwrap_or(""),
    };
    let current = stored_password(ls, user_id).await?.is_some_and(|hash| password_matches(&ls.config().app_key, &hash, stored));
    Ok(if current { SanctumCookie::Counts } else { SanctumCookie::Stale })
}

/// `EnsureFrontendRequestsAreStateful::fromFrontend` over the exported list.
fn from_stateful_frontend(stateful: &[String], headers: &HeaderMap) -> bool {
    let header = |n| headers.get(n).and_then(|v: &http::HeaderValue| v.to_str().ok()).filter(|v| !v.is_empty() && *v != "0");
    let Some(domain) = header(http::header::REFERER).or_else(|| header(http::header::ORIGIN)) else { return false };
    let mut domain = domain.replacen("https://", "", 1).replacen("http://", "", 1);
    if !domain.ends_with('/') {
        domain.push('/');
    }
    stateful.iter().any(|uri| {
        let uri = if uri == "__SANCTUM_CURRENT_REQUEST_HOST__" { header(http::header::HOST).unwrap_or("") } else { uri };
        !uri.is_empty() && crate::maintenance::str_is(format!("{}/*", uri.trim()).as_bytes(), domain.as_bytes())
    })
}

/// `AuthenticateSession::validatePasswordHash`: the HMAC of the password hash keyed with `app.key` as written
/// (`base64:` and all), or, from older Laravel, the hash itself.
pub fn password_matches(app_key: &str, password_hash: &str, stored: &str) -> bool {
    let mut mac = <Hmac<Sha256> as Mac>::new_from_slice(app_key.as_bytes()).expect("hmac takes any key length");
    mac.update(password_hash.as_bytes());
    let expected = hex::encode(mac.finalize().into_bytes());
    bool::from(expected.as_bytes().ct_eq(stored.as_bytes()) | password_hash.as_bytes().ct_eq(stored.as_bytes()))
}

/// A session body is PHP `serialize` or, with `'serialization' => 'json'` (a fresh Laravel 13 app), JSON.
/// Laravel's cache-backed stores serialize that string a second time. Returns `(data, wrapped, json)`, so a
/// writer can put it back the way it came.
pub(crate) fn decode_payload(raw: &[u8]) -> Result<(Value, bool, bool)> {
    let json = |b: &[u8]| -> Result<Value> { Ok(json_decoded((&serde_json::from_slice::<serde_json::Value>(b)?).into())) };
    // no PHP serialized value starts with `{`
    if raw.starts_with(b"{") {
        return Ok((json(raw)?, false, true));
    }
    Ok(match php::unserialize(raw)? {
        Value::Str(inner) if inner.starts_with(b"{") => (json(&inner)?, true, true),
        Value::Str(inner) => (php::unserialize(&inner)?, true, false),
        v => (v, false, false),
    })
}

/// PHP's `json_decode` reads `-0` (how it writes the float -0.0) as the int 0; serde_json keeps a float.
fn json_decoded(v: Value) -> Value {
    match v {
        Value::Float(f) if f == 0.0 && f.is_sign_negative() => Value::Int(0),
        Value::Array(a) => Value::Array(a.into_iter().map(|(k, v)| (k, json_decoded(v))).collect()),
        v => v,
    }
}

/// Stored bytes -> `(data, wrapped, json)`, decrypting first when `session.encrypt` is on. `None` when an
/// encrypted payload does not decrypt, which Laravel reads as an empty session.
pub(crate) fn open(ls: &Laneshift, raw: &[u8]) -> Result<Option<(Value, bool, bool)>> {
    if !ls.config().session.encrypt {
        return decode_payload(raw).map(Some);
    }
    let (body, wrapped) = match php::unserialize(raw) {
        Ok(Value::Str(s)) => (s, true),
        _ => (raw.to_vec(), false),
    };
    let Some(plain) = std::str::from_utf8(&body).ok().and_then(|b| ls.encrypter().decrypt(b).ok()) else { return Ok(None) };
    let Value::Str(plain) = php::unserialize(&plain)? else { return Ok(None) };
    let (data, _, json) = decode_payload(&plain)?;
    Ok(Some((data, wrapped, json)))
}

/// Takes off the cache store's second `serialize`, when there is one.
pub(crate) fn unwrap(raw: Vec<u8>) -> Vec<u8> {
    match php::unserialize(&raw) {
        Ok(Value::Str(inner)) => inner,
        _ => raw,
    }
}

pub(crate) async fn redis_payload(ls: &Laneshift, id: &str) -> Result<Option<Vec<u8>>> {
    let mut c = ls.session_redis()?;
    Ok(redis::cmd("GET").arg(ls.config().cache_key(id)).query_async(&mut c).await?)
}

pub(crate) async fn db_payload(ls: &Laneshift, id: &str) -> Result<Option<Vec<u8>>> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let table = &ls.config().session.table;
    if !table.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
        return Err(Error::Config("bad session table name".into()));
    }
    let sql = format!("SELECT payload, last_activity FROM {table} WHERE id = {}", ls.ph(1));
    let Some(row) = sqlx::query(sqlx::AssertSqlSafe(sql.clone())).bind(id.to_string()).fetch_optional(pool).await? else { return Ok(None) };
    let last: i64 = row.try_get::<i64, _>(1).or_else(|_| row.try_get::<i32, _>(1).map(i64::from))?;
    if last < now() - ls.config().session.lifetime * 60 {
        return Ok(None);
    }
    let payload: String = row.try_get(0)?;
    Ok(Some(B64.decode(payload.trim()).map_err(|e| Error::Php(format!("session payload base64: {e}")))?))
}

fn now() -> i64 {
    chrono::Utc::now().timestamp()
}

fn unix(t: std::io::Result<SystemTime>) -> i64 {
    t.ok().and_then(|t| t.duration_since(UNIX_EPOCH).ok()).map_or(0, |d| d.as_secs() as i64)
}

/// `Store::isValidId`: 40 ASCII alphanumerics.
fn valid_id(id: &str) -> bool {
    id.len() == 40 && id.bytes().all(|b| b.is_ascii_alphanumeric())
}

/// `<session.files>/<id>`, only for a well-formed id, so it cannot leave the directory.
pub(crate) fn file_path(ls: &Laneshift, id: &str) -> Result<PathBuf> {
    if !valid_id(id) {
        return Err(Error::Config("not a session id".into()));
    }
    Ok(Path::new(&ls.config().session.files).join(id))
}

/// The body of a session file that has not expired (`FileSessionHandler::read`: mtime within the lifetime).
/// The caller holds the lock.
pub(crate) fn read_fresh(f: &mut std::fs::File, lifetime: i64) -> Result<Option<Vec<u8>>> {
    if unix(f.metadata()?.modified()) < now() - lifetime * 60 {
        return Ok(None);
    }
    let mut body = Vec::new();
    f.read_to_end(&mut body)?;
    Ok((!body.is_empty()).then_some(body))
}

// ponytail: blocking file IO on the async thread; session files are tiny. spawn_blocking if a slow network
// filesystem ever shows up in traces.
fn file_payload(ls: &Laneshift, id: &str) -> Result<Option<Vec<u8>>> {
    let s = &ls.config().session;
    sweep(ls);
    match std::fs::File::open(file_path(ls, id)?) {
        Ok(mut f) => {
            f.lock_shared()?; // PHP writes under LOCK_EX, truncating first
            read_fresh(&mut f, s.lifetime)
        }
        Err(e) if e.kind() == std::io::ErrorKind::NotFound && Path::new(&s.files).is_dir() => Ok(None),
        Err(e) => Err(Error::Config(format!("session file in '{}': {e} (file sessions need the filesystem PHP writes to)", s.files))),
    }
}

/// Laravel's garbage collection lottery, so expired files still go when most traffic is on lanes. Only names
/// shaped like a session id are touched.
fn sweep(ls: &Laneshift) {
    let s = &ls.config().session;
    let [hits, total] = s.lottery[..] else { return };
    if total == 0 || rand::Rng::gen_range(&mut rand::thread_rng(), 1..=total) > hits {
        return;
    }
    let (dir, cutoff) = (s.files.clone(), now() - s.lifetime * 60);
    tokio::task::spawn_blocking(move || {
        for e in std::fs::read_dir(dir).into_iter().flatten().flatten() {
            let name = e.file_name();
            let session = name.len() == 40 && name.to_str().is_some_and(|n| n.bytes().all(|b| b.is_ascii_alphanumeric()));
            if session && e.metadata().is_ok_and(|m| m.is_file() && unix(m.modified()) <= cutoff) {
                let _ = std::fs::remove_file(e.path());
            }
        }
    });
}

/// `CookieSessionHandler`: a second cookie named after the session id holds `{"data": payload, "expires": unix}`.
fn cookie_payload(ls: &Laneshift, headers: &HeaderMap, id: &str) -> Option<Vec<u8>> {
    let json = ls.encrypter().decrypt_cookie(id, &cookie(headers, id)?)?;
    let v: serde_json::Value = serde_json::from_str(&json).ok()?;
    if now() > v["expires"].as_i64()? {
        return None;
    }
    v["data"].as_str().filter(|d| !d.is_empty()).map(|d| d.as_bytes().to_vec())
}

/// The `Set-Cookie` for a `cookie` store session holding `payload`, with the attributes Laravel's cookie jar uses.
pub(crate) fn session_set_cookie(ls: &Laneshift, session: &Session, payload: Vec<u8>) -> Result<String> {
    let s = &ls.config().session;
    let data = String::from_utf8(payload).map_err(|_| Error::Php("cookie session payload is not UTF-8".into()))?;
    let json = serde_json::to_string(&serde_json::json!({"data": data, "expires": now() + s.lifetime * 60}))?;
    let value = ls.encrypter().encrypt_cookie(&session.id, &json)?;
    let value = percent_encoding::utf8_percent_encode(&value, percent_encoding::NON_ALPHANUMERIC);
    let mut c = format!("{}={value}", session.id);
    if !s.expire_on_close {
        c += &format!("; Max-Age={}", s.lifetime * 60);
    }
    c += &format!("; Path={}", if s.path.is_empty() { "/" } else { &s.path });
    if let Some(d) = s.domain.as_deref().filter(|d| !d.is_empty()) {
        c += &format!("; Domain={d}");
    }
    if s.secure.unwrap_or(session.https) {
        c += "; Secure";
    }
    c += "; HttpOnly";
    if let Some(v) = s.same_site.as_deref().filter(|v| !v.is_empty()) {
        c += &format!("; SameSite={v}");
    }
    Ok(c)
}

fn cookie(headers: &HeaderMap, name: &str) -> Option<String> {
    headers
        .get_all(http::header::COOKIE)
        .iter()
        .filter_map(|h| h.to_str().ok())
        .flat_map(|h| h.split(';'))
        .find_map(|p| p.trim().split_once('=').filter(|(k, _)| *k == name).map(|(_, v)| v.to_string()))
}

/// Laravel's `VerifyCsrfToken` token check: `_token` field, `X-CSRF-TOKEN`, or encrypted `X-XSRF-TOKEN`.
/// Method/except-list logic stays with the caller; this only answers "does the token match the session".
pub fn verify_csrf(ls: &Laneshift, headers: &HeaderMap, form_token: Option<&str>, session: &Session) -> bool {
    // PreventRequestForgery::hasValidOrigin, when the export says the app runs it
    if let Some(o) = &ls.config().session.origin_check {
        match headers.get("sec-fetch-site").map(|v| v.as_bytes()) {
            Some(b"same-origin") => return true,
            Some(b"same-site") if o.allow_same_site => return true,
            _ if o.origin_only => return false,
            _ => {}
        }
    }
    let Some(expected) = session.csrf_token.as_deref().filter(|t| session.exists && !t.is_empty()) else { return false };
    let given = form_token
        .map(String::from)
        .or_else(|| headers.get("x-csrf-token").and_then(|h| h.to_str().ok()).map(String::from))
        .or_else(|| {
            let h = headers.get("x-xsrf-token")?.to_str().ok()?;
            ls.encrypter().decrypt_cookie("XSRF-TOKEN", h)
        });
    given.is_some_and(|g| bool::from(g.as_bytes().ct_eq(expected.as_bytes())))
}
