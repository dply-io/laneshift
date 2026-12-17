//! Sanctum's `authenticate_session` applies to stateful frontend requests only, and PHP keeps the last of two files.
mod common;

use common::*;
use http::Method;
use laneshift::{
    sanctum::{authenticate, Auth},
    config::DiskCfg,
    storage::{Disk, Upload},
    Session,
};
use serde_json::json;

#[tokio::test]
async fn sanctum_password_check_only_for_stateful_requests() {
    let path = std::env::temp_dir().join(format!("laneshift-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let l = ls(json!({
        "redis": {"url": redis_url(), "prefix": "shop-database-"},
        "session": {"driver": "redis", "users": {"table": "users", "id": "id", "password": "password"},
            "sanctum_stateful": ["app.test", "*.shop.test"], "sanctum_authenticate_session": true},
        "database": {"url": format!("sqlite://{}", path.display())},
    }))
    .await;
    for q in [
        "CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT)",
        "INSERT INTO users VALUES (7, '$2y$new'), (8, 'x')",
        "CREATE TABLE personal_access_tokens (id INTEGER PRIMARY KEY, tokenable_type TEXT, tokenable_id TEXT, name TEXT, token TEXT, abilities TEXT, last_used_at TEXT, expires_at TEXT, created_at TEXT, updated_at TEXT)",
    ] {
        sqlx::query(q).execute(l.db().unwrap()).await.unwrap();
    }
    let prefix = l.config().cache.prefix.clone();
    let session = |id: &str, password: Option<&str>| {
        let sid = format!("{id:0<40}");
        let mut a = json!({"key": KEY, "cache_prefix": prefix, "redis_prefix": "shop-database-", "id": sid, "csrf": "t", "user": 7});
        if let Some(p) = password {
            a["password"] = p.into();
        }
        format!("laravel_session={}", php("session_redis", a).as_str().unwrap())
    };
    for (name, cookie) in [("current", session("current", Some("$2y$new"))), ("stale", session("stale", Some("$2y$old"))), ("nohash", session("nohash", None))] {
        // web routes: PHP has no password check here
        let plain = headers(&[("cookie", &cookie)]);
        assert_eq!(Session::load(&l, &plain).await.unwrap().user_id.as_deref(), Some("7"), "web, {name}");
        // API: PHP starts no session for a request that is not stateful, so the cookie is nobody
        for from in [None, Some("https://elsewhere.test")] {
            let mut pairs = vec![("cookie", cookie.as_str())];
            pairs.extend(from.map(|f| ("origin", f)));
            let got = authenticate(&l, &Method::GET, &headers(&pairs)).await.unwrap();
            assert!(matches!(got, Auth::Guest), "not stateful {from:?}, {name}: {got:?}");
        }
        for from in [("referer", "https://app.test/page"), ("origin", "http://a.shop.test")] {
            let h = headers(&[("cookie", &cookie), from, ("authorization", "Bearer 1|whatever")]);
            let got = authenticate(&l, &Method::GET, &h).await.unwrap();
            assert_eq!(matches!(got, Auth::Session(_)), name != "stale", "stateful {from:?}, {name}: {got:?}");
            assert!(name != "stale" || matches!(got, Auth::Guest), "no bearer fallback after a mismatch");
        }
        #[cfg(feature = "axum")]
        web_api(&l, &cookie, name).await;
    }
    // the check off changes only the check: a cookie still counts for stateful frontends only, so a key decides
    let (plain, _) = l.create_token(r"App\Models\User", 8, "k", None, None).await.unwrap();
    let mut cfg = l.config().clone();
    cfg.session.sanctum_authenticate_session = false;
    let off = laneshift::Laneshift::connect(cfg).await.unwrap();
    let cookie = session("off", Some("$2y$old"));
    let bearer = format!("Bearer {plain}");
    for from in [None, Some("https://elsewhere.test")] {
        let mut pairs = vec![("cookie", cookie.as_str()), ("authorization", bearer.as_str())];
        pairs.extend(from.map(|f| ("origin", f)));
        let got = authenticate(&off, &Method::GET, &headers(&pairs)).await.unwrap();
        assert!(matches!(got, Auth::Token(_)), "check off {from:?}: {got:?}");
    }
    let h = headers(&[("cookie", &cookie), ("origin", "https://app.test"), ("authorization", &bearer)]);
    assert!(matches!(authenticate(&off, &Method::GET, &h).await.unwrap(), Auth::Session(_)));
    let _ = std::fs::remove_file(path);
}

#[cfg(feature = "axum")]
async fn web_api(l: &laneshift::Laneshift, cookie: &str, name: &str) {
    use axum::{body::Body, http::Request, routing::get, Router};
    use laneshift::prelude::{App, Ctx, RouterExt};
    use tower::ServiceExt;

    let r = Router::new().route("/u", get(|c: Ctx| async move { c.user_id().unwrap_or_else(|| "guest".into()) })).web_api(&App::new(l.clone()));
    let stale = name == "stale";
    for (from, want) in [
        (None, (200, "guest")),
        (Some("https://elsewhere.test/"), (200, "guest")),
        (Some("https://app.test/"), if stale { (401, r#"{"message":"Unauthenticated."}"#) } else { (200, "7") }),
    ] {
        let mut req = Request::get("/u").header("cookie", cookie);
        if let Some(f) = from {
            req = req.header("referer", f);
        }
        let res = r.clone().oneshot(req.body(Body::empty()).unwrap()).await.unwrap();
        let code = res.status().as_u16();
        let body = axum::body::to_bytes(res.into_body(), 1 << 16).await.unwrap();
        assert_eq!((code, std::str::from_utf8(&body).unwrap()), want, "web_api {from:?}, {name}");
    }
}

#[tokio::test]
async fn tokens_for_string_user_ids() {
    let path = std::env::temp_dir().join(format!("laneshift-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let l = ls(json!({"database": {"url": format!("sqlite://{}", path.display())}})).await;
    let (user, id) = (r"App\Models\User", "0f8b6c1e-2222-4f9a-9c3d-aaaaaaaaaaaa");
    for q in [
        format!("CREATE TABLE users (id TEXT PRIMARY KEY)"),
        format!("INSERT INTO users VALUES ('{id}')"),
        "CREATE TABLE personal_access_tokens (id INTEGER PRIMARY KEY, tokenable_type TEXT, tokenable_id TEXT, name TEXT, token TEXT, abilities TEXT, last_used_at TEXT, expires_at TEXT, created_at TEXT, updated_at TEXT)".into(),
    ] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(l.db().unwrap()).await.unwrap();
    }
    let (plain, token) = l.create_token(user, id, "cli", None, None).await.unwrap();
    assert_eq!((token.tokenable_id.as_str(), token.user_id.as_deref()), (id, Some(id)));
    let h = headers(&[("authorization", &format!("Bearer {plain}"))]);
    assert_eq!(l.authenticate(&Method::GET, &h).await.unwrap().user_id().as_deref(), Some(id));
    assert_eq!(l.revoke_all_tokens(user, id).await.unwrap(), 1);
    assert!(matches!(l.authenticate(&Method::GET, &h).await.unwrap(), Auth::Guest));
    let _ = std::fs::remove_file(path);
}

#[tokio::test]
async fn upload_keeps_the_last_file_of_a_field() {
    let root = std::env::temp_dir().join(format!("laneshift-{}", rid()));
    let cfg = DiskCfg { driver: "local".into(), root: root.display().to_string(), ..Default::default() };
    let disk = Disk::new("local", cfg, "", &[]).unwrap();
    let part = |name: &str, data: &str| format!("--b\r\nContent-Disposition: form-data; name=\"f\"; filename=\"{name}\"\r\n\r\n{data}\r\n");
    let ct = "multipart/form-data; boundary=b";
    let body = format!("{}{}--b--\r\n", part("a.txt", "first"), part("b.txt", "last"));
    let stored = Upload::from_multipart(&disk, "up", ct, body.as_bytes(), "f").await.unwrap();
    assert_eq!(disk.get(&stored).await.unwrap(), b"last");
    // no file chosen in the last input: PHP has no file for the field
    let body = format!("{}{}--b--\r\n", part("a.txt", "first"), part("", ""));
    assert!(Upload::from_multipart(&disk, "up", ct, body.as_bytes(), "f").await.is_err());
    let _ = std::fs::remove_dir_all(root);
}
