//! Signing of absolute-url disks and CSRF on cookie auth. No PHP, Redis or network.
mod common;
use common::{headers, KEY};
use hmac::{Hmac, Mac};
use laneshift::{Config, Laneshift, Storage};
use serde_json::json;

#[test]
fn absolute_disk_url_signs_path_and_query_like_laravel() {
    let disk = json!({"driver": "local", "root": "/tmp", "url": "https://cdn.example.test/media"});
    let c = Config::from_json(&json!({"app_key": KEY, "disks": {"l": disk}}).to_string()).unwrap();
    let d = Storage::disk(&c, "l").unwrap();
    let url = d.temporary_url("a b.txt", 4_000_000_000).unwrap();
    let signed = "/media/a%20b.txt?expires=4000000000";
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(KEY.as_bytes()).unwrap();
    m.update(signed.as_bytes());
    let sig = hex::encode(m.finalize().into_bytes());
    assert_eq!(url, format!("https://cdn.example.test{signed}&signature={sig}"));
    d.verify_signed_url(&url).unwrap();
    // what a request handler has, and a link whose host is APP_URL (Laravel, Go)
    d.verify_signed_url(&format!("{signed}&signature={sig}")).unwrap();
    d.verify_signed_url(&format!("http://app.test{signed}&signature={sig}")).unwrap();
}

#[tokio::test]
async fn cookie_auth_on_unsafe_methods_needs_the_csrf_token() {
    const SID: &str = "0123456789012345678901234567890123456789";
    let dir = std::env::temp_dir().join(format!("ls-csrf-{}", common::rid()));
    std::fs::create_dir_all(&dir).unwrap();
    let data = json!({"_token": "tok", "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d": 7});
    std::fs::write(dir.join(SID), data.to_string()).unwrap();
    let c = json!({"app_key": KEY, "session": {"driver": "file", "files": dir}});
    let l = Laneshift::connect(Config::from_json(&c.to_string()).unwrap()).await.unwrap();
    let cookie = format!("laravel_session={}", l.encrypter().encrypt_cookie("laravel_session", SID).unwrap());

    let bare = headers(&[("cookie", &cookie)]);
    let user = |m: http::Method, h: http::HeaderMap| {
        let l = l.clone();
        async move { l.authenticate(&m, &h).await.unwrap().user_id().and_then(|u| u.parse::<i32>().ok()) }
    };
    assert_eq!(user(http::Method::GET, bare.clone()).await, Some(7));
    assert_eq!(user(http::Method::POST, bare).await, None, "cross-site POST must not be logged in");
    assert_eq!(user(http::Method::DELETE, headers(&[("cookie", &cookie), ("x-csrf-token", "wrong")])).await, None);
    assert_eq!(user(http::Method::POST, headers(&[("cookie", &cookie), ("x-csrf-token", "tok")])).await, Some(7));
    let xsrf = l.encrypter().encrypt_cookie("XSRF-TOKEN", "tok").unwrap();
    assert_eq!(user(http::Method::PUT, headers(&[("cookie", &cookie), ("x-xsrf-token", &xsrf)])).await, Some(7));
    std::fs::remove_dir_all(dir).unwrap();
}
