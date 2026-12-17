//! PHP's "remember me" on a lane, compared with the real `SessionGuard` case by case.
mod common;

use common::*;
use laneshift::session::{recall, recaller, REMEMBER_COOKIE};
use laneshift::{verify_csrf, Session};
use serde_json::{json, Value as J};

#[tokio::test]
async fn remember_matches_session_guard() {
    sqlx::any::install_default_drivers();
    let file = std::env::temp_dir().join(format!("laneshift-remember-{}.sqlite", rid()));
    std::fs::File::create(&file).unwrap();
    let file = file.to_str().unwrap().to_string();
    let l = ls(json!({
        "session": {"driver": "database", "authenticate_session": true,
            "users": {"table": "users", "id": "id", "password": "password", "remember_token": "remember_token", "deleted_at": "deleted_at"}},
        "database": {"url": format!("sqlite://{file}")},
    }))
    .await;
    for q in [
        "CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT, remember_token TEXT, deleted_at TEXT, updated_at TEXT)",
        "CREATE TABLE sessions (id TEXT PRIMARY KEY, user_id INTEGER, ip_address TEXT, user_agent TEXT, payload TEXT, last_activity INTEGER)",
        "INSERT INTO users (id, password, remember_token, deleted_at) VALUES
            (1, '$2y$ann', 'ann-token', NULL), (2, '$2y$bob', 'bob-token', NULL), (3, NULL, 'carol-token', NULL),
            (4, '', 'dan-token', NULL), (5, '$2y$eve', NULL, NULL), (6, '$2y$fay', '', NULL), (7, '$2y$gus', '0', NULL),
            (8, '$2y$hal', 'hal-token', '2026-01-01 00:00:00')",
    ] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(l.db().unwrap()).await.unwrap();
    }
    let mac = |password: &str| {
        use hmac::Mac;
        let mut m = <hmac::Hmac<sha2::Sha256>>::new_from_slice(KEY.as_bytes()).unwrap();
        m.update(password.as_bytes());
        hex::encode(m.finalize().into_bytes())
    };
    let guard = |mut args: J| {
        args["sqlite"] = file.clone().into();
        args["app_key"] = KEY.into();
        php("remember", args)
    };

    for (value, user) in [
        (format!("1|ann-token|{}", mac("$2y$ann")), "1"),
        ("1|ann-token|$2y$ann".into(), "1"),
        (format!("1|ann-token|{}|extra", mac("$2y$ann")), "1"),
        (format!("1|ann-token|{}", mac("$2y$bob")), ""),
        ("1|ann-token|".into(), ""),
        ("1|ann-token".into(), ""),
        (format!("1|bob-token|{}", mac("$2y$ann")), ""),
        (format!("2|ann-token|{}", mac("$2y$ann")), ""),
        (format!("99|ann-token|{}", mac("$2y$ann")), ""),
        (format!("|ann-token|{}", mac("$2y$ann")), ""),
        (format!("1| |{}", mac("$2y$ann")), ""),
        ("1".into(), ""),
        ("3|carol-token|".into(), ""),
        (format!("3|carol-token|{}", mac("")), ""),
        (format!("4|dan-token|{}", mac("")), "4"),
        (format!("5||{}", mac("$2y$eve")), ""),
        (format!("6| |{}", mac("$2y$fay")), ""),
        (format!("7|0|{}", mac("$2y$gus")), ""),
        (format!("8|hal-token|{}", mac("$2y$hal")), ""),
    ] {
        // Not asked here: a NULL password. This fixture is Laravel 12, which has no check for it (13 added one, and
        // lanes follow 13); go/remember_test.go asks a Laravel 13.
        if !value.starts_with("3|") {
            assert_eq!(guard(json!({"value": value}))["user"], user, "PHP: {value}");
        }
        assert_eq!(recall(&l, &value).await.unwrap().unwrap_or_default(), user, "Rust: {value}");
    }
    assert_eq!(guard(json!({"value": "x"}))["name"], REMEMBER_COOKIE);

    // PHP's own cookie, and ours as PHP reads it, a user with no token yet included
    let real = guard(json!({"login": 1}))["value"].as_str().unwrap().to_string();
    assert_eq!(recall(&l, &real).await.unwrap().as_deref(), Some("1"));
    for id in ["1", "5"] {
        let ours = recaller(&l, id).await.unwrap().unwrap();
        assert_eq!(guard(json!({"value": ours}))["user"], id);
    }
    for id in ["3", "4", "8", "99"] {
        assert_eq!(recaller(&l, id).await.unwrap(), None, "{id}");
    }

    // load: the cookie as the browser sends it
    let seal = |name: &str, value: &str| l.encrypter().encrypt_cookie(name, value).unwrap();
    let cookies = |pairs: &[(&str, String)]| {
        let all: Vec<String> = pairs.iter().map(|(n, v)| format!("{n}={v}")).collect();
        headers(&[("cookie", &all.join("; "))])
    };
    let remember = (REMEMBER_COOKIE, seal(REMEMBER_COOKIE, &real));
    let s = Session::load(&l, &cookies(std::slice::from_ref(&remember))).await.unwrap();
    assert!(s.user_id.as_deref() == Some("1") && s.via_remember && !s.exists && s.csrf_token.is_none());
    assert!(!verify_csrf(&l, &headers(&[("x-csrf-token", "")]), None, &s));
    for bad in [seal("other", &real), real.clone(), "nope".into()] {
        let s = Session::load(&l, &cookies(&[(REMEMBER_COOKIE, bad)])).await.unwrap();
        assert_eq!(s.user_id, None);
    }

    let id = "a".repeat(40);
    let name = l.config().session.cookie.clone();
    let session = |login: Option<i64>, hash: String| {
        let (l, id) = (l.clone(), id.clone());
        async move {
            let mut w = laneshift::session_write::SessionWrite::default();
            w.set.push(("_token".into(), laneshift::Value::str("t")));
            w.set.push(("password_hash_web".into(), laneshift::Value::str(&hash)));
            if let Some(user) = login {
                w.set.push((laneshift::session::LOGIN_KEY.into(), laneshift::Value::Int(user)));
            }
            sqlx::query("DELETE FROM sessions").execute(l.db().unwrap()).await.unwrap();
            laneshift::session_write::write(&l, &id, w).await.unwrap();
        }
    };
    let both = cookies(&[(name.as_str(), seal(&name, &id)), remember.clone()]);
    session(Some(2), mac("$2y$bob")).await;
    let s = Session::load(&l, &both).await.unwrap();
    assert!(s.user_id.as_deref() == Some("2") && !s.via_remember, "the session's user wins");
    for login in [None, Some(99)] {
        session(login, String::new()).await;
        let s = Session::load(&l, &both).await.unwrap();
        assert!(s.user_id.as_deref() == Some("1") && s.csrf_token.as_deref() == Some("t"), "{login:?}");
    }
    session(Some(1), mac("$2y$old")).await;
    let s = Session::load(&l, &both).await.unwrap();
    assert!(s.user_id.is_none() && s.login_refused, "a stale session is not revived");
}
