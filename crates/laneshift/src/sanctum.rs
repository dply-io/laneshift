//! Laravel Sanctum personal access tokens, checked the way `Laravel\Sanctum\Guard` does:
//! `Authorization: Bearer <id>|<plain>` -> row `id` in `personal_access_tokens` -> `hash_equals(token, sha256(plain))`,
//! then `expires_at` / `sanctum.expiration`. A session user (cookie) wins over a bearer token, as in Sanctum.
//! A token only yields a user id when its `tokenable_type` is `sanctum.user_model`, and that user row must exist (as
//! Sanctum requires) and not be soft-deleted. Not checked: other tokenable models' rows.
//! Owner ids are strings (integer, UUID or ULID), as `Session.user_id` is.
//! Timestamps are written and compared as `app.timezone` wall clock (from the export; UTC if absent).
use crate::{session::{id_placeholder, SanctumCookie}, Error, Laneshift, Result, Session};
use http::{HeaderMap, Method};
use sha2::{Digest, Sha256};
use sqlx::Row;
use subtle::ConstantTimeEq;

#[derive(Debug, Clone)]
pub struct AccessToken {
    pub id: i64,
    pub tokenable_type: String,
    pub tokenable_id: String,
    /// `Some(tokenable_id)` only when the token belongs to the configured user model (`sanctum.user_model`);
    /// tokens issued to any other model never count as a user, so ids of different models can't be confused.
    pub user_id: Option<String>,
    pub name: String,
    pub abilities: Vec<String>,
}

impl AccessToken {
    /// `PersonalAccessToken::can`: `*` or an exact match.
    pub fn can(&self, ability: &str) -> bool {
        self.abilities.iter().any(|a| a == "*" || a == ability)
    }
}

/// Who a request is, per Sanctum's guard order.
#[derive(Debug, Clone)]
pub enum Auth {
    /// Logged in through the session cookie (Sanctum gives these a `TransientToken` that can do anything).
    Session(Session),
    Token(AccessToken),
    Guest,
}

impl Auth {
    pub fn user_id(&self) -> Option<String> {
        match self {
            Auth::Session(s) => s.user_id.clone(),
            Auth::Token(t) => t.user_id.clone(),
            Auth::Guest => None,
        }
    }
    /// Session users can do everything; tokens only what they were issued.
    pub fn can(&self, ability: &str) -> bool {
        match self {
            Auth::Session(_) => true,
            Auth::Token(t) => t.can(ability),
            Auth::Guest => false,
        }
    }
}

/// `Request::bearerToken()`: last case-insensitive `Bearer ` in the header, cut at the first comma.
pub fn bearer_token(headers: &HeaderMap) -> Option<String> {
    let h = headers.get(http::header::AUTHORIZATION)?.to_str().ok()?;
    let pos = h.to_ascii_lowercase().rfind("bearer ")?;
    let rest = &h[pos + 7..];
    Some(rest.split(',').next().unwrap_or("").to_string())
}

/// Plain text token = what `createToken()->plainTextToken` returns: `<id>|<token>`.
pub fn hash_token(plain: &str) -> String {
    hex::encode(Sha256::digest(plain.as_bytes()))
}

fn ts(ls: &Laneshift, n: usize) -> String {
    if ls.is_postgres() { format!("{}::timestamp", ls.ph(n)) } else { ls.ph(n) }
}

/// `t` as Laravel writes it: wall clock in `app.timezone`.
fn stamp(ls: &Laneshift, t: chrono::DateTime<chrono::Utc>) -> Result<String> {
    let name = ls.config().app.timezone.as_str();
    let tz: chrono_tz::Tz = if name.is_empty() { chrono_tz::UTC } else { name.parse().map_err(|_| Error::Config(format!("unknown app.timezone {name}")))? };
    Ok(t.with_timezone(&tz).format("%Y-%m-%d %H:%M:%S").to_string())
}

/// Validate a bearer token against the database. `Ok(None)` for anything Sanctum would reject.
pub async fn find_token(ls: &Laneshift, bearer: &str) -> Result<Option<AccessToken>> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let cfg = &ls.config().sanctum;
    if !cfg.table.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
        return Err(Error::Config("bad sanctum table name".into()));
    }
    let now = stamp(ls, chrono::Utc::now())?;
    let aged = match cfg.expiration {
        Some(m) if m > 0 => stamp(ls, chrono::Utc::now() - chrono::Duration::minutes(m))?,
        _ => "1000-01-01 00:00:00".into(), // before any real created_at: never aged out
    };
    // Expiry is evaluated by the database so no driver-specific timestamp decoding is needed.
    // The `Any` driver cannot decode a Postgres uuid column, so there the owner id is read as text.
    let owner = if ls.is_postgres() { "tokenable_id::text" } else { "tokenable_id" };
    let select = format!(
        "SELECT id, tokenable_type, {owner}, name, token, abilities, \
         CASE WHEN expires_at IS NOT NULL AND expires_at <= {} THEN 1 ELSE 0 END, \
         CASE WHEN created_at IS NOT NULL AND created_at <= {} THEN 1 ELSE 0 END FROM {}",
        ts(ls, 1), ts(ls, 2), cfg.table
    );
    let (row, plain) = match bearer.split_once('|') {
        Some((id, plain)) => {
            if id.is_empty() || !id.bytes().all(|b| b.is_ascii_digit()) || plain.is_empty() {
                return Ok(None);
            }
            let Ok(id) = id.parse::<i64>() else { return Ok(None) };
            let q = format!("{select} WHERE id = {}", ls.ph(3));
            (sqlx::query(sqlx::AssertSqlSafe(q.clone())).bind(now.clone()).bind(aged).bind(id).fetch_optional(pool).await?, plain)
        }
        None if bearer.is_empty() => return Ok(None),
        None => {
            let q = format!("{select} WHERE token = {}", ls.ph(3));
            (sqlx::query(sqlx::AssertSqlSafe(q.clone())).bind(now.clone()).bind(aged).bind(hash_token(bearer)).fetch_optional(pool).await?, bearer)
        }
    };
    let Some(row) = row else { return Ok(None) };
    let stored: String = row.try_get(4)?;
    if !bool::from(stored.as_bytes().ct_eq(hash_token(plain).as_bytes())) {
        return Ok(None);
    }
    let flag = |i| row.try_get::<i64, _>(i).or_else(|_| row.try_get::<i32, _>(i).map(i64::from));
    if flag(6)? == 1 || flag(7)? == 1 {
        return Ok(None);
    }
    let id = row.try_get::<i64, _>(0).or_else(|_| row.try_get::<i32, _>(0).map(i64::from))?;
    let abilities: Vec<String> =
        row.try_get::<Option<String>, _>(5)?.and_then(|s| serde_json::from_str(&s).ok()).unwrap_or_default();
    let tokenable_type: String = row.try_get(1)?;
    let tokenable_id = row
        .try_get::<String, _>(2)
        .or_else(|_| row.try_get::<i64, _>(2).map(|i| i.to_string()))
        .or_else(|_| row.try_get::<i32, _>(2).map(|i| i.to_string()))?;
    let mut user_id = None;
    if tokenable_type == cfg.user_model {
        if !cfg.users_table.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
            return Err(Error::Config("bad users table name".into()));
        }
        if !user_live(ls, &cfg.users_table, &tokenable_id).await? {
            return Ok(None); // Sanctum: a token whose tokenable is gone (or soft-deleted) is invalid
        }
        user_id = Some(tokenable_id.clone());
    }
    let token = AccessToken { id, tokenable_type, tokenable_id, user_id, name: row.try_get(3)?, abilities };
    if cfg.track_last_used_at {
        // `forceFill(['last_used_at' => now()])->save()` bumps updated_at too
        let q = format!("UPDATE {} SET last_used_at = {}, updated_at = {} WHERE id = {}", cfg.table, ts(ls, 1), ts(ls, 2), ls.ph(3));
        sqlx::query(sqlx::AssertSqlSafe(q.clone())).bind(now.clone()).bind(now).bind(id).execute(pool).await?;
    }
    Ok(Some(token))
}

/// The user row exists and, on a soft-deleting table, `deleted_at` is null.
async fn user_live(ls: &Laneshift, users: &str, id: &str) -> Result<bool> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let ph = id_placeholder(ls, users, "id", 1).await?.unwrap_or_else(|| ls.ph(1));
    let q = |cond: &str| format!("SELECT 1 FROM {users} WHERE id = {ph}{cond}");
    match sqlx::query(sqlx::AssertSqlSafe(q(" AND deleted_at IS NULL"))).bind(id.to_string()).fetch_optional(pool).await {
        // no such column: this table does not soft delete
        Err(sqlx::Error::Database(e)) if e.message().contains("deleted_at") => Ok(sqlx::query(sqlx::AssertSqlSafe(q(""))).bind(id.to_string()).fetch_optional(pool).await?.is_some()),
        r => Ok(r?.is_some()),
    }
}

fn table(ls: &Laneshift) -> Result<&str> {
    let t = ls.config().sanctum.table.as_str();
    if !t.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_') {
        return Err(Error::Config("bad sanctum table name".into()));
    }
    Ok(t)
}

/// `HasApiTokens::createToken`: plain text is `<prefix><40 random chars><crc32b hex>`, stored as sha256; the
/// returned string is `<id>|<plain>`. `abilities: None` means `["*"]`.
pub async fn create_token(
    ls: &Laneshift, tokenable_type: &str, tokenable_id: impl std::fmt::Display, name: &str, abilities: Option<&[&str]>,
    expires_at: Option<chrono::DateTime<chrono::Utc>>,
) -> Result<(String, AccessToken)> {
    let tokenable_id = tokenable_id.to_string();
    use rand::{distributions::Alphanumeric, Rng};
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let cfg = &ls.config().sanctum;
    let table = table(ls)?;
    let abilities: Vec<String> = abilities.unwrap_or(&["*"]).iter().map(|a| a.to_string()).collect();
    let entropy: String = rand::thread_rng().sample_iter(Alphanumeric).take(40).map(char::from).collect();
    let plain = format!("{}{entropy}{:08x}", cfg.token_prefix, crate::helpers::flags::crc32(entropy.as_bytes()));
    let now = stamp(ls, chrono::Utc::now())?;
    let exp = expires_at.map(|e| stamp(ls, e)).transpose()?;
    let owner = id_placeholder(ls, table, "tokenable_id", 2).await?.unwrap_or_else(|| ls.ph(2));
    let insert = format!(
        "INSERT INTO {table} (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at) \
         VALUES ({}, {}, {}, {}, {}, {}, {}, {})",
        ls.ph(1), owner, ls.ph(3), ls.ph(4), ls.ph(5), ts(ls, 6), ts(ls, 7), ts(ls, 8)
    );
    let hashed = hash_token(&plain);
    sqlx::query(sqlx::AssertSqlSafe(insert.clone()))
        .bind(tokenable_type).bind(tokenable_id.clone()).bind(name).bind(hashed.clone())
        .bind(serde_json::to_string(&abilities).unwrap()).bind(exp).bind(now.clone()).bind(now)
        .execute(pool).await?;
    // The row id: portable across sqlite/mysql/postgres (the sha256 is unique), no driver-specific insert id.
    let sel = format!("SELECT id FROM {table} WHERE token = {}", ls.ph(1));
    let row = sqlx::query(sqlx::AssertSqlSafe(sel.clone())).bind(hashed).fetch_one(pool).await?;
    let id = row.try_get::<i64, _>(0).or_else(|_| row.try_get::<i32, _>(0).map(i64::from))?;
    let user_id = (tokenable_type == cfg.user_model).then(|| tokenable_id.clone());
    let token = AccessToken { id, tokenable_type: tokenable_type.into(), tokenable_id, user_id, name: name.into(), abilities };
    Ok((format!("{id}|{plain}"), token))
}

/// `$token->delete()`. `Ok(false)` when no such token.
pub async fn revoke(ls: &Laneshift, id: i64) -> Result<bool> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let q = format!("DELETE FROM {} WHERE id = {}", table(ls)?, ls.ph(1));
    Ok(sqlx::query(sqlx::AssertSqlSafe(q.clone())).bind(id).execute(pool).await?.rows_affected() > 0)
}

/// `$user->tokens()->delete()`: every token of one owner. Returns how many were deleted.
pub async fn revoke_all(ls: &Laneshift, tokenable_type: &str, tokenable_id: impl std::fmt::Display) -> Result<u64> {
    let pool = ls.db().ok_or_else(|| Error::Config("database.url (or DATABASE_URL) not set".into()))?;
    let table = table(ls)?;
    let owner = id_placeholder(ls, table, "tokenable_id", 2).await?.unwrap_or_else(|| ls.ph(2));
    let q = format!("DELETE FROM {table} WHERE tokenable_type = {} AND tokenable_id = {owner}", ls.ph(1));
    Ok(sqlx::query(sqlx::AssertSqlSafe(q.clone())).bind(tokenable_type).bind(tokenable_id.to_string()).execute(pool).await?.rows_affected())
}

/// Sanctum guard: session cookie first, then bearer token. As with `VerifyCsrfToken`, the cookie counts on an unsafe
/// `method` only with a matching `X-CSRF-TOKEN` / `X-XSRF-TOKEN` header.
pub async fn authenticate(ls: &Laneshift, method: &Method, headers: &HeaderMap) -> Result<Auth> {
    let session = Session::load(ls, headers).await?;
    let reading = matches!(*method, Method::GET | Method::HEAD | Method::OPTIONS);
    if session.user_id.is_some() && (reading || crate::verify_csrf(ls, headers, None, &session)) {
        match crate::session::sanctum_cookie(ls, headers, &session).await? {
            SanctumCookie::Counts => return Ok(Auth::Session(session)),
            // no bearer fallback after a changed password, as the middleware throws
            SanctumCookie::Stale => return Ok(Auth::Guest),
            SanctumCookie::Ignored => {}
        }
    }
    if let Some(b) = bearer_token(headers) {
        // `supportsTokens`: a token of another model signs nobody in
        if let Some(t) = find_token(ls, &b).await?.filter(|t| t.user_id.is_some()) {
            return Ok(Auth::Token(t));
        }
    }
    Ok(Auth::Guest)
}
