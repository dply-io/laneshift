//! Writing PHP's sessions (redis and database stores), for a lane that logs users in and out.
use crate::inertia::session::{plain, view_error_bag, ErrorBags};
use crate::{php, Error, Laneshift, Result, Value};
use base64::{engine::general_purpose::STANDARD as B64, Engine};

/// One request's changes to a stored session. Only the named keys change; every other value is copied byte for
/// byte from what PHP stored, so objects and number types survive.
///
/// This writes whatever it is given, PHP's login key included: the key names must come from your code, never from
/// a request.
#[derive(Debug, Default)]
#[non_exhaustive]
pub struct SessionWrite {
    /// The session was found when the request started. Such a session is never created again: if PHP destroyed
    /// it meanwhile (logout, expiry), the write does nothing.
    pub existing: bool,
    /// The payload a new session starts from ([`Session::raw`](crate::Session::raw) of the id it replaces).
    pub base: Vec<u8>,
    /// Top-level keys to store.
    pub set: Vec<(String, Value)>,
    /// Top-level keys to delete.
    pub remove: Vec<String>,
    /// Validation errors, stored as Laravel does for the serialization in use.
    pub errors: Option<ErrorBags>,
    /// Drop everything stored before applying `set`: the session was flushed.
    pub replace: bool,
    /// The columns of the database store.
    pub user_id: Option<String>,
    pub ip: Option<String>,
    pub user_agent: Option<String>,
}

enum Store {
    Redis(redis::aio::ConnectionManager),
    Database(sqlx::AnyPool, String),
}

fn store(ls: &Laneshift, id: &str) -> Result<Store> {
    let s = &ls.config().session;
    if s.encrypt {
        return Err(Error::Config("writing encrypted sessions is not supported".into()));
    }
    if !valid(id) {
        return Err(Error::Config("not a session id".into()));
    }
    match s.driver.as_str() {
        "redis" | "cache" => Ok(Store::Redis(ls.session_redis()?)),
        "database" => {
            if !s.table.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
                return Err(Error::Config("bad session table name".into()));
            }
            let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
            Ok(Store::Database(pool.clone(), s.table.clone()))
        }
        d => Err(Error::Config(format!("cannot write sessions with the '{d}' driver"))),
    }
}

fn valid(id: &str) -> bool {
    id.len() == 40 && id.bytes().all(|b| b.is_ascii_alphanumeric())
}

/// Stores one request's changes to the session `id` and extends its lifetime.
pub async fn write(ls: &Laneshift, id: &str, w: SessionWrite) -> Result<()> {
    let mut store = store(ls, id)?;
    let ttl = ls.config().session.lifetime * 60;
    let now = chrono::Utc::now().timestamp();
    let changes = !w.set.is_empty() || !w.remove.is_empty() || w.errors.is_some() || w.replace;
    if w.existing && !changes {
        // nothing to change, so nothing to overwrite
        match &mut store {
            Store::Redis(c) => {
                let _: i64 = redis::cmd("EXPIRE").arg(ls.config().cache_key(id)).arg(ttl).query_async(c).await?;
            }
            Store::Database(pool, table) => {
                let sql = format!("UPDATE {table} SET last_activity = {} WHERE id = {}", ls.ph(1), ls.ph(2));
                sqlx::query(sqlx::AssertSqlSafe(sql)).bind(now).bind(id.to_string()).execute(&*pool).await?;
            }
        }
        return Ok(());
    }

    let base = if !w.existing {
        w.base.clone()
    } else {
        match current(ls, &mut store, id).await? {
            Some(raw) => raw,
            None => return Ok(()), // destroyed or expired since the request read it
        }
    };
    let payload = splice(ls, if w.replace { &[] } else { &base }, &w)?;
    match &mut store {
        Store::Redis(c) => {
            // The cache store serializes the session string a second time. XX: a logout since the read wins.
            let _: Option<String> = redis::cmd("SET")
                .arg(ls.config().cache_key(id))
                .arg(php::serialize(&Value::Str(payload)))
                .arg(if w.existing { "XX" } else { "NX" })
                .arg("EX")
                .arg(ttl)
                .query_async(c)
                .await?;
        }
        Store::Database(pool, table) => {
            let p = |n| ls.ph(n);
            // UPDATE never recreates a destroyed session
            let sql = if w.existing {
                format!("UPDATE {table} SET payload = {}, last_activity = {}, user_id = {}, ip_address = {}, user_agent = {} WHERE id = {}", p(1), p(2), p(3), p(4), p(5), p(6))
            } else {
                format!("INSERT INTO {table} (payload, last_activity, user_id, ip_address, user_agent, id) VALUES ({}, {}, {}, {}, {}, {})", p(1), p(2), p(3), p(4), p(5), p(6))
            };
            let q = sqlx::query(sqlx::AssertSqlSafe(sql)).bind(B64.encode(payload)).bind(now);
            let q = match w.user_id.as_deref().map(str::parse::<i64>) {
                Some(Ok(n)) => q.bind(Some(n)),
                Some(Err(_)) => q.bind(w.user_id.clone()),
                None => q.bind(None::<i64>),
            };
            q.bind(w.ip).bind(w.user_agent).bind(id.to_string()).execute(&*pool).await?;
        }
    }
    Ok(())
}

/// Deletes the session, as PHP's logout and id regeneration do.
pub async fn destroy(ls: &Laneshift, id: &str) -> Result<()> {
    if !valid(id) {
        return Ok(());
    }
    match store(ls, id)? {
        Store::Redis(mut c) => {
            let _: i64 = redis::cmd("DEL").arg(ls.config().cache_key(id)).query_async(&mut c).await?;
        }
        Store::Database(pool, table) => {
            let sql = format!("DELETE FROM {table} WHERE id = {}", ls.ph(1));
            sqlx::query(sqlx::AssertSqlSafe(sql)).bind(id.to_string()).execute(&pool).await?;
        }
    }
    Ok(())
}

/// Deletes the user's other sessions. Only the database store can find them; with redis,
/// `AuthenticateSession`'s password check is what ends them.
pub async fn destroy_others(ls: &Laneshift, user_id: &str, keep: &str) -> Result<()> {
    if let Store::Database(pool, table) = store(ls, keep)? {
        let sql = format!("DELETE FROM {table} WHERE user_id = {} AND id <> {}", ls.ph(1), ls.ph(2));
        let q = sqlx::query(sqlx::AssertSqlSafe(sql));
        let q = match user_id.parse::<i64>() {
            Ok(n) => q.bind(n),
            Err(_) => q.bind(user_id.to_string()),
        };
        q.bind(keep.to_string()).execute(&pool).await?;
    }
    Ok(())
}

/// The stored payload, unwrapped; `None` when there is no live session.
async fn current(ls: &Laneshift, store: &mut Store, id: &str) -> Result<Option<Vec<u8>>> {
    Ok(match store {
        Store::Redis(_) => crate::session::redis_payload(ls, id).await?.map(crate::session::unwrap),
        Store::Database(..) => crate::session::db_payload(ls, id).await?,
    })
}

/// Applies the changes to a serialized session, leaving every other value's bytes alone.
fn splice(ls: &Laneshift, base: &[u8], w: &SessionWrite) -> Result<Vec<u8>> {
    let json = match base.first() {
        Some(b) => *b == b'{',
        None => ls.config().session.serialization == "json",
    };
    let mut set = w.set.clone();
    if let Some(errors) = &w.errors {
        set.push(("errors".into(), view_error_bag(errors)));
    }
    let gone = |k: &str| w.remove.iter().any(|r| r == k) || set.iter().any(|(s, _)| s == k);

    if json {
        let mut data: serde_json::Map<String, serde_json::Value> = if base.is_empty() { Default::default() } else { serde_json::from_slice(base)? };
        data.retain(|k, _| !gone(k));
        for (k, v) in &set {
            data.insert(k.clone(), plain(v).to_json());
        }
        return Ok(serde_json::to_vec(&data)?);
    }

    let mut out = Vec::new();
    let mut n = 0;
    if !base.is_empty() {
        for (key, raw) in php::entries(base)? {
            let name = match &key {
                Value::Int(i) => i.to_string(),
                k => k.as_str().unwrap_or_default().to_string(),
            };
            if !gone(&name) {
                out.extend(php::serialize(&key));
                out.extend_from_slice(raw);
                n += 1;
            }
        }
    }
    for (k, v) in &set {
        // PHP reads a decimal integer key as an int
        let key = k.parse::<i64>().ok().filter(|i| i.to_string() == *k).map_or_else(|| Value::str(k), Value::Int);
        out.extend(php::serialize(&key));
        out.extend(php::serialize(v));
        n += 1;
    }
    let mut payload = format!("a:{n}:{{").into_bytes();
    payload.extend(out);
    payload.push(b'}');
    Ok(payload)
}
