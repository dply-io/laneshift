//! The file and cookie session stores (and `session.encrypt`) against real Laravel.
mod common;
use common::*;
use laneshift::{
    inertia::{InertiaResponse, SessionState},
    Laneshift, Session,
};
use serde_json::{json, Value as J};

const NAME: &str = "laravel_session";

struct Case {
    ls: Laneshift,
    args: J,
    id: String,
    cookies: String,
}

/// A PHP request writes a session with flash data, through Laravel's own handler for `driver`.
async fn case(driver: &str, serialization: &str, encrypt: bool, cipher: &str) -> Case {
    let dir = std::env::temp_dir().join(format!("laneshift-sess-{}", rid()));
    std::fs::create_dir_all(&dir).unwrap();
    let ls = ls(json!({"cipher": cipher, "session": {"driver": driver, "encrypt": encrypt, "files": dir, "lifetime": 120}})).await;
    let args = json!({"driver": driver, "name": NAME, "key": KEY, "cipher": cipher, "dir": dir, "encrypt": encrypt,
        "serialization": serialization, "cache_prefix": ls.config().cache.prefix, "token": "tok", "user": 7, "flashed": true});
    let out = php("store_write", args.clone());
    let cookies = out["cookies"].as_object().unwrap().iter().map(|(k, v)| format!("{k}={}", v.as_str().unwrap())).collect::<Vec<_>>().join("; ");
    Case { ls, args, id: out["session_id"].as_str().unwrap().into(), cookies }
}

fn flash() -> SessionState {
    SessionState {
        errors: vec![("default".into(), vec![("name".into(), vec!["Required.".into()])])],
        old: json!({"name": "x"}).as_object().unwrap().clone(),
        flash: json!({"toast": "hi"}).as_object().unwrap().clone(),
        ..Default::default()
    }
}

#[tokio::test]
async fn read_age_and_write_like_laravel() {
    for driver in ["file", "cookie", "redis"] {
        for (serialization, encrypt, cipher) in [("php", false, "AES-256-CBC"), ("json", false, "AES-256-CBC"), ("php", true, "AES-256-CBC"), ("json", true, "AES-256-GCM")] {
            let what = format!("{driver} {serialization} encrypt={encrypt} {cipher}");
            let c = case(driver, serialization, encrypt, cipher).await;
            let h = headers(&[("cookie", &c.cookies)]);
            let s = Session::load(&c.ls, &h).await.unwrap();
            assert_eq!((s.exists, s.user_id.as_deref(), s.csrf_token.as_deref()), (true, Some("7"), Some("tok")), "{what}");
            assert_eq!(s.get("status").and_then(|v| v.as_str()), Some("saved"), "{what}");

            // the lane's request: age the flash data, then flash its own for the next one
            let (s, st) = SessionState::read(&c.ls, &h).await.unwrap();
            let mut res = InertiaResponse::new(302, "");
            res.previous_url = Some(("http://app.test/from-lane".into(), None));
            flash().flash_to(&c.ls, &s, &mut res).await.unwrap();
            st.commit_to(&c.ls, &s, &mut res).await.unwrap();

            let mut args = c.args.clone();
            args["id"] = c.id.clone().into();
            let set: Vec<_> = res.headers.get_all("set-cookie").iter().collect();
            assert_eq!(set.len(), usize::from(driver == "cookie"), "{what}: one Set-Cookie for the cookie store only");
            if let Some(v) = set.first() {
                args["set_cookie"] = v.to_str().unwrap().into();
            }
            let php = php("store_read", args);
            assert_eq!(php["user"], 7, "{what}");
            assert_eq!(php["previous"], "http://app.test/from-lane", "{what}");
            assert_eq!(php["token"], "tok", "{what}");
            assert_eq!(php["errors"], json!({"name": ["Required."]}), "{what}");
            assert_eq!(php["old"], json!({"name": "x"}), "{what}");
            assert_eq!(php["flash"], json!({"toast": "hi"}), "{what}");
            // PHP's flash was for the lane's request: gone, as after a PHP request
            assert_eq!(php["status"], J::Null, "{what}");
            if driver == "cookie" {
                let a = &php["cookie"];
                assert_eq!(a["name"], c.id.as_str(), "{what}");
                assert_eq!((&a["path"], &a["http_only"], &a["secure"], &a["same_site"]), (&json!("/"), &json!(true), &json!(false), &json!("lax")), "{what}");
                assert!(a["max_age"].as_i64().unwrap() > 7100, "{what}");
            }
        }
    }
}

#[tokio::test]
async fn expired_missing_and_tampered_sessions_are_guests() {
    let c = case("file", "php", false, "AES-256-CBC").await;
    let h = headers(&[("cookie", &c.cookies)]);
    let path = std::path::Path::new(&c.ls.config().session.files).join(&c.id);
    let old = std::time::SystemTime::now() - std::time::Duration::from_secs(121 * 60);
    std::fs::File::options().write(true).open(&path).unwrap().set_modified(old).unwrap();
    assert!(!Session::load(&c.ls, &h).await.unwrap().exists, "expired");
    std::fs::remove_file(&path).unwrap();
    assert!(!Session::load(&c.ls, &h).await.unwrap().exists, "logged out");
    assert!(flash().write_flash(&c.ls, &c.id).await.is_err(), "a destroyed session is not recreated");
    assert!(!path.exists());
    let e = flash().write_flash(&c.ls, "../../etc/passwd").await.unwrap_err();
    assert!(e.to_string().contains("not a session id"), "{e}");

    let c = case("cookie", "php", false, "AES-256-CBC").await;
    let only_id = c.cookies.split("; ").find(|p| p.starts_with(NAME)).unwrap();
    assert!(!Session::load(&c.ls, &headers(&[("cookie", only_id)])).await.unwrap().exists, "no data cookie");
    let forged = format!("{only_id}; {}=garbage", c.id);
    assert!(!Session::load(&c.ls, &headers(&[("cookie", &forged)])).await.unwrap().exists);
}

#[tokio::test]
async fn a_files_directory_the_lane_cannot_see_is_an_error_not_a_guest() {
    let c = case("file", "php", false, "AES-256-CBC").await;
    std::fs::remove_dir_all(&c.ls.config().session.files).unwrap();
    let e = Session::load(&c.ls, &headers(&[("cookie", &c.cookies)])).await.unwrap_err();
    assert!(e.to_string().contains("filesystem"), "{e}");
}

#[tokio::test]
async fn the_lottery_sweeps_only_expired_session_files() {
    let dir = std::env::temp_dir().join(format!("laneshift-gc-{}", rid()));
    std::fs::create_dir_all(&dir).unwrap();
    let old = std::time::SystemTime::now() - std::time::Duration::from_secs(121 * 60);
    let (expired, live, other) = (dir.join("a".repeat(40)), dir.join("b".repeat(40)), dir.join(".gitignore"));
    for p in [&expired, &live, &other] {
        std::fs::write(p, "x").unwrap();
    }
    for p in [&expired, &other] {
        std::fs::File::options().write(true).open(p).unwrap().set_modified(old).unwrap();
    }
    let l = ls(json!({"session": {"driver": "file", "files": dir, "lottery": [1, 1]}})).await;
    let id = l.encrypter().encrypt_cookie(NAME, &"c".repeat(40)).unwrap();
    Session::load(&l, &headers(&[("cookie", &format!("{NAME}={id}"))])).await.unwrap();
    for _ in 0..100 {
        if !expired.exists() {
            break;
        }
        tokio::time::sleep(std::time::Duration::from_millis(20)).await;
    }
    assert!(!expired.exists() && live.exists() && other.exists());
}
