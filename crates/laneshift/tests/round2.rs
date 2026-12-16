//! Round 2 cross-language tests: values come from real Illuminate / Sanctum / Pennant running in PHP.
mod common;
use common::*;
use laneshift::{maintenance::{self, Decision}, ratelimit::{clean_key, named_key}, sanctum, trace, Auth};
use serde_json::{json, Value as J};
use std::time::Duration;

fn tmp(ext: &str) -> std::path::PathBuf {
    std::env::temp_dir().join(format!("laneshift-r2-{}.{ext}", rid()))
}
fn base(l: &laneshift::Laneshift) -> J {
    json!({"key": KEY, "cache_prefix": l.config().cache.prefix})
}
fn with(mut b: J, extra: J) -> J {
    for (k, v) in extra.as_object().unwrap() {
        b[k] = v.clone();
    }
    b
}

// ---------------------------------------------------------------- (12) rate limiting

#[tokio::test]
async fn rate_limiter_counters_add_up_across_languages() {
    let l = ls(json!({})).await;
    let rl = l.rate_limiter().unwrap();
    let b = base(&l);
    let key = format!("login:{}", rid());
    let ops = |ops: J| php("rl", with(b.clone(), json!({"ops": ops})));

    // PHP hits 3x, then Rust hits once: both see 4.
    assert_eq!(ops(json!([["hit", key, 60], ["hit", key, 60], ["hit", key, 60]])), json!([1, 2, 3]));
    assert_eq!(rl.attempts(&key).await.unwrap(), 3);
    assert_eq!(rl.hit(&key, Duration::from_secs(60)).await.unwrap(), 4);
    assert_eq!(ops(json!([["attempts", key]])), json!([4]));
    assert_eq!(ops(json!([["too_many", key, 4], ["too_many", key, 5], ["remaining", key, 5]])), json!([true, false, 1]));
    assert!(rl.too_many_attempts(&key, 4).await.unwrap());
    assert!(!rl.too_many_attempts(&key, 5).await.unwrap());
    assert_eq!(rl.remaining(&key, 5).await.unwrap(), 1);
    // The reset timer is shared too: PHP's availableIn matches ours.
    let (rust_in, php_in) = (rl.available_in(&key).await.unwrap(), ops(json!([["available_in", key]]))[0].as_i64().unwrap());
    assert!((50..=60).contains(&rust_in) && (0..=8).contains(&(rust_in - php_in)), "{rust_in} vs {php_in}");

    // Rust clears, PHP sees nothing; Rust hits first on a fresh key, PHP continues the count.
    rl.clear(&key).await.unwrap();
    assert_eq!(ops(json!([["attempts", key], ["available_in", key]])), json!([0, 0]));
    let k2 = format!("api:{}", rid());
    rl.hit(&k2, Duration::from_secs(30)).await.unwrap();
    rl.hit(&k2, Duration::from_secs(30)).await.unwrap();
    assert_eq!(ops(json!([["hit", k2, 30]])), json!([3]));
    // PHP can read the raw counter key Rust wrote (plain integer, same Redis key).
    assert_eq!(php("cache_get", with(b.clone(), json!({"k": k2}))).to_string().trim_matches('"'), "3");
    let timer = php("cache_get", with(b.clone(), json!({"k": format!("{k2}:timer")})));
    assert!(timer.to_string().trim_matches('"').parse::<i64>().unwrap() > 1_700_000_000);
}

#[tokio::test]
async fn rate_limiter_timer_expiry_resets_the_counter_like_laravel() {
    let l = ls(json!({})).await;
    let rl = l.rate_limiter().unwrap();
    let b = base(&l);
    let key = format!("exp:{}", rid());
    for _ in 0..3 {
        rl.hit(&key, Duration::from_secs(60)).await.unwrap();
    }
    assert!(rl.too_many_attempts(&key, 3).await.unwrap());
    // Timer gone (it expired) while the counter lingers: not "too many" any more, and the counter is reset.
    php("rl", with(b.clone(), json!({"ops": [["forget", format!("{key}:timer")]]})));
    assert!(!rl.too_many_attempts(&key, 3).await.unwrap());
    assert_eq!(rl.attempts(&key).await.unwrap(), 0);
    // Same path, PHP deciding on a counter Rust left behind.
    for _ in 0..3 {
        rl.hit(&key, Duration::from_secs(60)).await.unwrap();
    }
    php("rl", with(b.clone(), json!({"ops": [["forget", format!("{key}:timer")]]})));
    assert_eq!(php("rl", with(b.clone(), json!({"ops": [["too_many", key, 3], ["attempts", key]]}))), json!([false, 0]));
    // A counter that expired but whose timer survived restarts at 1 (the `! $added && $hits == $amount` branch).
    let k3 = format!("restart:{}", rid());
    rl.hit(&k3, Duration::from_secs(60)).await.unwrap();
    php("rl", with(b.clone(), json!({"ops": [["forget", k3]]})));
    assert_eq!(rl.hit(&k3, Duration::from_secs(60)).await.unwrap(), 1);
    assert_eq!(rl.attempts(&k3).await.unwrap(), 1);
}

#[tokio::test]
async fn throttle_matches_throttle_requests_headers() {
    let l = ls(json!({})).await;
    let rl = l.rate_limiter().unwrap();
    let key = named_key("api", &format!("user:{}", rid()));
    for want in [2, 1, 0] {
        let t = rl.throttle(&key, 3, Duration::from_secs(60)).await.unwrap();
        assert!(t.allowed && t.remaining == want && t.retry_after.is_none());
        assert_eq!(t.headers().len(), 2);
    }
    let t = rl.throttle(&key, 3, Duration::from_secs(60)).await.unwrap();
    assert!(!t.allowed && t.remaining == 0 && t.retry_after.unwrap() > 0);
    let names: Vec<_> = t.headers().iter().map(|(k, _)| *k).collect();
    assert_eq!(names, ["X-RateLimit-Limit", "X-RateLimit-Remaining", "Retry-After", "X-RateLimit-Reset"]);
    let php_view = php("rl", with(base(&l), json!({"ops": [["too_many", key, 3], ["attempts", key]]})));
    assert_eq!(php_view, json!([true, 3]), "a blocked request must not hit again");
}

#[test]
fn clean_key_and_named_key_match_php() {
    let mut samples = vec![
        "plain:1.2.3.4".to_string(), "a&b".into(), "<x>".into(), "say \"hi\"".into(), "it's".into(),
        "&amp;".into(), "&eacute;".into(), "café ü ß æ Ω € … ² ½ 日本".into(), "&lt;3&gt;".into(),
    ];
    // Every char htmlentities() knows about: Latin-1, Greek, punctuation, arrows, math.
    samples.push((0x80u32..0x2400).filter_map(char::from_u32).collect());
    let expect = php("rl", json!({"key": KEY, "cache_prefix": "x_", "ops": samples.iter().map(|s| json!(["clean", s])).collect::<Vec<_>>()}));
    for (s, e) in samples.iter().zip(expect.as_array().unwrap()) {
        assert_eq!(&clean_key(s), e.as_str().unwrap(), "clean_key({s:?})");
    }
    let md5 = std::process::Command::new("php").args(["-r", "echo md5('apiuser:42');"]).output().unwrap();
    assert_eq!(named_key("api", "user:42"), String::from_utf8(md5.stdout).unwrap());
}

// ---------------------------------------------------------------- (11) Sanctum

async fn sanctum_fixture(sanctum_cfg: J) -> (laneshift::Laneshift, String, J) {
    let path = tmp("sqlite");
    std::fs::File::create(&path).unwrap();
    let db = path.display().to_string();
    let tokens = php("sanctum_seed", json!({"db": db, "users": [1, 2], "tokens": [
        {"user": 1, "name": "read-only", "abilities": ["read"]},
        {"user": 2, "name": "all"},
        {"user": 1, "name": "expired", "expires": -60},
        {"user": 1, "name": "old", "created_ago": 120},
        {"user": 2, "name": "fresh-expiry", "abilities": ["read", "write"], "expires": 3600},
    ]}));
    let l = ls(json!({"database": {"url": format!("sqlite://{db}")}, "sanctum": with(json!({"user_model": "Fixture\\User"}), sanctum_cfg)})).await;
    (l, db, tokens)
}

fn plain(t: &J, i: usize) -> String {
    t[i]["plain"].as_str().unwrap().to_string()
}

#[tokio::test]
async fn sanctum_tokens_minted_by_php_authenticate_in_rust() {
    let (l, db, t) = sanctum_fixture(json!({})).await;
    let found = |bearer: String| {
        let l = l.clone();
        async move { sanctum::find_token(&l, &bearer).await.unwrap() }
    };
    let ro = found(plain(&t, 0)).await.expect("read-only token");
    assert_eq!((ro.id, ro.tokenable_id.as_str(), ro.name.as_str()), (1, "1", "read-only"));
    assert!(ro.tokenable_type.ends_with("User"));
    assert!(ro.can("read") && !ro.can("write"));
    let all = found(plain(&t, 1)).await.unwrap();
    assert!(all.can("anything"), "'*' ability");
    let two = found(plain(&t, 4)).await.unwrap();
    assert!(two.can("write") && !two.can("delete"));

    // Everything Sanctum rejects, Rust rejects: tampered secret, wrong id, expired, garbage shapes.
    let secret0 = plain(&t, 0).split_once('|').unwrap().1.to_string();
    let bad = [
        format!("1|{}x", secret0), format!("2|{secret0}"), format!("999|{secret0}"), plain(&t, 2), "1|".into(), "|abc".into(),
        "x|abc".into(), "1x|abc".into(), "".into(), "garbage".into(),
    ];
    for b in &bad {
        assert!(found(b.clone()).await.is_none(), "{b:?} must be rejected");
        if !b.is_empty() {
            assert!(php("sanctum_check", json!({"db": db, "token": b})).is_null() || b == &plain(&t, 2), "php agrees on {b:?}");
        }
    }
    // PHP's own findToken accepts the expired row (expiry is the Guard's job), so check agreement on the valid ones.
    for i in [0, 1, 4] {
        let p = php("sanctum_check", json!({"db": db, "token": plain(&t, i)}));
        assert_eq!(p["id"], t[i]["id"]);
    }
    // Hash-only lookup for a bare token without "<id>|" (Sanctum::findToken's no-pipe branch).
    assert_eq!(found(secret0).await.unwrap().id, 1);
    // last_used_at: Rust's guard-style touch is visible to Sanctum.
    assert!(php("sanctum_check", json!({"db": db, "token": plain(&t, 0)}))["last_used_at"].is_string());
}

#[tokio::test]
async fn sanctum_expiration_minutes_and_last_used_tracking() {
    let (l, db, t) = sanctum_fixture(json!({"expiration": 60, "track_last_used_at": false})).await;
    assert!(sanctum::find_token(&l, &plain(&t, 3)).await.unwrap().is_none(), "created 120 min ago, expiration 60");
    assert!(sanctum::find_token(&l, &plain(&t, 0)).await.unwrap().is_some());
    assert!(php("sanctum_check", json!({"db": db, "token": plain(&t, 0)}))["last_used_at"].is_null(), "tracking off");
}

#[tokio::test]
async fn sanctum_user_id_needs_the_user_model_and_an_existing_user() {
    let (l, _db, t) = sanctum_fixture(json!({})).await;
    let mine = headers(&[("authorization", &format!("Bearer {}", plain(&t, 1)))]);
    assert_eq!(l.authenticate(&http::Method::GET, &mine).await.unwrap().user_id().as_deref(), Some("2"));
    // Same token, but this lane only trusts a different model as "the user": the id must not be confused.
    let (other, _db, t) = sanctum_fixture(json!({"user_model": "App\\Models\\Team"})).await;
    let h = headers(&[("authorization", &format!("Bearer {}", plain(&t, 1)))]);
    let a = other.authenticate(&http::Method::GET, &h).await.unwrap();
    assert!(matches!(a, Auth::Guest), "as Sanctum's supportsTokens: {a:?}");
    assert!(sanctum::find_token(&other, &plain(&t, 1)).await.unwrap().is_some_and(|t| t.user_id.is_none()), "the raw lookup still reads it");
    // Deleted user: Sanctum rejects the token, so do we.
    sqlx::query("DELETE FROM users WHERE id = 2").execute(l.db().unwrap()).await.unwrap();
    assert!(matches!(l.authenticate(&http::Method::GET, &mine).await.unwrap(), Auth::Guest));
}

#[tokio::test]
async fn sanctum_session_wins_over_bearer_and_guests_stay_guests() {
    let (l, _db, t) = sanctum_fixture(json!({})).await;
    let bearer = format!("Bearer {}", plain(&t, 0));
    // token only
    match l.authenticate(&http::Method::GET, &headers(&[("authorization", &bearer)])).await.unwrap() {
        Auth::Token(tok) => assert!(tok.can("read") && !tok.can("write")),
        o => panic!("{o:?}"),
    }
    // cookie session (user 7, written by Laravel) + bearer for user 1 -> the session user, like Sanctum's guard
    let cookie = php("session_redis", with(base(&l), json!({"id": SID_R2, "csrf": "t", "user": 7})));
    let h = headers(&[("authorization", &bearer), ("cookie", &format!("laravel_session={}", cookie.as_str().unwrap()))]);
    let a = l.authenticate(&http::Method::GET, &h).await.unwrap();
    assert!(matches!(a, Auth::Session(_)) && a.user_id().as_deref() == Some("7") && a.can("anything"));
    assert!(matches!(l.authenticate(&http::Method::GET, &headers(&[("authorization", "Bearer 1|nope")])).await.unwrap(), Auth::Guest));
    assert!(matches!(l.authenticate(&http::Method::GET, &headers(&[])).await.unwrap(), Auth::Guest));
}

const SID_R2: &str = "r2r2r2r2r20123456789r2r2r2r2r20123456789";

#[test]
fn bearer_token_extraction_matches_laravel_request() {
    let h = |v: &str| headers(&[("authorization", v)]);
    assert_eq!(sanctum::bearer_token(&h("Bearer 1|abc")).as_deref(), Some("1|abc"));
    assert_eq!(sanctum::bearer_token(&h("bearer 1|abc, Basic zzz")).as_deref(), Some("1|abc"), "case-insensitive, cut at comma");
    assert_eq!(sanctum::bearer_token(&h("Foo Bearer 2|x")).as_deref(), Some("2|x"), "Bearer anywhere in the header");
    assert_eq!(sanctum::bearer_token(&h("Bearer a Bearer b")).as_deref(), Some("b"), "last occurrence wins");
    assert_eq!(sanctum::bearer_token(&h("Basic abc")), None);
    assert_eq!(sanctum::bearer_token(&headers(&[])), None);
}

// ---------------------------------------------------------------- (18) maintenance mode + flags

fn down_payload(extra: J) -> J {
    // Field set of `php artisan down`'s getDownFilePayload().
    with(json!({"except": [], "redirect": null, "retry": null, "refresh": null, "secret": null, "status": 503, "template": null}), extra)
}

async fn down_ls(payload: Option<J>) -> laneshift::Laneshift {
    let file = tmp("down");
    if let Some(p) = payload {
        std::fs::write(&file, serde_json::to_string_pretty(&p).unwrap()).unwrap();
    }
    ls(json!({"maintenance": {"file": file.display().to_string(), "bypass": true}})).await
}

#[tokio::test]
async fn maintenance_up_down_and_response_shape() {
    // Default config ignores `secret` (contract: bypass belongs to the proxy/PHP tier).
    let file = tmp("down");
    std::fs::write(&file, down_payload(json!({"secret": "s"})).to_string()).unwrap();
    let strict = ls(json!({"maintenance": {"file": file.display().to_string()}})).await;
    assert!(matches!(maintenance::check(&strict, "s", &HeaderMapExt::new()).await.unwrap(), Decision::Down { .. }));
    let none = HeaderMapExt::new();
    let up = down_ls(None).await;
    assert_eq!(maintenance::check(&up, "x", &none).await.unwrap(), Decision::Pass);

    let l = down_ls(Some(down_payload(json!({"retry": 60, "refresh": 15, "status": 503, "template": "<h1>Back soon</h1>", "except": ["status/*", "/ping"]})))).await;
    match maintenance::check(&l, "search", &none).await.unwrap() {
        Decision::Down { status, headers, body } => {
            assert_eq!((status, body.as_str()), (503, "<h1>Back soon</h1>"));
            assert_eq!(headers, vec![("Retry-After", "60".to_string()), ("Refresh", "15".to_string())]);
        }
        d => panic!("{d:?}"),
    }
    for ok in ["status/db", "ping", "/ping", "__laneshift/health"] {
        assert_eq!(maintenance::check(&l, ok, &none).await.unwrap(), Decision::Pass, "{ok}");
    }
    let l = down_ls(Some(down_payload(json!({"status": 429})))).await;
    assert!(matches!(maintenance::check(&l, "/", &none).await.unwrap(), Decision::Down { status: 429, ref body, .. } if body == "Service Unavailable"));
    let l = down_ls(Some(down_payload(json!({"redirect": "/maintenance"})))).await;
    assert_eq!(maintenance::check(&l, "search", &none).await.unwrap(), Decision::Redirect("/maintenance".into()));
    assert!(matches!(maintenance::check(&l, "maintenance", &none).await.unwrap(), Decision::Down { .. }), "no redirect loop");
}

struct HeaderMapExt;
impl HeaderMapExt {
    fn new() -> http::HeaderMap {
        http::HeaderMap::new()
    }
}

#[tokio::test]
async fn maintenance_secret_and_bypass_cookie_interop() {
    let secret = "open-sesame";
    let l = down_ls(Some(down_payload(json!({"secret": secret})))).await;
    // Visiting /<secret> hands out a cookie that PHP's MaintenanceModeBypassCookie::isValid accepts...
    let Decision::Bypass { set_cookie } = maintenance::check(&l, secret, &HeaderMapExt::new()).await.unwrap() else { panic!() };
    let value = set_cookie.strip_prefix("laravel_maintenance=").unwrap().split(';').next().unwrap();
    let r = php("down_cookie", json!({"secret": secret, "check": value}));
    assert_eq!(r["valid"], json!(true), "PHP accepts the Rust cookie");
    assert_eq!(php("down_cookie", json!({"secret": "other", "check": value}))["valid"], json!(false));
    // ...and a cookie PHP minted lets requests through in Rust.
    let from_php = php("down_cookie", json!({"secret": secret}))["cookie"].as_str().unwrap().to_string();
    let with_cookie = |v: &str| headers(&[("cookie", &format!("a=b; laravel_maintenance={}", v))]);
    assert_eq!(maintenance::check(&l, "search", &with_cookie(&from_php)).await.unwrap(), Decision::Pass);
    assert_eq!(maintenance::check(&l, "search", &with_cookie(value)).await.unwrap(), Decision::Pass);
    let tampered = format!("{}A", from_php.trim_end_matches('='));
    assert!(matches!(maintenance::check(&l, "search", &with_cookie(&tampered)).await.unwrap(), Decision::Down { .. }));
    // Expired: same cookie, clock 13 h later.
    let d = maintenance::load(&l).await.unwrap().unwrap();
    let later = chrono::Utc::now().timestamp() + 13 * 3600;
    assert!(matches!(maintenance::decide(&d, "search", &with_cookie(&from_php), later), Decision::Down { .. }));
}

#[tokio::test]
async fn maintenance_cache_driver_reads_what_php_stores() {
    let l = ls(json!({"maintenance": {"driver": "cache"}})).await;
    let b = with(base(&l), json!({"down_key": "illuminate:foundation:down"}));
    assert_eq!(maintenance::check(&l, "x", &HeaderMapExt::new()).await.unwrap(), Decision::Pass);
    php("down_cache", with(b.clone(), json!({"payload": down_payload(json!({"retry": 30, "template": "cache says down"}))})));
    match maintenance::check(&l, "x", &HeaderMapExt::new()).await.unwrap() {
        Decision::Down { headers, body, .. } => assert_eq!((body.as_str(), headers[0].1.as_str()), ("cache says down", "30")),
        d => panic!("{d:?}"),
    }
    php("down_cache_clear", b);
    assert_eq!(maintenance::check(&l, "x", &HeaderMapExt::new()).await.unwrap(), Decision::Pass);
}

#[tokio::test]
async fn feature_flags_read_the_shared_cache_entries() {
    let l = ls(json!({"redis": {"url": redis_url(), "prefix": format!("fl{}:", rid())}})).await;
    php("flags_set", json!({"redis": redis_url(), "redis_prefix": l.config().redis.prefix, "cache_prefix": l.config().cache.prefix, "flags": {
        "on": true, "off": false, "pct": 25, "zero": 0, "beta": "variant-b", "empty": "", "obj": {"users": [1, 2]}, "nul": null,
        // what Laneshift\Flags::set() stores
        "set_on": {"enabled": true, "percentage": 100, "users": [], "lanes": []},
        "set_off": {"enabled": false, "percentage": 100, "users": [], "lanes": []},
        "half": {"enabled": true, "percentage": 50, "users": [], "lanes": []},
        "php_only": {"enabled": true, "percentage": 100, "users": [], "lanes": ["php"]}}}));
    let f = l.flags().unwrap();
    // a bare number or string is not a flag to Laneshift\Flags::get(), so it is off (only a bool or an array counts)
    for (name, want) in [("on", true), ("off", false), ("pct", false), ("zero", false), ("beta", false), ("empty", false), ("obj", false), ("nul", false), ("missing", false),
        ("set_on", true), ("set_off", false), ("half", false), ("php_only", false)] {
        assert_eq!(f.active(name).await.unwrap(), want, "{name}");
    }
    // a 50% rollout reaches some users and not others; guests never
    let mut reached = 0;
    for user in 1..=40 {
        reached += f.active_for("half", user).await.unwrap() as i32;
    }
    assert!(reached > 0 && reached < 40, "{reached}");
    assert!(f.active_for("set_on", 1).await.unwrap() && !f.active_for("set_off", 1).await.unwrap());
    assert_eq!(f.value("beta").await.unwrap(), Some(json!("variant-b")));
    assert_eq!(f.value("obj").await.unwrap(), Some(json!({"users": [1, 2]})));
    assert_eq!(f.value("missing").await.unwrap(), None);
    assert_eq!(f.all().await.unwrap().len(), 12);
}

// ---------------------------------------------------------------- (13) tracing

#[test]
fn traceparent_parsing_follows_w3c() {
    let ok = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01";
    assert_eq!(trace::parse_traceparent(ok), Some(("4bf92f3577b34da6a3ce929d0e0e4736".into(), "00f067aa0ba902b7".into(), 1)));
    assert!(trace::parse_traceparent("01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00-extra").is_some(), "future versions may append");
    for bad in [
        "", "garbage", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
        "00-00000000000000000000000000000000-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
        "00-4bf92f3577b34da6a3ce929d0e0e473-00f067aa0ba902b7-01", "00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",
        "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7",
    ] {
        assert_eq!(trace::parse_traceparent(bad), None, "{bad}");
    }
}

#[test]
fn request_id_and_trace_propagate_and_logs_carry_the_id() {
    let h = headers(&[("x-laneshift-request-id", "req-abc-123"), ("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")]);
    let c = trace::TraceContext::from_headers(&h);
    assert_eq!((c.request_id.as_str(), c.trace_id.as_str(), c.parent_span_id.as_deref(), c.flags), ("req-abc-123", "4bf92f3577b34da6a3ce929d0e0e4736", Some("00f067aa0ba902b7"), 0));
    assert_ne!(c.span_id, "00f067aa0ba902b7", "this lane gets its own span");
    assert_eq!(c.traceparent(), format!("00-4bf92f3577b34da6a3ce929d0e0e4736-{}-00", c.span_id));
    let mut out = http::HeaderMap::new();
    c.child().inject(&mut out);
    assert_eq!(out["x-laneshift-request-id"], "req-abc-123");
    let (t, parent, _) = trace::parse_traceparent(out["traceparent"].to_str().unwrap()).unwrap();
    assert_eq!((t.as_str(), parent.as_str()), ("4bf92f3577b34da6a3ce929d0e0e4736", out["traceparent"].to_str().unwrap().split('-').nth(2).unwrap()));
    assert_ne!(parent, c.span_id, "outgoing call is a child span");

    // Malformed / hostile input: fresh ids, never an error.
    let n = trace::TraceContext::from_headers(&headers(&[("traceparent", "00-zz-zz-zz"), ("x-laneshift-request-id", "has space")]));
    assert!(n.parent_span_id.is_none() && n.trace_id.len() == 32 && n.span_id.len() == 16 && n.flags == 1);
    assert_eq!(uuid::Uuid::parse_str(&n.request_id).is_ok(), true, "bad id replaced with a uuid");
    assert_eq!(trace::TraceContext::from_headers(&http::HeaderMap::new()).parent_span_id, None);

    let r = trace::log("info", &c, "hello", json!({"path": "/x"}));
    assert_eq!((r["request_id"].as_str(), r["trace_id"].as_str(), r["lane"].as_str(), r["path"].as_str()), (Some("req-abc-123"), Some("4bf92f3577b34da6a3ce929d0e0e4736"), Some("rust"), Some("/x")));
    assert!(trace::recent_logs(Some("req-abc-123")).iter().any(|l| l["msg"] == "hello"));
}

#[tokio::test]
async fn otlp_export_posts_hex_ids_to_the_collector() {
    use tokio::io::{AsyncReadExt, AsyncWriteExt};
    let srv = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!("http://{}/v1/traces", srv.local_addr().unwrap());
    let got = tokio::spawn(async move {
        let (mut s, _) = srv.accept().await.unwrap();
        let mut buf = vec![];
        let mut chunk = [0u8; 4096];
        loop {
            let n = s.read(&mut chunk).await.unwrap();
            buf.extend_from_slice(&chunk[..n]);
            let text = String::from_utf8_lossy(&buf).to_string();
            if let Some((head, body)) = text.split_once("\r\n\r\n") {
                let len: usize = head.lines().find_map(|l| l.to_lowercase().strip_prefix("content-length: ").map(|v| v.trim().parse().unwrap())).unwrap();
                if body.len() >= len {
                    s.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}").await.unwrap();
                    return (head.to_string(), body.to_string());
                }
            }
        }
    });
    let ctx = trace::TraceContext::from_headers(&headers(&[("x-laneshift-request-id", "rid-otlp"), ("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")]));
    let span = trace::Span { ctx: ctx.clone(), name: "GET /search".into(), start_ns: 1_000, end_ns: 2_000, attrs: vec![("http.response.status_code".into(), "200".into())], error: false };
    trace::Otlp::new(&url, "laneshift-rust").unwrap().export(&[span]).await.unwrap();
    let (head, body) = got.await.unwrap();
    assert!(head.starts_with("POST /v1/traces HTTP/1.1") && head.to_lowercase().contains("content-type: application/json"));
    let j: J = serde_json::from_str(&body).unwrap();
    let s = &j["resourceSpans"][0]["scopeSpans"][0]["spans"][0];
    assert_eq!(s["traceId"], "4bf92f3577b34da6a3ce929d0e0e4736", "hex, not base64");
    assert_eq!((s["spanId"].as_str().unwrap().len(), &s["parentSpanId"]), (16, &json!("00f067aa0ba902b7")));
    assert_eq!((s["startTimeUnixNano"].as_str(), s["name"].as_str()), (Some("1000"), Some("GET /search")));
    assert!(s["attributes"].to_string().contains("rid-otlp"));
    assert_eq!(j["resourceSpans"][0]["resource"]["attributes"][0]["value"]["stringValue"], "laneshift-rust");
    // https is accepted; anything else is refused loudly instead of silently dropping spans.
    assert!(trace::Otlp::new("https://collector:4318/v1/traces", "x").is_ok());
    assert!(trace::Otlp::new("ftp://collector/v1/traces", "x").unwrap_err().to_string().contains("http"));
}

#[test]
fn otlp_headers_parse_like_the_otel_env_var() {
    assert_eq!(trace::parse_headers("x-api-key=abc, a = b=c ,junk,"), vec![("x-api-key".to_string(), "abc".to_string()), ("a".to_string(), "b=c".to_string())]);
}

#[tokio::test]
async fn otlp_sends_configured_headers() {
    use tokio::{io::{AsyncReadExt, AsyncWriteExt}, net::TcpListener};
    let l = TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!("http://{}/v1/traces", l.local_addr().unwrap());
    let got = tokio::spawn(async move {
        let (mut s, _) = l.accept().await.unwrap();
        let mut buf = vec![0u8; 8192];
        let n = s.read(&mut buf).await.unwrap();
        s.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}").await.unwrap();
        String::from_utf8_lossy(&buf[..n]).to_lowercase()
    });
    let ctx = trace::TraceContext::from_headers(&http::HeaderMap::new());
    let span = trace::Span { ctx, name: "x".into(), start_ns: 1, end_ns: 2, attrs: vec![], error: false };
    trace::Otlp::new(&url, "svc").unwrap().with_headers(trace::parse_headers("x-api-key=secret")).export(&[span]).await.unwrap();
    assert!(got.await.unwrap().contains("x-api-key: secret"));
}

#[test]
fn skip_list_has_the_health_probe_plus_extras_and_only_sampled_traces_export() {
    assert_eq!(trace::parse_skip_paths(None), vec!["/__laneshift/health"]);
    assert_eq!(trace::parse_skip_paths(Some(" /ping, ,/metrics")), vec!["/__laneshift/health", "/ping", "/metrics"]);
    let on = trace::TraceContext::from_headers(&headers(&[("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")]));
    let off = trace::TraceContext::from_headers(&headers(&[("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")]));
    assert!(on.sampled() && !off.sampled());
    assert!(trace::TraceContext::from_headers(&http::HeaderMap::new()).sampled(), "a new trace is sampled");
}

#[cfg(feature = "axum")]
mod axum_layers {
    use super::*;
    use axum::{body::Body, http::Request, middleware, routing::get, Extension, Router};
    use laneshift::axum_support::{maintenance_layer, trace_layer};
    use tower::ServiceExt;

    #[tokio::test]
    async fn trace_layer_echoes_ids_and_handlers_see_the_context() {
        let app = Router::new()
            .route("/x", get(|Extension(c): Extension<trace::TraceContext>| async move { c.trace_id }))
            .layer(middleware::from_fn(laneshift::axum_support::trace_layer));
        let req = Request::get("/x").header("x-laneshift-request-id", "rid-layer").header("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01").body(Body::empty()).unwrap();
        let res = app.oneshot(req).await.unwrap();
        assert_eq!(res.headers()["x-laneshift-request-id"], "rid-layer");
        assert!(res.headers()["traceparent"].to_str().unwrap().starts_with("00-4bf92f3577b34da6a3ce929d0e0e4736-"));
        let line = trace::recent_logs(Some("rid-layer")).pop().expect("one log line per request");
        assert_eq!((line["status"].as_i64(), line["path"].as_str(), line["parent_span_id"].as_str()), (Some(200), Some("/x"), Some("00f067aa0ba902b7")));
        let _ = trace_layer; // exported for from_fn
    }

    #[tokio::test]
    async fn trace_layer_skips_the_health_probe_but_still_echoes_ids() {
        let app = Router::new().route("/__laneshift/health", get(|| async { "ok" })).layer(middleware::from_fn(trace_layer));
        let req = Request::get("/__laneshift/health").header("x-laneshift-request-id", "rid-health").body(Body::empty()).unwrap();
        let res = app.oneshot(req).await.unwrap();
        assert_eq!(res.headers()["x-laneshift-request-id"], "rid-health");
        assert!(trace::recent_logs(Some("rid-health")).is_empty(), "no log line for a health probe");
    }

    #[tokio::test]
    async fn maintenance_layer_503s_with_laravel_headers_and_lets_health_through() {
        let l = down_ls(Some(down_payload(json!({"retry": 42, "template": "down!"})))).await;
        let app = Router::new().route("/x", get(|| async { "up" })).route("/__laneshift/health", get(|| async { "ok" }))
            .layer(middleware::from_fn_with_state(l, maintenance_layer));
        let res = app.clone().oneshot(Request::get("/x").body(Body::empty()).unwrap()).await.unwrap();
        assert_eq!((res.status().as_u16(), res.headers()["retry-after"].to_str().unwrap()), (503, "42"));
        assert_eq!(app.oneshot(Request::get("/__laneshift/health").body(Body::empty()).unwrap()).await.unwrap().status(), 200);
        let l = down_ls(Some(down_payload(json!({"status": 503})))).await;
        let app = Router::new().route("/x", get(|| async { "up" })).layer(middleware::from_fn_with_state(l, maintenance_layer));
        let res = app.oneshot(Request::get("/x").header("accept", "application/json").body(Body::empty()).unwrap()).await.unwrap();
        assert_eq!(res.headers()["content-type"], "application/json");
        let body = axum::body::to_bytes(res.into_body(), 1024).await.unwrap();
        assert_eq!(&body[..], br#"{"message":"Service Unavailable"}"#);
    }
}

#[tokio::test]
async fn sanctum_tokens_minted_by_rust_are_read_by_rust_php_and_go_and_revoked_ones_are_refused() {
    let (l, db, _t) = sanctum_fixture(json!({})).await;
    let user = r"Fixture\User";
    let (plain, tok) = l.create_token(user, 1, "from-rust", Some(&["read"]), None).await.unwrap();
    let (id, secret) = plain.split_once('|').unwrap();
    assert_eq!(id, tok.id.to_string());
    assert_eq!(secret.len(), 48, "40 random + 8 hex crc32b");
    assert!(secret[40..].bytes().all(|b| b.is_ascii_hexdigit()));
    assert_eq!((tok.user_id.as_deref(), tok.abilities.clone()), (Some("1"), vec!["read".to_string()]));

    // Rust reader, real Sanctum, and the Go reader all accept it.
    let found = sanctum::find_token(&l, &plain).await.unwrap().expect("rust reads its own token");
    assert_eq!((found.id, found.name.as_str(), found.can("read"), found.can("write")), (tok.id, "from-rust", true, false));
    assert_eq!(php("sanctum_check", json!({"db": db, "token": plain}))["id"], json!(tok.id));
    if let Ok(out) = std::process::Command::new("go").args(["test", "-count=1", "-run", "^TestSanctumAcceptsRustMintedToken$", "."])
        .current_dir(format!("{}/../../go", env!("CARGO_MANIFEST_DIR")))
        .env("LANESHIFT_RUST_TOKEN_DB", &db).env("LANESHIFT_RUST_TOKEN", &plain).output()
    {
        assert!(out.status.success(), "go reader: {}{}", String::from_utf8_lossy(&out.stdout), String::from_utf8_lossy(&out.stderr));
    }

    // Default abilities are ["*"]; an expiry in the past is refused.
    let (all, t2) = l.create_token(user, 2, "all", None, None).await.unwrap();
    assert!(t2.can("anything") && sanctum::find_token(&l, &all).await.unwrap().is_some());
    let past = chrono::Utc::now() - chrono::Duration::minutes(5);
    let (old, _) = l.create_token(user, 1, "old", None, Some(past)).await.unwrap();
    assert!(sanctum::find_token(&l, &old).await.unwrap().is_none());
    let (fresh, _) = l.create_token(user, 1, "fresh", None, Some(chrono::Utc::now() + chrono::Duration::hours(1))).await.unwrap();
    assert!(sanctum::find_token(&l, &fresh).await.unwrap().is_some());

    // Revoke one: refused by Rust and PHP, others untouched; revoking again reports false.
    assert!(l.revoke_token(tok.id).await.unwrap());
    assert!(!l.revoke_token(tok.id).await.unwrap());
    assert!(sanctum::find_token(&l, &plain).await.unwrap().is_none());
    assert!(php("sanctum_check", json!({"db": db, "token": plain})).is_null());
    assert!(sanctum::find_token(&l, &all).await.unwrap().is_some());

    // Revoke all of one owner: user 1 had "old" and "fresh" left plus the 3 seeded (fixture user 1: 3 tokens).
    let n = l.revoke_all_tokens(user, 1).await.unwrap();
    assert_eq!(n, 5, "3 seeded + old + fresh");
    assert!(sanctum::find_token(&l, &fresh).await.unwrap().is_none());
    assert!(sanctum::find_token(&l, &all).await.unwrap().is_some(), "user 2's token survives");
}
