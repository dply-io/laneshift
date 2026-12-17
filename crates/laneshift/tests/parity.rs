//! Diffs the Rust lane against real Laravel 13.48. Cases and the oracle live in ../../tests/parity (run notes in oracle.php).
//! Needs PARITY_REDIS_PORT (a throwaway Redis, never your own).
use base64::{engine::general_purpose::STANDARD as B64, Engine};
use laneshift::{
    crypt::Cipher,
    queue::Job,
    ratelimit::{clean_key, named_key},
    resource::{cursor_paginate, paginate, simple_paginate, Cursor},
    Config, Crypt, Laneshift, Lock, Session, Signed, Validator, Value,
};
use serde_json::{json, Map, Value as J};
use std::{
    collections::BTreeMap,
    io::Write,
    process::{Command, Stdio},
    time::{Duration, SystemTime, UNIX_EPOCH},
};

const KEY32: &str = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=";
const OLD32: &str = "base64:Hh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4eHh4=";
const NOW: i64 = 1_800_000_000;

fn dir() -> String {
    format!("{}/../../tests/parity", env!("CARGO_MANIFEST_DIR"))
}
fn port() -> String {
    let p = std::env::var("PARITY_REDIS_PORT").expect("set PARITY_REDIS_PORT to a throwaway redis");
    assert_ne!(p, "6379", "not your own redis");
    p
}
fn run_id() -> String {
    format!("rs{}", SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos())
}

async fn ls(prefix: &str) -> Laneshift {
    let db = format!("sqlite://{}/out/rust.sqlite?mode=rwc", dir());
    let c = json!({"app_key": KEY32, "redis": {"url": format!("redis://127.0.0.1:{}/0", port()), "prefix": ""},
        "cache": {"prefix": prefix}, "database": {"url": db}, "session": {"driver": "redis"}});
    Laneshift::connect(Config::from_json(&c.to_string()).unwrap()).await.unwrap()
}

// ---- reporting ----

struct Area {
    name: &'static str,
    n: usize,
    bad: usize,
    kinds: BTreeMap<String, usize>,
}

impl Area {
    fn new(name: &'static str) -> Self {
        let _ = std::fs::create_dir_all(format!("{}/out", dir()));
        let _ = std::fs::remove_file(format!("{}/out/rust-{name}.jsonl", dir()));
        Area { name, n: 0, bad: 0, kinds: BTreeMap::new() }
    }
    fn check(&mut self, ok: bool, kind: impl Into<String>, id: impl Into<J>, input: impl Into<J>, php: impl Into<J>, got: impl Into<J>) {
        self.n += 1;
        if ok {
            return;
        }
        self.bad += 1;
        let kind = kind.into();
        *self.kinds.entry(kind.clone()).or_default() += 1;
        let cut = |v: J| {
            let s = v.to_string();
            match s.char_indices().nth(400) {
                Some((i, _)) => format!("{}...", &s[..i]),
                None => s,
            }
        };
        let line = json!({"lane": "rust", "area": self.name, "kind": kind, "id": id.into(), "input": cut(input.into()), "php": cut(php.into()), "got": cut(got.into())});
        let mut f = std::fs::OpenOptions::new().create(true).append(true).open(format!("{}/out/rust-{}.jsonl", dir(), self.name)).unwrap();
        writeln!(f, "{line}").unwrap();
    }
    fn done(self) {
        println!("{}: {} cases, {} mismatches {:?}", self.name, self.n, self.bad, self.kinds);
        assert_eq!(self.bad, 0, "{}: {} of {} cases differ from Laravel (tests/parity/out/rust-{}.jsonl)", self.name, self.bad, self.n, self.name);
    }
}

// ---- oracle ----

fn load(name: &str) -> Vec<J> {
    serde_json::from_slice(&std::fs::read(format!("{}/cases/{name}.json", dir())).unwrap()).unwrap()
}

fn run_php(args: &[String], stdin: &str) -> J {
    let mut c = Command::new("php").args(args).stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::piped()).spawn().expect("php");
    c.stdin.take().unwrap().write_all(stdin.as_bytes()).unwrap();
    let o = c.wait_with_output().unwrap();
    assert!(o.status.success(), "php {args:?}: {}{}", String::from_utf8_lossy(&o.stdout), String::from_utf8_lossy(&o.stderr));
    serde_json::from_slice(&o.stdout).unwrap_or_else(|e| panic!("php {args:?}: {e}: {}", String::from_utf8_lossy(&o.stdout)))
}
fn php(op: &str, input: J) -> J {
    run_php(&[format!("{}/oracle.php", dir()), op.into(), port()], &input.to_string())
}
/// tag(json_decode(s, true)): the PHP value a lane's JSON should arrive as.
fn php_decode(s: &str) -> J {
    run_php(&[format!("{}/decode.php", dir())], s)
}
fn s(v: &J) -> &str {
    v.as_str().unwrap_or("")
}
fn arr(v: &J) -> &[J] {
    v.as_array().map(Vec::as_slice).unwrap_or(&[])
}

// ---- tagged values (see oracle.php) ----

fn tstr(b: &[u8]) -> J {
    match std::str::from_utf8(b) {
        Ok(s) => json!({"s": s}),
        Err(_) => json!({"x": B64.encode(b)}),
    }
}
fn tag(v: &Value) -> J {
    match v {
        Value::Null => J::Null,
        Value::Bool(b) => J::Bool(*b),
        Value::Int(i) => json!({"i": i.to_string()}),
        Value::Float(f) => json!({"f": format!("{f:?}")}),
        Value::Str(b) => tstr(b),
        Value::Array(kv) => json!({"a": kv.iter().map(|(k, v)| json!([tag(k), tag(v)])).collect::<Vec<_>>()}),
        Value::Object { class, props } => json!({"o": class, "p": props.iter().map(|(k, v)| json!([{"s": k}, tag(v)])).collect::<Vec<_>>()}),
    }
}
fn untag(t: &J) -> Value {
    match t {
        J::Null => Value::Null,
        J::Bool(b) => Value::Bool(*b),
        _ if t.get("i").is_some() => Value::Int(s(&t["i"]).parse().unwrap()),
        _ if t.get("f").is_some() => Value::Float(match s(&t["f"]) {
            "NaN" => f64::NAN,
            "Inf" => f64::INFINITY,
            "-Inf" => f64::NEG_INFINITY,
            x => x.parse().unwrap(),
        }),
        _ if t.get("s").is_some() => Value::str(s(&t["s"])),
        _ if t.get("x").is_some() => Value::Str(B64.decode(s(&t["x"])).unwrap()),
        _ if t.get("o").is_some() => Value::Object {
            class: s(&t["o"]).into(),
            props: arr(&t["p"]).iter().map(|kv| (untag(&kv[0]).as_str().unwrap_or("").to_string(), untag(&kv[1]))).collect(),
        },
        _ => Value::Array(arr(&t["a"]).iter().map(|kv| (untag(&kv[0]), untag(&kv[1]))).collect()),
    }
}

/// Structural equality; {"f":..} compares as a float, non-integer JSON numbers by value.
fn same(a: &J, b: &J) -> bool {
    match (a, b) {
        (J::Object(x), J::Object(y)) => {
            if x.contains_key("f") && y.contains_key("f") {
                let p = |v: &J| s(v).parse::<f64>().unwrap_or(f64::NAN);
                let (f, g) = (p(&x["f"]), p(&y["f"]));
                return f.to_bits() == g.to_bits() || f.is_nan() && g.is_nan();
            }
            x.len() == y.len() && x.iter().all(|(k, v)| y.get(k).is_some_and(|w| same(v, w)))
        }
        (J::Array(x), J::Array(y)) => x.len() == y.len() && x.iter().zip(y).all(|(a, b)| same(a, b)),
        (J::Number(x), J::Number(y)) => x == y || (x.is_f64() || y.is_f64()) && x.as_f64() == y.as_f64(),
        _ => a == b,
    }
}
fn emptyish(v: &J) -> J {
    if v.as_object().is_some_and(Map::is_empty) {
        json!([])
    } else {
        v.clone()
    }
}

// ---- validation ----

#[tokio::test]
async fn parity_validation() {
    let mut a = Area::new("validation");
    for c in load("validation") {
        let input: J = serde_json::from_str(s(&c["input"])).unwrap();
        let rules: Vec<(String, String)> = c["rules"].as_object().unwrap().iter().map(|(k, v)| (k.clone(), s(v).to_string())).collect();
        let repro = json!({"input": c["input"], "rules": c["rules"]});
        let res = tokio::spawn(async move {
            match Validator::try_make(input, rules) {
                Ok(v) => v.validate().await.map_err(|e| Ok(e.to_json())),
                Err(e) => Err(Err(e)),
            }
        })
        .await;
        let pass = c["pass"].as_bool().unwrap();
        let id = c["id"].clone();
        match res {
            Err(e) => a.check(false, "panic", id, repro, pass, e.to_string()),
            Ok(Err(Err(e))) => a.check(false, "unsupported-rule", id, repro, pass, e),
            Ok(Ok(v)) if pass => {
                let want: J = serde_json::from_str(s(&c["validated"])).unwrap();
                a.check(same(&emptyish(&want), &emptyish(&v.0)), "validated-data", id, repro, want, v.0)
            }
            Ok(Ok(v)) => a.check(false, "lane-accepts-invalid", id, repro, c["errors"].clone(), v.0),
            Ok(Err(Ok(e))) if pass => a.check(false, "lane-rejects-valid", id, repro, "passes", e),
            Ok(Err(Ok(e))) => a.check(same(&emptyish(&c["errors"]), &emptyish(&e["errors"])), "messages", id, repro, c["errors"].clone(), e["errors"].clone()),
        }
    }
    a.done();
}

// ---- encryption ----

#[test]
fn parity_crypt() {
    let mut a = Area::new("crypt");
    let (mut back, mut backc) = (vec![], vec![]);
    for c in load("crypt") {
        let cipher = if s(&c["cipher"]).ends_with("GCM") { Cipher::Gcm } else { Cipher::Cbc };
        let previous: Vec<String> = if s(&c["kind"]) == "previous" { vec![OLD32.into()] } else { vec![] };
        let crypt = Crypt::new(s(&c["key"]), &previous, cipher).unwrap();
        let payload = s(&c["payload"]);
        let kind = s(&c["kind"]).to_string();
        let got: Result<J, String> = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| {
            if kind == "value" {
                crypt.decrypt(payload).map(|v| tag(&v)).map_err(|e| e.to_string())
            } else {
                crypt.decrypt_string_bytes(payload).map(|v| tag(&Value::Str(v))).map_err(|e| e.to_string())
            }
        }))
        .unwrap_or_else(|_| Err("panic".into()));
        let id = c["id"].clone();
        let repro = json!({"cipher": c["cipher"], "name": c["name"], "value": c["value"], "payload": payload});
        if got.as_ref().is_err_and(|e| e == "panic") {
            a.check(false, "panic", id, repro, c["ok"].clone(), "panic");
            continue;
        }
        if kind == "tamper" {
            let name = s(&c["name"]);
            match (c["ok"].as_bool().unwrap(), got) {
                (false, g) => a.check(g.is_err(), "tamper-accepted", id, repro, "DecryptException", g.unwrap_or_default()),
                (true, Err(e)) => a.check(false, format!("lane-rejects-valid-payload:{name}"), id, repro, c["value"].clone(), e),
                (true, Ok(g)) => a.check(same(&c["value"], &g), format!("value:{name}"), id, repro, c["value"].clone(), g),
            }
            continue;
        }
        match got {
            Err(e) => {
                a.check(false, "decrypt-php-payload", id, repro, c["value"].clone(), e);
                continue;
            }
            Ok(g) => a.check(same(&c["value"], &g), "decrypt-php-value", id, repro, c["value"].clone(), g),
        }
        let v = untag(&c["value"]);
        let enc = if kind == "value" {
            crypt.encrypt(&v)
        } else {
            match v.as_str() {
                Some(t) => crypt.encrypt_string(t),
                None => continue,
            }
        };
        back.push(json!({"key": c["key"], "cipher": c["cipher"], "payload": enc.unwrap(), "string": kind != "value"}));
        backc.push(c);
    }
    let res = php("decrypt", J::Array(back));
    for (r, c) in arr(&res).iter().zip(backc) {
        a.check(r["ok"] == true && same(&c["value"], &r["value"]), "php-reads-rust", c["id"].clone(), json!({"cipher": c["cipher"], "value": c["value"]}), c["value"].clone(), json!([r["value"], r["error"]]));
    }
    a.done();
}

// ---- signed URLs ----

#[test]
fn parity_signed() {
    let mut a = Area::new("signed");
    let (mut made, mut madec) = (vec![], vec![]);
    for c in load("signed") {
        let previous: Vec<String> = arr(&c["previous"]).iter().map(|p| s(p).into()).collect();
        let signed = Signed::new(KEY32, &previous);
        let absolute = c["absolute"].as_bool().unwrap();
        let id = c["id"].clone();
        if s(&c["kind"]) == "make" {
            let exp = c["expires"].as_i64();
            let got = if absolute { signed.make(s(&c["input"]), exp) } else { signed.make_relative(s(&c["input"]), exp) };
            if got == s(&c["url"]) {
                a.n += 1;
                continue;
            }
            let full = if absolute { got.clone() } else { format!("https://app.test{got}") };
            made.push(json!({"url": full, "absolute": absolute}));
            madec.push((c, got));
            continue;
        }
        let ignore: Vec<&str> = arr(&c["ignore"]).iter().map(s).collect();
        let res = signed.check(s(&c["url"]), &ignore, absolute, NOW);
        let valid = c["valid"].as_bool().unwrap();
        let kind = if valid { "lane-rejects-valid:" } else { "lane-accepts-invalid:" };
        a.check(res.is_ok() == valid, format!("{kind}{}", s(&c["name"])), id, json!({"url": c["url"], "absolute": absolute, "ignore": ignore}), valid, format!("{res:?}"));
    }
    let ok = php("verify", J::Array(made));
    for (v, (c, got)) in arr(&ok).iter().zip(madec) {
        let kind = if *v == true { "url-bytes-differ-php-accepts" } else { "php-rejects-rust-url" };
        a.check(false, kind, c["id"].clone(), json!({"input": c["input"], "expires": c["expires"], "absolute": c["absolute"]}), c["url"].clone(), got);
    }
    a.done();
}

// ---- cache ----

/// Redis stores numbers bare, so PHP reads them back as numeric strings: a lane's int or float is the same value only
/// if it prints as that very string.
fn php_same(php: &J, got: &J) -> bool {
    if let (Some(p), Some(n)) = (php.get("s"), got.get("i").or_else(|| got.get("f"))) {
        return p == n;
    }
    same(php, got)
}

#[tokio::test]
async fn parity_cache() {
    let mut a = Area::new("cache");
    let cases = load("cache");
    let items: Vec<J> = cases.iter().map(|c| json!({"key": c["key"], "value": c["value"]})).collect();
    let run = run_id();
    let (pp, rp) = (format!("{run}php:"), format!("{run}rs:"));
    let raw_php = php("cache_put", json!({"prefix": pp, "items": items}));
    let php_read = php("cache_get", json!({"prefix": pp, "items": items}));
    let reader = ls(&pp).await.cache().unwrap();
    let writer = ls(&rp).await.cache().unwrap();
    let (mut written, mut idx) = (vec![], vec![]);
    for (i, c) in cases.iter().enumerate() {
        let key = s(&c["key"]);
        let want = &php_read[i]["value"];
        let repro = json!({"key": key, "value": c["value"]});
        let got = reader.get(key).await.map(|v| v.map(|v| tag(&v))).map_err(|e| e.to_string());
        a.check(got.as_ref().is_ok_and(|g| g.as_ref().is_some_and(|g| php_same(want, g))), "read-php-value", c["id"].clone(), repro.clone(), want.clone(), format!("{got:?}"));
        // `put` has no "forever": Laravel's Cache::forever has no Rust equivalent, so use a long ttl
        match writer.put(key, &untag(&c["value"]), Duration::from_secs(3600)).await {
            Err(e) => a.check(false, "write-error", c["id"].clone(), repro, "stored", e.to_string()),
            Ok(()) => {
                written.push(items[i].clone());
                idx.push(i);
            }
        }
    }
    let back = php("cache_get", json!({"prefix": rp, "items": written}));
    for (j, r) in arr(&back).iter().enumerate() {
        let i = idx[j];
        let c = &cases[i];
        let repro = json!({"key": c["key"], "value": c["value"]});
        let ok = r.get("error").is_none() && same(&php_read[i]["value"], &r["value"]);
        a.check(ok, "php-reads-rust", c["id"].clone(), repro.clone(), php_read[i]["value"].clone(), json!([r["value"], r["error"]]));
        if ok {
            let want = B64.decode(s(&raw_php[i])).unwrap();
            let got = B64.decode(s(&r["raw"])).unwrap();
            a.check(want == got, "stored-bytes-differ", c["id"].clone(), repro, String::from_utf8_lossy(&want).into_owned(), String::from_utf8_lossy(&got).into_owned());
        }
    }
    a.done();
}

fn cache_script() -> Vec<(&'static str, String, J, i64)> {
    let st = |v: &str| json!({"s": v});
    let i = |v: i64| json!({"i": v.to_string()});
    let mut out = vec![];
    for (n, v) in [i(1), i(0), i(-5), st("10"), st("abc"), st("1.5"), J::Null, json!(false), json!(true), json!({"a": []})].into_iter().enumerate() {
        let k = format!("s{n}");
        let mut add = |op: &'static str, k: &str, a: J, t: i64| out.push((op, k.to_string(), a, t));
        add("add", &k, v.clone(), 100);
        add("add", &k, i(99), 100);
        add("get", &k, J::Null, 0);
        add("increment", &k, i(3), 0);
        add("get", &k, J::Null, 0);
        add("forget", &k, J::Null, 0);
        add("forget", &k, J::Null, 0);
        add("increment", &k, i(2), 0);
        add("put", &k, v.clone(), 0);
        add("get", &k, J::Null, 0);
        add("add", &format!("{k}z"), v.clone(), 0);
        add("get", &format!("{k}z"), J::Null, 0);
        add("put", &format!("{k}t"), v.clone(), 50);
    }
    out
}

#[tokio::test]
async fn parity_cache_ops() {
    let mut a = Area::new("cache-ops");
    let steps = cache_script();
    let run = run_id();
    let ops: Vec<J> = steps.iter().map(|(o, k, v, t)| json!([o, k, v, t])).collect();
    let want = php("cache_op", json!({"prefix": format!("{run}php:"), "ops": ops}));
    let l = ls(&format!("{run}rs:")).await;
    let c = l.cache().unwrap();
    let mut conn = redis::Client::open(format!("redis://127.0.0.1:{}/0", port())).unwrap().get_multiplexed_async_connection().await.unwrap();
    for (n, (op, k, v, t)) in steps.iter().enumerate() {
        let ttl = Duration::from_secs(*t as u64);
        let res: Result<J, String> = async {
            Ok(match *op {
                "add" => J::Bool(c.add(k, &untag(v), ttl).await?),
                "put" => {
                    c.put(k, &untag(v), ttl).await?;
                    J::Bool(true)
                }
                "increment" => tag(&Value::Int(c.increment(k, untag(v).as_i64().unwrap()).await?)),
                "get" => c.get(k).await?.map(|v| tag(&v)).unwrap_or(J::Null),
                _ => J::Bool(c.forget(k).await?),
            })
        }
        .await
        .map_err(|e: laneshift::Error| e.to_string());
        let left: i64 = redis::cmd("TTL").arg(format!("{run}rs:{k}")).query_async(&mut conn).await.unwrap();
        let w = &want[n];
        let wt = w["ttl"].as_i64().unwrap();
        let werr = w["error"] == true;
        let ok = res.is_err() == werr && (werr || res.as_ref().is_ok_and(|g| php_same(&w["result"], g))) && (left == wt || left > 0 && wt > 0 && (left - wt).abs() <= 2);
        a.check(ok, *op, n, json!({"op": op, "key": k, "arg": v, "ttl": t}), json!([w["result"], werr, wt]), format!("{res:?} ttl={left}"));
    }
    a.done();
}

// ---- locks ----

#[tokio::test]
async fn parity_locks() {
    let mut a = Area::new("locks");
    let run = run_id();
    let mix = format!("{run}mix:");
    let cache = ls(&mix).await.cache().unwrap();
    let mut conn = redis::Client::open(format!("redis://127.0.0.1:{}/0", port())).unwrap().get_multiplexed_async_connection().await.unwrap();
    for (n, name) in ["l", "é😀", "a b", "", "x:y", "{t}", "nl\n", "0"].iter().enumerate() {
        for secs in [30u64, 0] {
            for first in ["php", "rust"] {
                let key = format!("{name}{secs}{first}");
                let repro = json!({"name": key, "seconds": secs, "first": first});
                let lock = |op: &str, owner: &str| php("lock", json!({"prefix": mix, "ops": [[op, key, owner, secs]]}))[0].clone();
                if first == "php" {
                    a.check(lock("acquire", "php-owner")["ok"] == true, "php-acquire", n, repro.clone(), true, false);
                    let g = Lock::acquire(&cache, &key, Duration::from_secs(secs)).await.unwrap();
                    a.check(g.is_none(), "rust-takes-php-lock", n, repro.clone(), false, g.is_some());
                    lock("release", "php-owner");
                } else {
                    let g = Lock::acquire(&cache, &key, Duration::from_secs(secs)).await.unwrap().expect("free lock");
                    tokio::time::sleep(Duration::from_millis(20)).await;
                    let ttl: i64 = redis::cmd("TTL").arg(format!("{mix}{key}")).query_async(&mut conn).await.unwrap();
                    // Laravel: seconds 0 is a lock without expiry (ttl -1)
                    let want_ok = if secs == 0 { ttl == -1 } else { (ttl - secs as i64).abs() <= 2 };
                    a.check(want_ok, "lock-ttl", n, repro.clone(), if secs == 0 { -1 } else { secs as i64 }, ttl);
                    let p = lock("acquire", "php-owner");
                    a.check(p["ok"] == false, "php-takes-rust-lock", n, repro.clone(), false, p["ok"].clone());
                    let owner = g.owner().to_string();
                    if secs != 0 {
                        let r = lock("release", &owner);
                        a.check(r["ok"] == true, "php-restores-rust-lock", n, repro.clone(), true, r["ok"].clone());
                        drop(g);
                    } else {
                        let _ = g.release().await;
                        lock("release", "php-owner");
                    }
                }
                let _: () = redis::cmd("DEL").arg(format!("{mix}{key}")).query_async(&mut conn).await.unwrap();
            }
        }
    }
    a.done();
}

// ---- rate limiter ----

#[test]
fn parity_rate_keys() {
    let mut a = Area::new("ratekeys");
    for c in load("ratekeys") {
        let k = B64.decode(s(&c["key"])).unwrap();
        let w = B64.decode(s(&c["clean"])).unwrap();
        // &str cannot hold invalid UTF-8, so those keys cannot reach the Rust lane
        let Ok(k) = std::str::from_utf8(&k) else { continue };
        let g = clean_key(k);
        a.check(g.as_bytes() == w, "clean-key", c["id"].clone(), k, String::from_utf8_lossy(&w).into_owned(), g);
    }
    for (name, key) in [("api", "1"), ("é", "😀"), ("", ""), ("uploads", "1.2.3.4")] {
        let want = run_php(&["-r".into(), "echo json_encode(md5(stream_get_contents(STDIN)));".into()], &format!("{name}{key}"));
        a.check(named_key(name, key) == s(&want), "named-key", 0, json!([name, key]), want, named_key(name, key));
    }
    a.done();
}

fn rate_script() -> Vec<(&'static str, String, i64, i64)> {
    let mut out = vec![];
    for (i, k) in ["login:a@b.com|1.2.3.4", "é<>&\"'", "😀", "", "k k", "UPPER", "&amp;", "0"].iter().enumerate() {
        for max in [0i64, 1, 3, -1] {
            let kk = format!("{k}/{max}");
            let d = [60i64, 120, 3600, 0][i % 4];
            let mut add = |op: &'static str, n: i64, d: i64| out.push((op, kk.clone(), n, d));
            add("attempts", 0, 0);
            add("tooMany", max, 0);
            add("remaining", max, 0);
            add("availableIn", 0, 0);
            for _ in 0..3 {
                add("hit", 0, d);
                add("tooMany", max, 0);
                add("remaining", max, 0);
            }
            add("availableIn", 0, 0);
            add("increment", 5, d);
            add("increment", -20, d);
            add("attempts", 0, 0);
            add("remaining", max, 0);
            add("reset", 0, 0);
            add("tooMany", max, 0);
            add("increment", 0, d);
            add("clear", 0, 0);
            add("availableIn", 0, 0);
        }
    }
    out
}

#[tokio::test]
async fn parity_rate_ops() {
    let mut a = Area::new("rate-ops");
    let steps = rate_script();
    let run = run_id();
    let ops: Vec<J> = steps.iter().map(|(o, k, n, d)| json!([o, B64.encode(k), n, d])).collect();
    let want = php("rate", json!({"prefix": format!("{run}php:"), "ops": ops}));
    let l = ls(&format!("{run}rs:")).await.rate_limiter().unwrap();
    for (i, (op, k, n, d)) in steps.iter().enumerate() {
        let d = Duration::from_secs(*d as u64);
        let res: laneshift::Result<J> = async {
            Ok(match *op {
                "hit" => l.hit(k, d).await?.into(),
                "increment" => l.increment(k, d, *n).await?.into(),
                "attempts" => l.attempts(k).await?.into(),
                "tooMany" => l.too_many_attempts(k, *n).await?.into(),
                "remaining" => l.remaining(k, *n).await?.into(),
                "availableIn" => l.available_in(k).await?.into(),
                "clear" => {
                    l.clear(k).await?;
                    J::Null
                }
                _ => {
                    l.reset_attempts(k).await?;
                    "-".into()
                }
            })
        }
        .await;
        let w = &want[i];
        let ok = res.as_ref().is_ok_and(|g| {
            *op == "reset" || same(w, g) || *op == "availableIn" && w.as_i64().is_some_and(|x| x > 0 && (x - g.as_i64().unwrap_or(-99)).abs() <= 3)
        });
        a.check(ok, *op, i, json!([op, k, n, d.as_secs()]), w.clone(), format!("{:?}", res.map(|v| v.to_string())));
    }
    a.done();
}

// ---- queue ----

const QUEUE_DATA: &[&str] = &[
    r#"{}"#, r#"[]"#, r#"{"a":1}"#, r#"[1,2,3]"#, r#"{"a":{}}"#, r#"{"a":[]}"#, r#"{"f":1.0}"#, r#"{"f":1.5}"#, r#"{"f":-0.0}"#, r#"{"f":0.1}"#, r#"{"f":1e25}"#,
    r#"{"n":9223372036854775807}"#, r#"{"n":-9223372036854775808}"#, r#"{"n":9007199254740993}"#, r#"{"u":18446744073709551615}"#,
    r#"{"s":""}"#, r#"{"s":"é😀 日本"}"#, r#"{"s":"a\u0000b"}"#, r#"{"s":" <>&/\"\\"}"#, r#"{"n":null,"t":true,"f":false}"#, r#"{"0":"a","1":"b"}"#, r#"{"1":"x","0":"y"}"#,
    r#"{"01":"x","1":"y"}"#, r#"{"-1":1}"#, r#"{"":1}"#, r#"[null]"#, r#"[[]]"#, r#"[{}]"#, r#"[[1,[2,[3,[4]]]]]"#, r#"{"d":"2024-02-30T25:00:00+14:00"}"#, r#"{"z":1,"a":2}"#,
    r#"{"9223372036854775808":1}"#, r#"{"big":[1e3,100.0,10]}"#, "null", "true", "5", "1.5", r#""str""#, r#""""#,
];

async fn work(l: &Laneshift, queue: &str) -> (laneshift::Result<bool>, Option<Job>) {
    let seen = std::sync::Arc::new(std::sync::Mutex::new(None));
    let s2 = seen.clone();
    let r = l.queue().unwrap().work_once(queue, move |j| {
        *s2.lock().unwrap() = Some(j);
        async { Ok(()) }
    })
    .await;
    let j = seen.lock().unwrap().take();
    (r, j)
}

#[tokio::test]
async fn parity_queue_rust_to_php() {
    let mut a = Area::new("queue-rust-to-php");
    let l = ls("q:").await;
    let q = l.queue().unwrap();
    let mut conn = redis::Client::open(format!("redis://127.0.0.1:{}/0", port())).unwrap().get_multiplexed_async_connection().await.unwrap();
    for (i, d) in QUEUE_DATA.iter().enumerate() {
        let name = format!("{}-{i}", run_id());
        let data: J = serde_json::from_str(d).unwrap();
        let id = q.push(&name, "Name é/", "h", &data, None).await.unwrap();
        if i == 0 {
            let n: i64 = redis::cmd("LLEN").arg(format!("queues:{name}:notify")).query_async(&mut conn).await.unwrap();
            a.check(n == 1, "no-notify-entry", i, d.to_string(), 1, n);
        }
        let r = php("queue_pop", json!({"queue": name, "n": 1}))[0].clone();
        let want = php_decode(d);
        // RunLaneJob::handle uses `payload ?: args`
        let got = if r["payload"] == json!({"a": []}) { &r["args"] } else { &r["payload"] };
        let ok = r["ok"] == true && r["uuid"] == id.as_str() && r["lane"] == "rust" && r["handler"] == "h" && r["attempts"] == 1 && same(&want, got);
        a.check(ok, "php-reads-rust", i, d.to_string(), want, json!([got, r["error"]]));
    }
    a.done();
}

#[tokio::test]
async fn parity_queue_php_to_rust() {
    let mut a = Area::new("queue-php-to-rust");
    let l = ls("q:").await;
    for (i, d) in QUEUE_DATA.iter().enumerate() {
        let item = php_decode(d);
        if item.get("a").is_none() {
            continue; // RunLaneJob takes arrays only
        }
        let name = format!("{}-{i}", run_id());
        let res = php("queue_push", json!({"queue": name, "lane": "rust", "items": [item]}))[0].clone();
        if res["ok"] != true {
            continue;
        }
        let want: J = serde_json::from_str(s(&res["json"])).unwrap();
        let (r, j) = work(&l, &name).await;
        let got = j.as_ref().map(|j| j.args.clone()).unwrap_or_else(|| "handler not run".into());
        let ok = r.is_ok() && j.as_ref().is_some_and(|j| j.handler == "h") && same(&emptyish(&want), &emptyish(&got));
        a.check(ok, "rust-reads-php", i, d.to_string(), want, json!([got, format!("{r:?}")]));
    }
    a.done();
}

#[tokio::test]
async fn parity_queue_rust_to_rust() {
    let mut a = Area::new("queue-rust-to-rust");
    let l = ls("q:").await;
    for (i, d) in QUEUE_DATA.iter().enumerate() {
        let name = format!("{}-{i}", run_id());
        let data: J = serde_json::from_str(d).unwrap();
        l.queue().unwrap().push(&name, "n", "h", &data, None).await.unwrap();
        let (r, j) = work(&l, &name).await;
        let got = j.as_ref().map(|j| j.args.clone()).unwrap_or_else(|| "handler not run".into());
        a.check(r.is_ok() && j.is_some() && same(&data, &got), "args-changed", i, d.to_string(), data.clone(), json!([got, format!("{r:?}")]));
    }
    a.done();
}

// ---- resources and pagination ----

fn first_diff(a: &J, b: &J, at: String) -> String {
    if let (J::Object(x), J::Object(y)) = (a, b) {
        for k in x.keys().chain(y.keys()) {
            let (p, q) = (x.get(k).unwrap_or(&J::Null), y.get(k).unwrap_or(&J::Null));
            if !same(p, q) || x.contains_key(k) != y.contains_key(k) {
                return first_diff(p, q, format!("{at}.{k}"));
            }
        }
    }
    if let (J::Array(x), J::Array(y)) = (a, b) {
        if x.len() == y.len() {
            if let Some((p, q)) = x.iter().zip(y).find(|(p, q)| !same(p, q)) {
                return first_diff(p, q, format!("{at}[]"));
            }
        }
    }
    at
}

#[test]
fn parity_resource() {
    let mut a = Area::new("resource");
    let items = |n: i64| (1..=n).map(|i| json!({"id": i, "name": format!("n{i} é/<&>")})).collect::<Vec<_>>();
    for c in load("resource") {
        let kind = s(&c["kind"]).to_string();
        let id = c["id"].clone();
        if kind == "decode" {
            let got = Cursor::decode(s(&c["encoded"])).map(|cur| {
                let params = Value::Array(cur.params.iter().map(|(k, v)| (Value::str(k), v.into())).collect());
                json!({"next": cur.points_to_next, "params": tag(&params)})
            });
            let got = got.unwrap_or(J::Null);
            a.check(same(&c["decoded"], &got), "cursor-decode", id, c["encoded"].clone(), c["decoded"].clone(), got);
            continue;
        }
        let query: Vec<(&str, &str)> = arr(&c["query"]).iter().map(|p| (s(&p[0]), s(&p[1]))).collect();
        let path = s(&c["path"]);
        let n = |k: &str| c[k].as_i64().unwrap_or(0);
        let got = std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| match kind.as_str() {
            "length" => paginate(items(n("items")), n("total"), n("per"), n("page"), path, &query),
            "simple" => simple_paginate(items(n("items")), n("per"), n("page"), path, &query),
            _ => {
                let rows: Vec<J> = serde_json::from_str(s(&c["rows"])).unwrap();
                let cur = c["cursor"].as_str().map(|x| Cursor::decode(x).expect("cannot decode Laravel cursor"));
                cursor_paginate(rows, n("per"), cur.as_ref(), &["created_at", "id"], path, &query)
            }
        }));
        let got = got.unwrap_or_else(|_| "panic".into());
        let want: J = serde_json::from_str(s(&c["json"])).unwrap();
        let ok = same(&want, &got);
        let k = if ok { kind } else { format!("{kind}:{}", first_diff(&want, &got, String::new())) };
        let mut repro = c.clone();
        repro.as_object_mut().unwrap().remove("json");
        a.check(ok, k, id, repro, want, got);
    }
    a.done();
}

// ---- sessions ----

/// Arrays as key->value maps: a JSON session loses list-ness in any language.
fn canon(t: &J) -> J {
    let pairs = t.get("a").or_else(|| t.get("p"));
    let Some(l) = pairs.and_then(J::as_array) else { return t.clone() };
    let mut out: Map<String, J> = l
        .iter()
        .map(|kv| {
            let k = kv[0].get("s").or_else(|| kv[0].get("i")).map(s).unwrap_or("").to_string();
            (k, canon(&kv[1]))
        })
        .collect();
    if let Some(c) = t.get("o").filter(|c| *c != "stdClass") {
        out.insert("__class".into(), c.clone());
    }
    J::Object(out)
}

#[tokio::test]
async fn parity_sessions() {
    let mut areas = vec![];
    for (name, serialization) in [("session-php", "php"), ("session-json", "json")] {
        let mut a = Area::new(name);
        let prefix = format!("{}:", run_id());
        let cases = php("sessions", json!({"prefix": prefix, "serialization": serialization}));
        let l = ls(&prefix).await;
        for c in arr(&cases) {
            let mut h = http::HeaderMap::new();
            h.insert("cookie", format!("laravel_session={}", s(&c["cookie"])).parse().unwrap());
            let id = c["i"].clone();
            let sess = match Session::load(&l, &h).await {
                Ok(x) if x.exists => x,
                other => {
                    let got = match other {
                        Ok(_) => "guest".to_string(),
                        Err(e) => e.to_string(),
                    };
                    a.check(false, "load-error", id, c["all"].clone(), "session", got);
                    continue;
                }
            };
            let want = canon(&c["all"]);
            let want = want.as_object().cloned().unwrap_or_default();
            let got: Map<String, J> = want.keys().map(|k| (k.clone(), sess.get(k).map(|v| canon(&tag(v))).unwrap_or("MISSING".into()))).collect();
            let (want, got) = (J::Object(want), J::Object(got));
            a.check(same(&want, &got), "data", id.clone(), c["all"].clone(), want, got);
            let user = &c["user"];
            let plain = user.get("i").or_else(|| user.get("s")).map(s);
            // a float, bool, "" or array id names somebody only through the users table, which this config has not
            // (tests/session_id_types.rs covers that lookup against real PHP): here it is a guest
            let authed = plain.is_some_and(|p| !p.is_empty());
            let got_user = sess.user_id.clone();
            let kind = if authed && sess.user_id.is_none() { "logged-in-user-is-guest" } else { "user-id" };
            a.check(sess.user_id.is_some() == authed && (!authed || got_user.as_deref() == plain), kind, id.clone(), user.clone(), user.clone(), json!(got_user));
            a.check(sess.csrf_token.as_deref() == c["token"].as_str(), "csrf-token", id, c["all"].clone(), c["token"].clone(), json!(sess.csrf_token));
        }
        areas.push(a);
    }
    let failed: Vec<String> = areas
        .into_iter()
        .filter_map(|a| {
            println!("{}: {} cases, {} mismatches {:?}", a.name, a.n, a.bad, a.kinds);
            (a.bad > 0).then(|| format!("{}: {} of {}", a.name, a.bad, a.n))
        })
        .collect();
    assert!(failed.is_empty(), "{failed:?}");
}

// ---- feature flags ----

#[tokio::test]
async fn parity_flags() {
    let mut a = Area::new("flags");
    let cases = load("flags");
    let prefix = format!("{}:", run_id());
    let items: Vec<J> = cases.iter().map(|c| json!({"key": format!("laneshift:feature:{}", s(&c["name"])), "value": c["flag"]})).collect();
    php("cache_put", json!({"prefix": prefix, "items": items}));
    let f = ls(&prefix).await.flags().unwrap();
    for c in cases {
        let name = s(&c["name"]);
        for (u, want) in c["on"]["rust"].as_object().unwrap() {
            // active_for takes an i64, so string ids cannot be asked about
            let res = match u.as_str() {
                "-" => f.active(name).await,
                _ => match u[1..].parse::<i64>() {
                    Ok(id) => f.active_for(name, id).await,
                    Err(_) => continue,
                },
            };
            let want = want.as_bool().unwrap();
            let kind = if want { "off-in-rust-on-in-php" } else { "on-in-rust-off-in-php" };
            a.check(res.as_ref().is_ok_and(|g| *g == want), kind, c["id"].clone(), json!({"flag": c["flag"], "user": u}), want, format!("{res:?}"));
        }
    }
    a.done();
}
