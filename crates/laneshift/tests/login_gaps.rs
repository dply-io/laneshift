//! Prefixes and AuthenticateSession's password check, against real Laravel.
mod common;

use common::*;
use laneshift::{session::password_matches, Config, Session};
use serde_json::{json, Value as J};

#[test]
fn an_exported_empty_prefix_is_empty_whatever_the_env_says() {
    std::env::set_var("REDIS_PREFIX", "env-");
    std::env::set_var("CACHE_PREFIX", "env-");
    let c = Config::from_json(r#"{"redis":{"prefix":""},"cache":{"prefix":""}}"#).unwrap();
    assert_eq!(c.cache_key("x"), "x");
    assert_eq!(Config::from_json("{}").unwrap().cache_key("x"), "env-env-x");
}

#[test]
fn password_hash_vector_from_laravel() {
    let v: J = serde_json::from_str(include_str!("../../../tests/Fixtures/password_hash.json")).unwrap();
    let [key, hash, mac] = ["app_key", "password", "password_hash_web"].map(|k| v[k].as_str().unwrap());
    assert!(password_matches(key, hash, mac) && password_matches(key, hash, hash));
    assert!(!password_matches(key, hash, "") && !password_matches(key, hash, &mac[1..]));
    assert!(!password_matches("base64:other", hash, mac));
}

#[tokio::test]
async fn password_change_ends_lane_sessions() {
    let path = std::env::temp_dir().join(format!("laneshift-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let base = json!({
        "redis": {"url": redis_url(), "prefix": "shop-database-"},
        "session": {"driver": "redis", "authenticate_session": true, "users": {"table": "users", "id": "id", "password": "password"}},
        "database": {"url": format!("sqlite://{}", path.display())},
    });
    let l = ls(base.clone()).await;
    for q in ["CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT)", "INSERT INTO users VALUES (7, '$2y$old'), (8, NULL)"] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(l.db().unwrap()).await.unwrap();
    }
    let prefix = l.config().cache.prefix.clone();
    let session = |id: &str, user: i64, password: Option<&str>| -> http::HeaderMap {
        let sid = format!("{id:0<40}");
        let mut a = json!({"key": KEY, "cache_prefix": prefix, "redis_prefix": "shop-database-", "id": sid, "csrf": "t", "user": user});
        if let Some(p) = password {
            a["password"] = p.into();
        }
        let cookie = php("session_redis", a);
        headers(&[("cookie", &format!("laravel_session={}", cookie.as_str().unwrap()))])
    };
    let current = session("current", 7, Some("$2y$old"));
    for (name, h, want) in [
        ("current", current.clone(), Some(7)),
        ("stale hash", session("stale", 7, Some("$2y$older")), None),
        ("no hash", session("nohash", 7, None), None),
        ("deleted user", session("gone", 9, Some("$2y$old")), None),
        ("no password, as Laravel", session("passwordless", 8, None), Some(8)),
    ] {
        let s = Session::load(&l, &h).await.unwrap();
        assert!(s.exists, "{name}: the session itself is found");
        assert_eq!(s.user_id, want.map(|w: i32| w.to_string()), "{name}");
    }
    sqlx::query("UPDATE users SET password = '$2y$new' WHERE id = 7").execute(l.db().unwrap()).await.unwrap();
    assert_eq!(Session::load(&l, &current).await.unwrap().user_id, None, "log out other devices");

    // a user provider the export cannot describe: nobody can be checked
    let mut cfg = base.clone();
    cfg["session"]["users"] = J::Null;
    cfg["cache"] = json!({"prefix": prefix});
    assert_eq!(Session::load(&ls(cfg).await, &current).await.unwrap().user_id, None);
    // no database to check against is an error, never a login
    let mut cfg = base.clone();
    cfg["database"] = json!({"url": ""});
    cfg["cache"] = json!({"prefix": prefix});
    std::env::remove_var("DATABASE_URL");
    assert!(Session::load(&ls(cfg).await, &current).await.is_err());
    let _ = std::fs::remove_file(path);
}
