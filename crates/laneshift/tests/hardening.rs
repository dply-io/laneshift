//! Regression tests at the trust boundary: sessions, tokens, CSRF, maintenance and proxy trust.
mod common;
use common::*;
use laneshift::{maintenance, sanctum, Config, Laneshift, Session};
use serde_json::{json, Value as J};

const GUARD: &str = "59ba36addc2b2f9401580f014c7f58ea4e30989d";

async fn db(mut extra: J, setup: &[String]) -> Laneshift {
    let path = std::env::temp_dir().join(format!("laneshift-hard-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    extra["database"] = json!({"url": format!("sqlite://{}", path.display())});
    let l = ls(extra).await;
    for q in setup {
        sqlx::query(sqlx::AssertSqlSafe(q.to_string())).execute(l.db().unwrap()).await.unwrap();
    }
    l
}

/// Laravel's guard looks the user up: a deleted (or soft-deleted) user's session is a guest.
#[tokio::test]
async fn session_of_deleted_user_is_guest() {
    let dir = std::env::temp_dir().join(format!("laneshift-hard-{}", rid()));
    std::fs::create_dir_all(&dir).unwrap();
    let l = db(
        json!({"session": {"driver": "file", "files": dir, "users": {"table": "users", "id": "id", "password": "password", "deleted_at": "deleted_at"}}}),
        &["CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT, deleted_at TEXT)".into(), "INSERT INTO users VALUES (1, 'x', NULL), (2, 'x', '2026-01-01')".into()],
    )
    .await;
    for (user, want) in [(1, Some(1)), (2, None), (3, None)] {
        let id = format!("{user}").repeat(40);
        std::fs::write(dir.join(&id), format!(r#"{{"login_web_{GUARD}":{user},"_token":"t"}}"#)).unwrap();
        let cookie = l.encrypter().encrypt_cookie("laravel_session", &id).unwrap();
        let h = headers(&[("cookie", &format!("laravel_session={cookie}"))]);
        assert_eq!(Session::load(&l, &h).await.unwrap().user_id, want.map(|w: i32| w.to_string()), "user {user}");
    }
}

/// Sanctum's `supportsTokens`: a key of a model that is not the user model signs nobody in.
#[tokio::test]
async fn token_of_another_model_is_a_guest() {
    let hash = sanctum::hash_token("a");
    let l = db(
        json!({}),
        &[
            "CREATE TABLE personal_access_tokens (id INTEGER PRIMARY KEY, tokenable_type TEXT, tokenable_id INTEGER, name TEXT, token TEXT, abilities TEXT, last_used_at TEXT, expires_at TEXT, created_at TEXT, updated_at TEXT)".into(),
            format!("INSERT INTO personal_access_tokens VALUES (1, 'App\\Models\\Device', 1, 'd', '{hash}', '[\"*\"]', NULL, NULL, '2026-01-01 00:00:00', NULL)"),
        ],
    )
    .await;
    let h = headers(&[("authorization", "Bearer 1|a")]);
    let auth = sanctum::authenticate(&l, &http::Method::GET, &h).await.unwrap();
    assert!(matches!(auth, sanctum::Auth::Guest), "{auth:?}");
}

#[tokio::test]
async fn csrf_origin_check_like_laravel() {
    let dir = std::env::temp_dir().join(format!("laneshift-hard-{}", rid()));
    std::fs::create_dir_all(&dir).unwrap();
    let id = "o".repeat(40);
    std::fs::write(dir.join(&id), r#"{"_token":"tok"}"#).unwrap();
    for (check, site, token, want) in [
        (J::Null, "same-origin", false, false),
        (json!({}), "same-origin", false, true),
        (json!({}), "same-site", false, false),
        (json!({}), "cross-site", false, false),
        (json!({}), "cross-site", true, true),
        (json!({"allow_same_site": true}), "same-site", false, true),
        (json!({"origin_only": true}), "cross-site", true, false),
        (json!({"origin_only": true}), "same-origin", false, true),
    ] {
        let l = ls(json!({"session": {"driver": "file", "files": dir, "origin_check": check}})).await;
        let cookie = l.encrypter().encrypt_cookie("laravel_session", &id).unwrap();
        let mut h = headers(&[("cookie", &format!("laravel_session={cookie}")), ("sec-fetch-site", site)]);
        if token {
            h.insert("x-csrf-token", "tok".parse().unwrap());
        }
        let s = Session::load(&l, &h).await.unwrap();
        assert_eq!(laneshift::verify_csrf(&l, &h, None, &s), want, "{check} {site} {token}");
    }
}

/// axum routes on the raw path, so a path that only cleans up to an excluded one must stay down.
#[test]
fn maintenance_exceptions_ignore_unclean_paths() {
    let down = maintenance::Down::from_json(&json!({"except": ["api/*"]}));
    let h = http::HeaderMap::new();
    let pass = |p: &str| matches!(maintenance::decide(&down, p, &h, 0), maintenance::Decision::Pass);
    assert!(pass("/api/ping"));
    for p in ["/api/../admin", "/api/%2e%2E/admin", "/api/./x", "/api/..%2fadmin", "/api/x%5C..%5Cadmin"] {
        assert!(!pass(p), "{p}");
    }
}

#[cfg(feature = "axum")]
mod web {
    use super::*;
    use axum::{body::Body, extract::ConnectInfo, http::Request, routing::get, Router};
    use laneshift::prelude::*;
    use tower::ServiceExt;

    #[tokio::test]
    async fn maintenance_read_error_is_not_shown() {
        let down = std::env::temp_dir().join(format!("laneshift-hard-down-{}", rid()));
        std::fs::create_dir_all(&down).unwrap(); // a directory: reading it fails
        let app = App::new(ls(json!({"maintenance": {"file": down}})).await);
        let r = Router::new().route("/x", get(|| async { "up" })).web(&app);
        let res = r.oneshot(Request::get("/x").body(Body::empty()).unwrap()).await.unwrap();
        assert_eq!(res.status(), 503);
        let body = axum::body::to_bytes(res.into_body(), 4096).await.unwrap();
        assert_eq!(&body[..], b"Service Unavailable");
    }

    /// Behind a proxy that is not on loopback (compose), guests keep their own rate limit bucket.
    #[tokio::test]
    async fn trusted_proxies_separate_guests() {
        for trusted in ["172.16.0.0/12", "*"] {
            let app = App::new(ls(json!({"trusted_proxies": [trusted]})).await);
            let r = Router::new().route("/x", get(|| async { "ok" })).throttle(&app, &format!("t{}", rid()), 1);
            let proxy = ConnectInfo(std::net::SocketAddr::from(([172, 18, 0, 5], 1234)));
            let ask = |ip: &str| r.clone().oneshot(Request::get("/x").header("x-forwarded-for", ip).extension(proxy).body(Body::empty()).unwrap());
            assert_eq!(ask("198.51.100.1").await.unwrap().status(), 200, "{trusted}");
            assert_eq!(ask("198.51.100.1").await.unwrap().status(), 429, "{trusted}");
            assert_eq!(ask("203.0.113.50").await.unwrap().status(), 200, "{trusted}: another visitor");
        }
        assert!(Config::from_json(r#"{"trusted_proxies": ["nonsense"]}"#).is_err());
    }
}
