//! Shared by the cross-language test files.
#![allow(dead_code)]
use laneshift::{Config, Laneshift};
use serde_json::{json, Value as J};
use std::{process::Command, sync::Once};

pub const KEY: &str = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=";
pub const OLD: &str = "base64:Hh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4=";

pub fn dir() -> String {
    format!("{}/tests/php", env!("CARGO_MANIFEST_DIR"))
}
pub fn redis_url() -> String {
    std::env::var("LANESHIFT_TEST_REDIS").unwrap_or_else(|_| "redis://127.0.0.1:6379/15".into())
}
pub fn rid() -> String {
    uuid_like()
}
pub fn uuid_like() -> String {
    (0..10).map(|_| (b'a' + rand_u8() % 26) as char).collect()
}
pub fn rand_u8() -> u8 {
    use std::time::{SystemTime, UNIX_EPOCH};
    static N: std::sync::atomic::AtomicU64 = std::sync::atomic::AtomicU64::new(0);
    let n = N.fetch_add(0x9E37_79B9, std::sync::atomic::Ordering::Relaxed) ^ SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos() as u64;
    (n.wrapping_mul(0x2545F4914F6CDD1D) >> 33) as u8
}

/// Run `laravel.php <cmd> <args>` and parse its JSON output.
pub fn php(cmd: &str, mut args: J) -> J {
    static INSTALL: Once = Once::new();
    INSTALL.call_once(|| {
        if !std::path::Path::new(&format!("{}/vendor/autoload.php", dir())).exists() {
            let ok = Command::new("composer").args(["install", "-q", "--no-interaction"]).current_dir(dir()).status().expect("composer");
            assert!(ok.success(), "composer install failed");
        }
    });
    if args.get("redis").is_none() {
        args["redis"] = redis_url().into();
    }
    let out = Command::new("php").arg(format!("{}/laravel.php", dir())).arg(cmd).arg(args.to_string()).output().expect("php");
    assert!(out.status.success(), "php {cmd} failed: {}{}", String::from_utf8_lossy(&out.stdout), String::from_utf8_lossy(&out.stderr));
    serde_json::from_slice(&out.stdout).unwrap_or_else(|e| panic!("php {cmd} bad json {e}: {}", String::from_utf8_lossy(&out.stdout)))
}

pub async fn ls(extra: J) -> Laneshift {
    let mut c = json!({"app_key": KEY, "redis": {"url": redis_url()}, "cache": {"prefix": format!("t{}_", rid())}});
    for (k, v) in extra.as_object().unwrap() {
        c[k] = v.clone();
    }
    Laneshift::connect(Config::from_json(&c.to_string()).unwrap()).await.unwrap()
}

pub fn headers(pairs: &[(&str, &str)]) -> http::HeaderMap {
    let mut h = http::HeaderMap::new();
    for (k, v) in pairs {
        h.insert(http::HeaderName::from_bytes(k.as_bytes()).unwrap(), v.parse().unwrap());
    }
    h
}

