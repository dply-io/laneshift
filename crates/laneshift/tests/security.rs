//! One regression test per security fix.
mod common;
use common::*;
use laneshift::{Hash, Session, Storage, Upload, Validator};
use serde_json::{json, Value as J};

const GUARD: &str = "59ba36addc2b2f9401580f014c7f58ea4e30989d";

async fn sqlite(ls_extra: J, setup: &[&str]) -> (laneshift::Laneshift, std::path::PathBuf) {
    let path = std::env::temp_dir().join(format!("laneshift-sec-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let mut extra = ls_extra;
    extra["database"] = json!({"url": format!("sqlite://{}", path.display())});
    let l = ls(extra).await;
    for q in setup {
        sqlx::query(sqlx::AssertSqlSafe(q.to_string())).execute(l.db().unwrap()).await.unwrap();
    }
    (l, path)
}

#[tokio::test]
async fn exists_and_unique_apply_extra_where_clauses() {
    let (l, path) = sqlite(json!({}), &[
        "CREATE TABLE projects (id INTEGER PRIMARY KEY, team_id INTEGER, gone TEXT)",
        "INSERT INTO projects VALUES (1, 5, NULL), (2, 6, 'x')",
    ])
    .await;
    for (id, rule, ok) in [
        (1, "exists:projects,id,team_id,5", true),
        (2, "exists:projects,id,team_id,5", false),
        (2, "exists:projects,id,team_id,!5", true),
        (2, "exists:projects,id,gone,NULL", false),
        (2, "exists:projects,id,gone,NOT_NULL", true),
        (2, "unique:projects,id,NULL,id,team_id,5", true),
        (1, "unique:projects,id,NULL,id,team_id,5", false),
        (1, "unique:projects,id,1,id,team_id,5", true),
        (1, "exists:projects,id,team_id) OR (1,1", false),
    ] {
        let got = Validator::make(json!({"id": id}), [("id", rule)]).with_db(&l).validate().await.is_ok();
        assert_eq!(got, ok, "id={id} {rule}");
    }
    let _ = std::fs::remove_file(path);
}

#[tokio::test]
async fn login_key_is_matched_exactly() {
    let l = ls(json!({"session": {"driver": "redis"}})).await;
    let id = "secsecsecs9876543210zyxwvutsrq9876543210";
    let cookie = php("encrypt_cookie", json!({"key": KEY, "name": "laravel_session", "value": id}));
    let h = headers(&[("cookie", &format!("laravel_session={}", cookie.as_str().unwrap()))]);
    let mut c = redis::Client::open(redis_url()).unwrap().get_multiplexed_async_connection().await.unwrap();
    for (guard, user) in [("web_admin", None), ("web", Some(5))] {
        let body = format!(r#"{{"login_{guard}_{GUARD}":5,"_token":"t"}}"#);
        let _: () = redis::cmd("SET").arg(l.config().cache_key(id)).arg(body).arg("EX").arg(60).query_async(&mut c).await.unwrap();
        let s = Session::load(&l, &h).await.unwrap();
        assert_eq!((s.exists, s.user_id), (true, user.map(|u: i32| u.to_string())), "{guard}");
    }
}

#[tokio::test]
async fn sanctum_refuses_soft_deleted_users_and_reads_expiry_in_app_timezone() {
    let (l, path) = sqlite(json!({"sanctum": {"user_model": "Fixture\\User"}, "app": {"timezone": "Asia/Tokyo"}}), &[]).await;
    let t = php("sanctum_seed", json!({"db": path.to_str().unwrap(), "users": [1], "tokens": [{"user": 1, "name": "a"}]}));
    let plain = t[0]["plain"].as_str().unwrap();
    let run = |q: String| {
        let pool = l.db().unwrap().clone();
        async move { sqlx::query(sqlx::AssertSqlSafe(q.clone())).execute(&pool).await.unwrap() }
    };
    assert!(laneshift::sanctum::find_token(&l, plain).await.unwrap().is_some());

    // an hour ago on a Tokyo wall clock, which is in the future if read as UTC
    let past = (chrono::Utc::now() + chrono::Duration::hours(8)).format("%Y-%m-%d %H:%M:%S");
    run(format!("UPDATE personal_access_tokens SET expires_at = '{past}'")).await;
    assert!(laneshift::sanctum::find_token(&l, plain).await.unwrap().is_none(), "expired in app.timezone");

    run("UPDATE personal_access_tokens SET expires_at = NULL".into()).await;
    run("ALTER TABLE users ADD COLUMN deleted_at datetime".into()).await;
    assert!(laneshift::sanctum::find_token(&l, plain).await.unwrap().is_some());
    run("UPDATE users SET deleted_at = '2020-01-01 00:00:00'".into()).await;
    assert!(laneshift::sanctum::find_token(&l, plain).await.unwrap().is_none(), "soft-deleted user");
    let _ = std::fs::remove_file(path);
}

#[test]
fn argon2_parameters_are_capped() {
    use argon2::{password_hash::{PasswordHasher, SaltString}, Algorithm, Argon2, Params, Version};
    let salt = SaltString::from_b64("c2FsdHNhbHRzYWx0").unwrap();
    for (m, t, p) in [((1 << 18) + 1, 1, 1), (8, 11, 1), (256, 1, 17)] {
        let a = Argon2::new(Algorithm::Argon2id, Version::V0x13, Params::new(m, t, p, None).unwrap());
        let h = a.hash_password(b"secret", &salt).unwrap().to_string();
        assert!(!Hash::check("secret", &h), "m={m} t={t} p={p}");
    }
}

#[test]
fn multipart_boundary_is_capped() {
    let parse = |b: &str| Upload::parse(&format!("multipart/form-data; boundary={b}"), format!("--{b}--\r\n").as_bytes());
    assert!(parse(&"a".repeat(70)).is_ok());
    assert!(parse(&"a".repeat(71)).is_err());
}

#[test]
fn local_temporary_urls_are_signed_with_app_key_as_written() {
    use hmac::{Hmac, Mac};
    let c = laneshift::Config::from_json(&json!({"app_key": KEY, "disks": {"l": {"driver": "local", "root": "/tmp"}}}).to_string()).unwrap();
    let url = Storage::disk(&c, "l").unwrap().temporary_url("a.txt", 4_000_000_000).unwrap();
    let (head, sig) = url.split_once("&signature=").unwrap();
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(KEY.as_bytes()).unwrap();
    m.update(head.as_bytes());
    assert_eq!(sig, hex::encode(m.finalize().into_bytes()));
}

#[cfg(feature = "axum")]
mod web {
    use super::*;
    use axum::{body::Body, extract::ConnectInfo, http::Request, routing::{get, post}, Router};
    use laneshift::prelude::*;
    use std::net::SocketAddr;
    use tower::ServiceExt;

    const SID: &str = "websecsecs0123456789abcdefghij0123456789";

    async fn call(app: &Router, req: Request<Body>) -> (u16, String) {
        let res = app.clone().oneshot(req).await.unwrap();
        let code = res.status().as_u16();
        (code, String::from_utf8_lossy(&axum::body::to_bytes(res.into_body(), 1 << 16).await.unwrap()).into_owned())
    }

    #[tokio::test]
    async fn web_api_needs_csrf_before_trusting_a_session_cookie() {
        let (l, path) = sqlite(json!({"session": {"driver": "redis"}, "sanctum": {"user_model": "Fixture\\User"}}), &[]).await;
        let t = php("sanctum_seed", json!({"db": path.to_str().unwrap(), "users": [7], "tokens": [{"user": 7, "name": "a"}]}));
        let bearer = format!("Bearer {}", t[0]["plain"].as_str().unwrap());
        let app = App::new(l);
        let cookie = php("session_redis", json!({"key": KEY, "cache_prefix": app.raw().config().cache.prefix, "id": SID, "csrf": "tok-1", "user": 42}));
        let cookie = format!("laravel_session={}", cookie.as_str().unwrap());
        let api = Router::new()
            .route("/x", post(|a: Auth| async move { a.id().to_string() }).get(|a: Auth| async move { a.id().to_string() }))
            .web_api(&app);
        let sanctum = Router::new().route("/x", post(|| async { "ok" })).sanctum(&[]).web_api(&app);
        let req = |m: &str| Request::builder().method(m).uri("/x").header("cookie", &cookie);
        let none = || Body::empty();
        assert_eq!(call(&api, req("POST").body(none()).unwrap()).await.0, 401);
        assert_eq!(call(&sanctum, req("POST").body(none()).unwrap()).await.0, 401);
        assert_eq!(call(&api, req("GET").body(none()).unwrap()).await, (200, "42".into()));
        assert_eq!(call(&api, req("POST").header("x-csrf-token", "tok-1").body(none()).unwrap()).await, (200, "42".into()));
        assert_eq!(call(&api, req("POST").header("authorization", &bearer).body(none()).unwrap()).await, (200, "7".into()));
        let _ = std::fs::remove_file(path);
    }

    #[tokio::test]
    async fn errors_do_not_reach_the_client() {
        let app = App::new(ls(json!({"session": {"driver": "nope"}})).await);
        let cookie = php("encrypt_cookie", json!({"key": KEY, "name": "laravel_session", "value": SID}));
        let r = Router::new().route("/x", get(|| async { "ok" })).web(&app);
        let req = Request::get("/x").header("cookie", format!("laravel_session={}", cookie.as_str().unwrap())).body(Body::empty()).unwrap();
        assert_eq!(call(&r, req).await, (500, r#"{"message":"Server Error"}"#.into()));
    }

    #[tokio::test]
    async fn throttle_believes_x_forwarded_for_only_from_loopback() {
        let app = App::new(ls(json!({})).await);
        let r = Router::new().route("/x", get(|| async { "ok" })).throttle(&app, &format!("sec{}", rid()), 1);
        let req = |peer: Option<[u8; 4]>, xff: &str| {
            let mut q = Request::get("/x").header("x-forwarded-for", xff);
            if let Some(p) = peer {
                q = q.extension(ConnectInfo(SocketAddr::from((p, 1234))));
            }
            q.body(Body::empty()).unwrap()
        };
        // a direct client cannot pick its own bucket
        assert_eq!(call(&r, req(Some([10, 0, 0, 1]), "1.1.1.1")).await.0, 200);
        assert_eq!(call(&r, req(Some([10, 0, 0, 1]), "2.2.2.2")).await.0, 429);
        // nor can anyone when the peer is unknown
        assert_eq!(call(&r, req(None, "3.3.3.3")).await.0, 200);
        assert_eq!(call(&r, req(None, "4.4.4.4")).await.0, 429);
        // the proxy on loopback is believed
        assert_eq!(call(&r, req(Some([127, 0, 0, 1]), "5.5.5.5")).await.0, 200);
        assert_eq!(call(&r, req(Some([127, 0, 0, 1]), "6.6.6.6")).await.0, 200);
    }
}

/// Expected results are Laravel 13.48.0's validateIn / validateNotIn (the Go test of the same cases runs them).
#[tokio::test]
async fn in_and_not_in_match_laravel() {
    for (value, rules, ok) in [
        (json!("01"), "not_in:1", false),
        (json!("1.0"), "not_in:1", false),
        (json!("1e0"), "not_in:1", false),
        (json!(1.0), "not_in:1", false),
        (json!("01"), "in:1", false),
        (json!("1.0"), "in:1", false),
        (json!(1.0), "in:1", true),
        (json!(true), "in:1", true),
        (json!({"k": "admin"}), "not_in:admin", false),
        (json!({"k": "x"}), "not_in:admin", true),
        (json!(["x", "admin"]), "not_in:admin", false),
        (json!([["admin"]]), "not_in:admin", true),
        (json!(["x"]), "in:x", false),
        (json!(["x"]), "array|in:x", true),
        (json!({"k": "x"}), "in:x", false),
        (json!({"k": "x"}), "array|in:x", true),
        (json!([["x"]]), "array|in:x", false),
    ] {
        let got = Validator::make(json!({"a": value.clone()}), [("a", rules)]).validate().await.is_ok();
        assert_eq!(got, ok, "{value} {rules}");
    }
}

/// Laravel binds ints, bools and floats as strings. A column declared without a type has no affinity in SQLite,
/// so a number bind does not match the stored text there.
#[tokio::test]
async fn exists_and_unique_bind_strings_like_laravel() {
    let (l, path) = sqlite(json!({}), &["CREATE TABLE kv (id INTEGER PRIMARY KEY, v)", "INSERT INTO kv VALUES (1,'5'),(2,'1'),(3,'0')"]).await;
    for (input, field, rules, ok) in [
        (json!({"v": 5}), "v", "exists:kv", true),
        (json!({"v": 5}), "v", "unique:kv", false),
        (json!({"v": 5.0}), "v", "exists:kv", true),
        (json!({"v": true}), "v", "exists:kv", true),
        (json!({"v": false}), "v", "exists:kv", true),
        (json!({"v": [5, true]}), "v", "array|exists:kv", true),
        (json!({"v": [5, "5"]}), "v", "array|exists:kv", true),
        (json!({"v": "5"}), "v", "unique:kv,v,5,v", true),
        (json!({"v": "5"}), "v", "exists:kv,v,v,5", true),
        (json!({"id": 1}), "id", "exists:kv", true),
        (json!({"id": "1"}), "id", "exists:kv", true),
        (json!({"id": true}), "id", "exists:kv", true),
        (json!({"id": [1, "2"]}), "id", "array|exists:kv", true),
    ] {
        let got = Validator::make(input.clone(), [(field, rules)]).with_db(&l).validate().await.is_ok();
        assert_eq!(got, ok, "{input} {rules}");
    }
    let _ = std::fs::remove_file(path);
}

/// Laravel's PDO sends parameters untyped, so the column decides how a value is read. Runs against the servers named
/// by LANESHIFT_TEST_POSTGRES / LANESHIFT_TEST_MYSQL (URLs of a throwaway database); skips the ones not set.
#[tokio::test]
async fn exists_and_unique_on_real_servers_match_laravel() {
    for var in ["LANESHIFT_TEST_POSTGRES", "LANESHIFT_TEST_MYSQL"] {
        let Ok(url) = std::env::var(var) else { continue };
        let l = ls(json!({"database": {"url": url}})).await;
        for q in [
            "DROP TABLE IF EXISTS ls_bind",
            "CREATE TABLE ls_bind (id INTEGER PRIMARY KEY, v VARCHAR(5), n NUMERIC(6,2), b BOOLEAN, d DATE)",
            "INSERT INTO ls_bind VALUES (1, 'abc', 1.50, TRUE, '2026-01-02'), (2, '5', 2.00, FALSE, '2026-01-03')",
        ] {
            sqlx::query(sqlx::AssertSqlSafe(q)).execute(l.db().unwrap()).await.unwrap();
        }
        for (input, field, rules, ok) in [
            (json!({"id": "1"}), "id", "exists:ls_bind", true),
            (json!({"id": 1}), "id", "exists:ls_bind", true),
            (json!({"id": true}), "id", "exists:ls_bind", true),
            (json!({"id": "9"}), "id", "unique:ls_bind", true),
            (json!({"id": "1"}), "id", "unique:ls_bind", false),
            (json!({"v": 5}), "v", "exists:ls_bind", true),
            (json!({"v": 5}), "v", "unique:ls_bind", false),
            (json!({"v": 0}), "v", "exists:ls_bind", false),
            (json!({"v": false}), "v", "exists:ls_bind", false),
            (json!({"v": 0.0}), "v", "exists:ls_bind", false),
            // longer than the column: no match, not an error and not cut to fit
            (json!({"v": "abcdef"}), "v", "exists:ls_bind", false),
            (json!({"v": "abcdef"}), "v", "unique:ls_bind", true),
            (json!({"id": [1, "2"]}), "id", "array|exists:ls_bind", true),
            (json!({"id": ["1", 9]}), "id", "array|exists:ls_bind", false),
            (json!({"v": "abc"}), "v", "unique:ls_bind,v,1,id", true),
            (json!({"v": "abc"}), "v", "unique:ls_bind,v,2,id", false),
            (json!({"v": "abc"}), "v", "exists:ls_bind,v,id,1", true),
            (json!({"v": "abc"}), "v", "exists:ls_bind,V,ID,!1", false),
            (json!({"n": "1.5"}), "n", "exists:ls_bind", true),
            (json!({"b": "1"}), "b", "exists:ls_bind", true),
            (json!({"d": "2026-01-02"}), "d", "exists:ls_bind", true),
        ] {
            let got = Validator::make(input.clone(), [(field, rules)]).with_db(&l).validate().await.is_ok();
            assert_eq!(got, ok, "{var} {input} {rules}");
        }
        sqlx::query("DROP TABLE ls_bind").execute(l.db().unwrap()).await.unwrap();
    }
}
