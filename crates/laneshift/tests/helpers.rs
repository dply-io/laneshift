//! Helper layer tests: same fixtures as the raw tests (real Illuminate via php), driven through `laneshift::prelude`.
mod common;
use common::*;
use laneshift::prelude::*;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value as J};

async fn app_with(extra: J) -> App {
    App::new(ls(extra).await)
}

#[derive(Serialize, Deserialize, Debug, PartialEq)]
struct Prod {
    id: i64,
    name: String,
    tags: Vec<String>,
}

#[tokio::test]
async fn cache_typed_roundtrip_and_php_interop() {
    let app = app_with(json!({"redis": {"url": redis_url(), "prefix": "hp:"}})).await;
    let c = app.cache();
    let base = json!({"key": KEY, "cache_prefix": app.raw().config().cache.prefix, "redis_prefix": "hp:"});
    let call = |cmd: &str, k: &str, v: Option<J>| {
        let mut a = base.clone();
        a["k"] = k.into();
        if let Some(v) = v {
            a["v"] = v;
        }
        php(cmd, a)
    };

    let p = Prod { id: 7, name: "Lamp".into(), tags: vec!["a".into(), "b".into()] };
    c.put("prod", &p, 60).await.unwrap();
    assert_eq!(c.get::<Prod>("prod").await.unwrap(), Some(p));
    assert_eq!(call("cache_get", "prod", None), json!({"id": 7, "name": "Lamp", "tags": ["a", "b"]}), "PHP reads what Rust wrote");
    c.put("n", &41i64, 60).await.unwrap();
    assert_eq!(call("cache_get", "n", None).to_string().trim_matches('"'), "41", "raw int, PHP sees 41");
    assert_eq!(c.increment("n", 1).await.unwrap(), 42);
    c.put("s", &"héllo", 60).await.unwrap();
    assert_eq!(call("cache_get", "s", None), json!("héllo"));

    call("cache_put", "from_php", Some(json!({"id": 1, "name": "X", "tags": []})));
    assert_eq!(c.get::<Prod>("from_php").await.unwrap().unwrap().name, "X");
    assert_eq!(c.get::<String>("nope").await.unwrap(), None);
    assert!(c.has("n").await.unwrap() && !c.has("nope").await.unwrap());
    assert!(c.forget("n").await.unwrap() && !c.has("n").await.unwrap());
    assert!(c.add("once", &1, 60).await.unwrap() && !c.add("once", &2, 60).await.unwrap());
    assert_eq!(c.get_or("nope", 9).await.unwrap(), 9);
    assert_eq!(c.pull::<i64>("once").await.unwrap(), Some(1));
    assert!(!c.has("once").await.unwrap());
    c.forever("fv", &"x").await.unwrap();
    assert_eq!(c.get::<String>("fv").await.unwrap().as_deref(), Some("x"));
}

#[tokio::test]
async fn cache_remember_computes_once() {
    let app = app_with(json!({"redis": {"url": redis_url()}})).await;
    let c = app.cache();
    let n = std::sync::atomic::AtomicU32::new(0);
    for _ in 0..3 {
        let v: Vec<i64> = c
            .remember("rem", 30, || async {
                n.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                vec![1, 2, 3]
            })
            .await
            .unwrap();
        assert_eq!(v, [1, 2, 3]);
    }
    assert_eq!(n.load(std::sync::atomic::Ordering::SeqCst), 1);
}

#[tokio::test]
async fn lock_closure_releases_and_respects_php_holder() {
    let app = app_with(json!({"redis": {"url": redis_url(), "prefix": "hl:"}})).await;
    let base = json!({"key": KEY, "cache_prefix": app.raw().config().cache.prefix, "redis_prefix": "hl:", "name": "job"});
    assert_eq!(app.lock("job", 10).get(|| async { 5 }).await.unwrap(), Some(5));
    assert!(php("lock_acquire", base.clone()).is_string(), "released after the closure, so PHP can take it");
    // PHP holds it now: try -> None, block gives up after the wait.
    assert_eq!(app.lock("job", 10).get(|| async { 1 }).await.unwrap(), None);
    let t = std::time::Instant::now();
    assert_eq!(app.lock("job", 10).block(1, || async { 1 }).await.unwrap(), None);
    assert!(t.elapsed().as_millis() >= 900);
}

#[tokio::test]
async fn lock_block_waits_for_release() {
    let app = app_with(json!({"redis": {"url": redis_url()}})).await;
    let a2 = app.clone();
    let holder = tokio::spawn(async move { a2.lock("w", 10).get(|| async { tokio::time::sleep(std::time::Duration::from_millis(400)).await }).await });
    tokio::time::sleep(std::time::Duration::from_millis(100)).await;
    assert_eq!(app.lock("w", 10).block(3, || async { "got it" }).await.unwrap(), Some("got it"));
    holder.await.unwrap().unwrap();
}

#[tokio::test]
async fn flag_rules_match_the_contract() {
    let app = app_with(json!({"redis": {"url": redis_url(), "prefix": format!("hf{}:", rid())}})).await;
    php("flags_set", json!({"redis": redis_url(), "redis_prefix": app.raw().config().redis.prefix, "cache_prefix": app.raw().config().cache.prefix, "flags": {
        "on": true, "off": false, "users": {"enabled": true, "percentage": 0, "users": ["5"]},
        "half": {"enabled": true, "percentage": 50}, "full": {"enabled": true, "percentage": 100},
        "dis": {"enabled": false, "percentage": 100}, "rustonly": {"enabled": true, "lanes": ["go"]}}}));
    assert!(app.flag("on").on().await.unwrap() && !app.flag("off").on().await.unwrap() && !app.flag("missing").on().await.unwrap());
    assert!(app.flag("users").on_for(5).await.unwrap() && !app.flag("users").on_for(6).await.unwrap());
    assert!(app.flag("full").on_for(1).await.unwrap() && app.flag("full").on().await.unwrap());
    assert!(!app.flag("dis").on_for(1).await.unwrap() && !app.flag("rustonly").on_for(1).await.unwrap());
    assert!(!app.flag("half").on().await.unwrap(), "guests are off below 100%");
    // crc32("half:1") % 100 and crc32("half:2") % 100 differ in a way we can pin: 50% must split users.
    let mut on = 0;
    for u in 0..200 {
        on += app.flag("half").on_for(u).await.unwrap() as i32;
    }
    assert!((60..140).contains(&on), "~half of users on, got {on}");
}

#[tokio::test]
async fn queue_push_and_work_dispatch_by_name() {
    let path = std::env::temp_dir().join(format!("laneshift-hq-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let app = app_with(json!({"redis": {"url": redis_url(), "prefix": "hq:"}, "database": {"url": format!("sqlite://{}", path.display())}})).await;
    sqlx::query("CREATE TABLE failed_jobs (id INTEGER PRIMARY KEY AUTOINCREMENT, uuid VARCHAR NOT NULL UNIQUE, connection TEXT NOT NULL, queue TEXT NOT NULL, payload TEXT NOT NULL, exception TEXT NOT NULL, failed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)")
        .execute(app.raw().db().unwrap()).await.unwrap();
    let q = format!("q{}", rid());
    let queue = app.queue();
    let seen = std::sync::Arc::new(std::sync::Mutex::new(vec![]));
    let s2 = seen.clone();
    queue.handle("thumb", move |job| {
        let s = s2.clone();
        async move {
            s.lock().unwrap().push(job.args.clone());
            Ok(())
        }
    });
    queue.push(&q, "thumb", &json!({"id": 5})).await.unwrap();
    queue.push(&q, "nobody", &json!({})).await.unwrap();
    assert_eq!(queue.size(&q).await.unwrap(), 2);
    assert!(queue.work_once(&q).await.unwrap());
    assert!(queue.work_once(&q).await.unwrap(), "unknown handler fails the job (failed_jobs), it does not stop the worker");
    assert!(!queue.work_once(&q).await.unwrap());
    assert_eq!(seen.lock().unwrap().clone(), vec![json!({"id": 5})]);
    // what Rust pushed is a valid Laravel job
    let popped = {
        let mut a = json!({"key": KEY, "redis_prefix": "hq:", "queue": q});
        queue.push(&q, "again", &json!({"x": 1})).delay(0).await.unwrap();
        a["queue"] = q.clone().into();
        php("queue_pop", a)
    };
    assert_eq!(popped["handler"], "again");
    let _ = std::fs::remove_file(path);
}

#[cfg(feature = "axum")]
mod web {
    use super::*;
    use axum::{body::Body, http::Request, routing::{get, post}, Router};
    use tower::ServiceExt;

    const SID: &str = "abcdefghij0123456789abcdefghij0123456789";

    async fn status(app: &Router, req: Request<Body>) -> (u16, J) {
        let res = app.clone().oneshot(req).await.unwrap();
        let code = res.status().as_u16();
        let b = axum::body::to_bytes(res.into_body(), 1 << 16).await.unwrap();
        (code, serde_json::from_slice(&b).unwrap_or(J::Null))
    }

    #[tokio::test]
    async fn web_stack_session_auth_csrf_ctx() {
        let app = app_with(json!({"session": {"driver": "redis"}, "redis": {"url": redis_url()}})).await;
        let cookie = php("session_redis", json!({"key": KEY, "cache_prefix": app.raw().config().cache.prefix, "id": SID, "csrf": "tok-1", "user": 42}));
        let cookie = format!("laravel_session={}", cookie.as_str().unwrap());
        let r = Router::new()
            .route("/me", get(|ctx: Ctx| async move { axum::Json(json!({"user": ctx.user_id(), "check": ctx.check(), "rid": ctx.request_id()})) }))
            .route("/priv", get(|a: Auth| async move { a.id().to_string() }))
            .route("/save", post(|_c: Csrf| async { "saved" }))
            .web(&app);

        let (c, j) = status(&r, Request::get("/me").header("cookie", &cookie).header("x-laneshift-request-id", "rid-9").body(Body::empty()).unwrap()).await;
        assert_eq!((c, &j["user"], &j["check"], &j["rid"]), (200, &json!("42"), &json!(true), &json!("rid-9")));
        let (c, j) = status(&r, Request::get("/me").body(Body::empty()).unwrap()).await;
        assert_eq!((c, &j["user"], &j["check"]), (200, &J::Null, &json!(false)));
        assert_eq!(status(&r, Request::get("/priv").body(Body::empty()).unwrap()).await, (401, json!({"message": "Unauthenticated."})));
        assert_eq!(status(&r, Request::get("/priv").header("cookie", &cookie).body(Body::empty()).unwrap()).await.0, 200);
        // CSRF: enforced by the web group, and by the extractor in the api group
        assert_eq!(status(&r, Request::post("/save").header("cookie", &cookie).body(Body::empty()).unwrap()).await, (419, json!({"message": "CSRF token mismatch."})));
        assert_eq!(status(&r, Request::post("/save").header("cookie", &cookie).header("x-csrf-token", "tok-1").body(Body::empty()).unwrap()).await.0, 200);
        let xsrf = php("xsrf", json!({"key": KEY, "value": "tok-1"}));
        assert_eq!(status(&r, Request::post("/save").header("cookie", &cookie).header("x-xsrf-token", xsrf.as_str().unwrap()).body(Body::empty()).unwrap()).await.0, 200);
        let api = Router::new().route("/save", post(|_c: Csrf| async { "saved" })).route("/open", post(|| async { "ok" })).web_api(&app);
        assert_eq!(status(&api, Request::post("/save").header("cookie", &cookie).body(Body::empty()).unwrap()).await.0, 419);
        assert_eq!(status(&api, Request::post("/open").body(Body::empty()).unwrap()).await.0, 200, "web_api does not enforce csrf");
    }

    #[tokio::test]
    async fn sanctum_token_and_abilities_through_ctx_and_layer() {
        let path = std::env::temp_dir().join(format!("laneshift-hs-{}.sqlite", rid()));
        std::fs::File::create(&path).unwrap();
        let db = path.display().to_string();
        let t = php("sanctum_seed", json!({"db": db, "users": [1, 2], "tokens": [
            {"user": 1, "name": "ro", "abilities": ["read"]}, {"user": 2, "name": "rw", "abilities": ["read", "write"]}]}));
        let app = app_with(json!({"redis": {"url": redis_url()}, "database": {"url": format!("sqlite://{db}")},
            "sanctum": {"user_model": "Fixture\\User"}})).await;
        let bearer = |i: usize| format!("Bearer {}", t[i]["plain"].as_str().unwrap());
        let r = Router::new()
            .route("/who", get(|c: Ctx| async move { axum::Json(json!({"uid": c.user_id(), "name": c.token().map(|t| t.name.clone()), "write": c.can("write")})) }))
            .route("/w", post(|| async { "ok" }))
            .web_api(&app);
        let w = Router::new().route("/w", post(|| async { "ok" })).sanctum(&["write"]).web_api(&app);
        let (c, j) = status(&r, Request::get("/who").header("authorization", bearer(0)).body(Body::empty()).unwrap()).await;
        assert_eq!((c, &j["uid"], &j["name"], &j["write"]), (200, &json!("1"), &json!("ro"), &json!(false)));
        let (_, j) = status(&r, Request::get("/who").header("authorization", bearer(1)).body(Body::empty()).unwrap()).await;
        assert_eq!((&j["uid"], &j["write"]), (&json!("2"), &json!(true)));
        let post_w = |b: Option<String>| {
            let mut q = Request::post("/w");
            if let Some(b) = b {
                q = q.header("authorization", b);
            }
            q.body(Body::empty()).unwrap()
        };
        assert_eq!(status(&w, post_w(None)).await, (401, json!({"message": "Unauthenticated."})));
        assert_eq!(status(&w, post_w(Some(bearer(0)))).await, (403, json!({"message": "Invalid ability provided."})));
        assert_eq!(status(&w, post_w(Some(bearer(1)))).await.0, 200, "bearer requests skip csrf and carry the ability");
        let _ = std::fs::remove_file(path);
    }

    #[tokio::test]
    async fn web_stack_does_maintenance_and_trace() {
        let dir = std::env::temp_dir().join(format!("hd{}", rid()));
        std::fs::create_dir_all(&dir).unwrap();
        let down = dir.join("down");
        std::fs::write(&down, json!({"retry": 7, "status": 503}).to_string()).unwrap();
        let app = app_with(json!({"redis": {"url": redis_url()}, "maintenance": {"file": down.display().to_string()}})).await;
        let r = Router::new().route("/x", get(|| async { "up" })).web(&app);
        let res = r.clone().oneshot(Request::get("/x").header("x-laneshift-request-id", "rid-m").body(Body::empty()).unwrap()).await.unwrap();
        assert_eq!((res.status().as_u16(), res.headers()["retry-after"].to_str().unwrap()), (503, "7"));
        assert_eq!(res.headers()["x-laneshift-request-id"], "rid-m", "trace layer wraps maintenance");
        std::fs::remove_file(&down).unwrap();
        assert_eq!(r.oneshot(Request::get("/x").body(Body::empty()).unwrap()).await.unwrap().status(), 200);
    }

    #[tokio::test]
    async fn throttle_one_liner_matches_throttle_requests() {
        let app = app_with(json!({"redis": {"url": redis_url()}})).await;
        let name = format!("api{}", rid());
        let r = Router::new().route("/x", get(|| async { "ok" })).throttle(&app, &name, 2);
        // the peer is the laneshift proxy on loopback, so its X-Forwarded-For hop is the client
        let proxy = axum::extract::ConnectInfo(std::net::SocketAddr::from(([127, 0, 0, 1], 1234)));
        let get_x = || Request::get("/x").header("x-forwarded-for", "9.9.9.9").extension(proxy).body(Body::empty()).unwrap();
        let a = r.clone().oneshot(get_x()).await.unwrap();
        assert_eq!((a.status().as_u16(), a.headers()["x-ratelimit-limit"].to_str().unwrap(), a.headers()["x-ratelimit-remaining"].to_str().unwrap()), (200, "2", "1"));
        assert_eq!(r.clone().oneshot(get_x()).await.unwrap().status(), 200);
        let b = r.oneshot(get_x()).await.unwrap();
        assert_eq!(b.status().as_u16(), 429);
        assert!(b.headers().contains_key("retry-after"));
        // the counter lives where PHP's RateLimiter reads it
        let key = laneshift::ratelimit::named_key(&name, "9.9.9.9");
        let n = php("rl", json!({"key": KEY, "cache_prefix": app.raw().config().cache.prefix, "ops": [["attempts", key]]}));
        assert_eq!(n, json!([2]));
    }
}
