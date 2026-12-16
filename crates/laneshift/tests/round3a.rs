//! Round 3 (features 24-27) against real Illuminate output: signed URLs, Crypt, Hash, validation, resources.
mod common;
use common::*;
use laneshift::{crypt::Cipher, resource, Crypt, Hash, Signed, SignedError, Validator, Value};
use serde_json::{json, Value as J};
use std::process::Command;

/// `tests/php/r3a.php <cmd> <json>` -> (stdout line 1 as JSON, optional line 2 raw).
fn php3(cmd: &str, args: J) -> (J, String) {
    static INSTALLED: std::sync::Once = std::sync::Once::new();
    INSTALLED.call_once(|| {
        let _ = php("cache_get", json!({"key": KEY, "cache_prefix": "x", "k": "x"})); // runs `composer install` if needed
    });
    let out = Command::new("php").arg(format!("{}/r3a.php", dir())).arg(cmd).arg(args.to_string()).output().expect("php");
    assert!(out.status.success(), "php {cmd}: {}{}", String::from_utf8_lossy(&out.stdout), String::from_utf8_lossy(&out.stderr));
    let s = String::from_utf8(out.stdout).unwrap();
    let (a, b) = s.split_once('\n').unwrap_or((&s, ""));
    (serde_json::from_str(a).unwrap_or_else(|e| panic!("{cmd} bad json {e}: {s}")), b.to_string())
}
fn p(cmd: &str, args: J) -> J {
    php3(cmd, args).0
}

// ------------------------------------------------------------------ 24 signed URLs

fn key_json() -> J {
    json!(KEY)
}

#[test]
fn signed_urls_match_signed_route_byte_for_byte() {
    let s = Signed::new(KEY, &[]);
    for (params, query, expires) in [
        (json!({"id": 7, "z": "a b", "dl": 1}), "z=a%20b&dl=1", Some(2_000_000_000)),
        (json!({"id": 7}), "", None),
        (json!({"id": 7, "q": "é&=/"}), "q=%C3%A9%26%3D%2F", Some(1_900_000_000)),
    ] {
        let from_php = p("signed_make", json!({"key": KEY, "params": params, "expires": expires})).as_str().unwrap().to_string();
        let base = if query.is_empty() { "http://app.test/files/7".to_string() } else { format!("http://app.test/files/7?{query}") };
        assert_eq!(s.make(&base, expires), from_php);
        // and PHP's own URL verifies in Rust (ignoring the expiry clock via check())
        assert_eq!(s.check(&from_php, &[], true, 1_000), Ok(()));
    }
}

#[test]
fn signed_verify_agrees_with_has_valid_signature() {
    let s = Signed::new(KEY, &[OLD.to_string()]);
    let url = p("signed_make", json!({"key": KEY, "params": {"id": 3, "a": "b"}, "expires": 2_000_000_000})).as_str().unwrap().to_string();
    let relative = p("signed_make", json!({"key": KEY, "params": {"id": 3}, "expires": 2_000_000_000, "relative": true})).as_str().unwrap().to_string();
    let old = p("signed_make", json!({"key": OLD, "params": {"id": 3}})).as_str().unwrap().to_string();
    let tampered = url.replace("a=b", "a=c");
    let extra = format!("{url}&utm=1");
    let no_sig = "http://app.test/files/3".to_string();
    let cases: Vec<(String, bool, Vec<&str>, i64)> = vec![
        (url.clone(), true, vec![], 1_500_000_000),
        (url.clone(), true, vec![], 2_100_000_000), // expired
        (tampered, true, vec![], 1_500_000_000),
        (extra.clone(), true, vec![], 1_500_000_000),
        (extra, true, vec!["utm"], 1_500_000_000),
        (relative.clone(), false, vec![], 1_500_000_000),
        (relative.clone(), false, vec![], 2_100_000_000),
        (relative.replace("/files/3", "/files/4"), false, vec![], 1_500_000_000),
        (old, true, vec![], 1_500_000_000), // signed with APP_PREVIOUS_KEYS
        (no_sig, true, vec![], 1_500_000_000),
        (format!("{url}/"), true, vec![], 1_500_000_000),
    ];
    for (u, abs, ignore, now) in cases {
        let r = p("signed_check", json!({"key": KEY, "previous": [OLD], "url": u, "ignore": ignore, "relative": !abs, "now": now}));
        let (correct, fresh) = (r[0].as_bool().unwrap(), r[1].as_bool().unwrap());
        let want = if !correct { Err(SignedError::Invalid) } else if !fresh { Err(SignedError::Expired) } else { Ok(()) };
        assert_eq!(s.check(&u, &ignore, abs, now), want, "{u} now={now} relative={}", !abs);
    }
    let _ = key_json();
}

#[test]
fn signed_relative_make_verifies_in_php() {
    let s = Signed::new(KEY, &[]);
    let url = s.make_relative("/files/9?b=2&a=1", Some(2_000_000_000));
    assert!(url.starts_with("/files/9?a=1&b=2&expires=2000000000&signature="), "{url}");
    let r = p("signed_check", json!({"key": KEY, "url": format!("http://app.test{url}"), "relative": true, "now": 1_500_000_000}));
    assert_eq!(r, json!([true, true]));
}

// ------------------------------------------------------------------ 25 Crypt + Hash

#[test]
fn crypt_round_trips_with_php_both_ways() {
    for (name, c) in [("AES-256-CBC", Cipher::Cbc), ("AES-256-GCM", Cipher::Gcm)] {
        let crypt = Crypt::new(KEY, &[], c).unwrap();
        for v in [json!("héllo"), json!(42), json!({"a": [1, 2], "b": "x"}), json!(true)] {
            let payload = p("crypt_encrypt", json!({"key": KEY, "cipher": name, "value": v})).as_str().unwrap().to_string();
            assert_eq!(crypt.decrypt(&payload).unwrap().to_json(), v, "{name} php->rust {v}");
            let ours = crypt.encrypt(&Value::from(&v)).unwrap();
            assert_eq!(p("crypt_decrypt", json!({"key": KEY, "cipher": name, "payload": ours})), v, "{name} rust->php {v}");
        }
        let payload = p("crypt_encrypt", json!({"key": KEY, "cipher": name, "value": "plain text", "serialize": false})).as_str().unwrap().to_string();
        assert_eq!(crypt.decrypt_string(&payload).unwrap(), "plain text");
        let ours = crypt.encrypt_string("plain text").unwrap();
        assert_eq!(p("crypt_decrypt", json!({"key": KEY, "cipher": name, "payload": ours, "unserialize": false})), json!("plain text"));
        assert!(crypt.decrypt(&ours.replace(&ours[..6], "AAAAAA")).is_err());
    }
    // previous keys still decrypt
    let old = p("crypt_encrypt", json!({"key": OLD, "value": "rotated"})).as_str().unwrap().to_string();
    assert_eq!(Crypt::new(KEY, &[OLD.to_string()], Cipher::Cbc).unwrap().decrypt(&old).unwrap().to_json(), json!("rotated"));
    assert!(Crypt::new(KEY, &[], Cipher::Cbc).unwrap().decrypt(&old).is_err());
}

#[test]
fn hash_is_interchangeable_with_password_hash() {
    let ours = Hash::make_with_cost("s3cr3t", 4).unwrap();
    assert!(ours.starts_with("$2y$04$"));
    assert!(p("hash_check", json!({"plain": "s3cr3t", "hashed": ours}))["check"].as_bool().unwrap());
    assert!(!p("hash_check", json!({"plain": "nope", "hashed": ours}))["check"].as_bool().unwrap());
    for driver in ["bcrypt", "argon2id"] {
        let theirs = p("hash_make", json!({"plain": "pässword", "driver": driver, "cost": 5})).as_str().unwrap().to_string();
        assert!(Hash::check("pässword", &theirs), "{driver}");
        assert!(!Hash::check("password", &theirs), "{driver}");
    }
    let theirs = p("hash_make", json!({"plain": "x", "cost": 4})).as_str().unwrap().to_string();
    for prefix in ["$2a$", "$2b$"] {
        assert!(Hash::check("x", &theirs.replacen("$2y$", prefix, 1)), "{prefix}");
    }
    assert!(!Hash::check("x", "") && !Hash::check("x", "plaintext") && !Hash::check("x", "$argon2id$garbage"));
    // needs_rehash agrees with PHP's password_needs_rehash for the cost
    let argon = p("hash_make", json!({"plain": "x", "driver": "argon2id"})).as_str().unwrap().to_string();
    for (h, cost) in [(ours.clone(), 4), (ours.clone(), 12), (argon, 12), ("junk".into(), 12)] {
        let want = p("hash_check", json!({"plain": "x", "hashed": h, "cost": cost}))["needs_rehash"].as_bool().unwrap();
        assert_eq!(Hash::needs_rehash_with_cost(&h, cost), want, "{h} cost {cost}");
    }
}

// ------------------------------------------------------------------ 26 validation

async fn run_cases(cases: Vec<(J, J)>, ls: Option<&laneshift::Laneshift>, db: &str) {
    let php_cases: Vec<J> = cases.iter().map(|(i, r)| json!({"input": i, "rules": r})).collect();
    let want = p("validate", json!({"cases": php_cases, "db": db}));
    for (n, (input, rules)) in cases.into_iter().enumerate() {
        let pairs: Vec<(String, String)> = rules.as_object().unwrap().iter().map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string())).collect();
        let mut v = Validator::make(input.clone(), pairs);
        if let Some(ls) = ls {
            v = v.with_db(ls);
        }
        let got = match v.validate().await {
            Ok(ok) => json!({"ok": true, "validated": ok.0}),
            Err(e) => {
                let j = e.to_json();
                json!({"ok": false, "message": j["message"], "errors": j["errors"]})
            }
        };
        // compare with key order (Laravel reports errors in rule order)
        assert_eq!(got.to_string(), want[n].to_string(), "case {n}: input={input} rules={rules}");
    }
}

#[tokio::test]
async fn validation_matches_the_real_validator() {
    let cases: Vec<(J, J)> = vec![
        (json!({}), json!({"email": "required|email", "name": "required|string|min:3"})),
        (json!({"email": "a@b.co", "name": "Al"}), json!({"email": "required|email", "name": "required|string|min:3"})),
        (json!({"email": "no", "name": "Alice", "extra": 1}), json!({"email": "required|email", "name": "required|string|min:3"})),
        (json!({"age": "17"}), json!({"age": "required|integer|min:18"})),
        (json!({"age": 17}), json!({"age": "integer|between:18,65"})),
        (json!({"age": "70"}), json!({"age": "numeric|between:18,65"})),
        (json!({"age": "5"}), json!({"age": "integer|max:3"})),
        (json!({"name": "ab"}), json!({"name": "string|min:3|max:5"})),
        (json!({"name": "abcdefg"}), json!({"name": "string|min:3|max:5"})),
        (json!({"name": "abcdefg"}), json!({"name": "string|size:5"})),
        (json!({"name": "日本語"}), json!({"name": "string|size:3"})),
        (json!({"tags": ["a"]}), json!({"tags": "array|min:2"})),
        (json!({"tags": [1, 2, 3]}), json!({"tags": "array|max:2"})),
        (json!({"tags": [1, 2, 3]}), json!({"tags": "array|between:1,2"})),
        (json!({"tags": [1, 2]}), json!({"tags": "array|size:3"})),
        (json!({"role": "root"}), json!({"role": "in:admin,user"})),
        (json!({"role": "admin"}), json!({"role": "required|in:admin,user"})),
        (json!({"role": "admin"}), json!({"role": "not_in:admin,user"})),
        (json!({"n": 1}), json!({"n": "in:1,2"})),
        (json!({"pw": "a", "pw_confirmation": "b"}), json!({"pw": "required|confirmed"})),
        (json!({"pw": "a", "pw_confirmation": "a"}), json!({"pw": "required|confirmed"})),
        (json!({"pw": "a"}), json!({"pw": "confirmed"})),
        (json!({"a": "x", "b": "x"}), json!({"a": "same:b", "b": "different:a"})),
        (json!({"a": "x", "b": "y"}), json!({"a": "same:b", "b": "different:a"})),
        (json!({"first_name": "x"}), json!({"first_name": "same:last_name"})),
        (json!({"tos": "no"}), json!({"tos": "accepted"})),
        (json!({"tos": "yes"}), json!({"tos": "accepted"})),
        (json!({}), json!({"tos": "accepted"})),
        (json!({"tos": true}), json!({"tos": "accepted"})),
        (json!({"zip": "1234"}), json!({"zip": "digits:5"})),
        (json!({"zip": "12345"}), json!({"zip": "digits:5"})),
        (json!({"zip": 12345}), json!({"zip": "digits:5"})),
        (json!({"code": "AB-12"}), json!({"code": "regex:/^[A-Z]{2}-\\d{2}$/"})),
        (json!({"code": "ab-12"}), json!({"code": "regex:/^[A-Z]{2}-\\d{2}$/"})),
        (json!({"code": "ab-12"}), json!({"code": "regex:/^[A-Z]{2}-\\d{2}$/i"})),
        (json!({"nick": null}), json!({"nick": "nullable|string|min:3"})),
        (json!({"nick": null}), json!({"nick": "string|min:3"})),
        (json!({"nick": ""}), json!({"nick": "nullable|min:3"})),
        (json!({"nick": ""}), json!({"nick": "required|string"})),
        (json!({"nick": "  "}), json!({"nick": "required"})),
        (json!({"nick": null}), json!({"nick": "required|string"})),
        (json!({"nick": []}), json!({"nick": "required"})),
        (json!({}), json!({"nick": "sometimes|required|min:3"})),
        (json!({"nick": "a"}), json!({"nick": "sometimes|required|min:3"})),
        (json!({}), json!({"nick": "string|min:3"})),
        (json!({"firstName": ""}), json!({"firstName": "required"})),
        (json!({"user_name": ""}), json!({"user_name": "required|min:3"})),
        (json!({"a": "", "b": 1, "c": []}), json!({"a": "required|string", "b": "required|string", "c": "required|array|min:1"})),
        (json!({"items": [{"qty": 1}, {"qty": "x"}, {}]}), json!({"items": "required|array", "items.*.qty": "required|integer|min:1"})),
        (json!({"items": [{"qty": 2, "junk": 1}], "name": "n", "extra": 2}), json!({"items": "array", "items.*.qty": "integer", "name": "required"})),
        (json!({"items": [{"qty": 0}]}), json!({"items.*.qty": "required|min:1", "name": "required"})),
        (json!({"items": []}), json!({"items": "required"})),
        (json!({"items": []}), json!({"items.*.qty": "required"})),
        (json!({}), json!({"items.*.qty": "required"})),
        (json!({"a": {"b": {"c": ""}}}), json!({"a.b.c": "required"})),
        (json!({"a": {"b": {"c": "x"}}, "d": 1}), json!({"a.b.c": "required|string"})),
        (json!({"rows": [{"pw": "a", "pw_confirmation": "b"}]}), json!({"rows.*.pw": "confirmed"})),
        (json!({"x": "1"}), json!({"x": "boolean"})),
        (json!({"x": "yes"}), json!({"x": "boolean"})),
        (json!({"x": 2}), json!({"x": "boolean"})),
        (json!({"x": false}), json!({"x": "boolean"})),
        (json!({"x": "abc1"}), json!({"x": "alpha"})),
        (json!({"x": "abc-1"}), json!({"x": "alpha_num"})),
        (json!({"x": "ab c"}), json!({"x": "alpha_dash"})),
        (json!({"x": "ab_c-1"}), json!({"x": "alpha_dash"})),
        (json!({"x": 12}), json!({"x": "alpha_num|string"})),
    ];
    run_cases(cases, None, ":memory:").await;
}

/// Value-by-value checks of the pickier rules (email, url, date, uuid, integer, numeric, boolean).
#[tokio::test]
async fn validation_formats_match_the_real_validator() {
    let emails = ["a@b.co", "a@b", "user+tag@example.com", "a.b@c.d.e", ".a@b.co", "a..b@c.co", "a@-b.co", "a@b-.co", "a b@c.co", "@b.co", "a@", "a@b@c.co",
        "a@[127.0.0.1]", "a@[999.1.1.1]", "\"quoted\"@x.co", "ünï@x.co", "a@ünï.co", "x@y.z ", "a@b..co", "a@localhost", "plain", "o'neil@x.co", "a@1.2.3.4", "very.long.local.part.that.is.fine@sub.domain.example.org"];
    let urls = ["https://example.com", "http://localhost:8080/path?x=1#f", "ftp://x.org/a", "example.com", "http://", "http://exa mple.com", "//x.com", "https://a.b/c d", "mailto:a@b.co",
        "http://user:pw@host.com/", "http://127.0.0.1:3000", "http://[::1]/", "https://例え.jp/パス", "http://a_b.com", "javascript:alert(1)", "http://-x.com", "https://x.com/a%20b", "HTTPS://X.COM", "ws://x.io/s", "http://x.com:abc"];
    let dates = ["2024-02-28", "2024-02-30", "2024-13-01", "garbage", "2024-02-28 12:00:00", "2024-02-28T12:00:00Z", "2024-02-28T12:00:00+02:00", "02/28/2024", "28-02-2024", "2024/02/28", "now", "tomorrow", "", "1 January 2024", "Feb 28, 2024", "20240228", "12:30"];
    let uuids = ["123e4567-e89b-12d3-a456-426614174000", "123E4567-E89B-12D3-A456-426614174000", "not-a-uuid", "123e4567e89b12d3a456426614174000", "123e4567-e89b-12d3-a456-42661417400", "00000000-0000-0000-0000-000000000000"];
    let ints = [json!(5), json!("5"), json!("-5"), json!("+5"), json!("05"), json!(" 5 "), json!("5.0"), json!(5.0), json!(5.5), json!("abc"), json!(true), json!(false), json!("9223372036854775808"), json!("0"), json!("-0"), json!("1e3")];
    let nums = [json!(5), json!("5"), json!("5.5"), json!(" 5"), json!("5 "), json!("1e3"), json!(".5"), json!("5."), json!("0x1A"), json!("abc"), json!(true), json!("-"), json!("+1.5e-3"), json!("")];
    let mut cases: Vec<(J, J)> = vec![];
    for (rule, vals) in [
        ("email", emails.iter().map(|s| json!(s)).collect::<Vec<_>>()),
        ("url", urls.iter().map(|s| json!(s)).collect()),
        ("date", dates.iter().map(|s| json!(s)).collect()),
        ("uuid", uuids.iter().map(|s| json!(s)).collect()),
        ("integer", ints.to_vec()),
        ("numeric", nums.to_vec()),
        ("string|email", vec![json!(5), json!(null), json!([1])]),
    ] {
        for v in vals {
            cases.push((json!({"v": v}), json!({"v": rule})));
        }
    }
    // keep only the values both sides were designed to agree on; print every disagreement at once
    let php_cases: Vec<J> = cases.iter().map(|(i, r)| json!({"input": i, "rules": r})).collect();
    let want = p("validate", json!({"cases": php_cases}));
    let mut bad = vec![];
    for (n, (input, rules)) in cases.iter().enumerate() {
        let got = Validator::make(input.clone(), [("v", rules["v"].as_str().unwrap())]).validate().await.is_ok();
        if got != want[n]["ok"].as_bool().unwrap() {
            bad.push(format!("{} -> {input}: rust ok={got}, laravel ok={}", rules["v"], want[n]["ok"]));
        }
    }
    assert!(bad.is_empty(), "disagreements with Laravel:\n{}", bad.join("\n"));
}

#[tokio::test]
async fn validation_exists_and_unique_use_the_database() {
    let path = std::env::temp_dir().join(format!("laneshift-r3a-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let url = format!("sqlite://{}", path.display());
    let l = ls(json!({"database": {"url": url}})).await;
    let pool = l.db().unwrap();
    for q in ["CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT, code TEXT)", "INSERT INTO users VALUES (1,'a@x.co','A1'),(2,'b@x.co','B2'),(3,'c@x.co','C3')"] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(pool).await.unwrap();
    }
    let db = path.to_str().unwrap();
    let cases: Vec<(J, J)> = vec![
        (json!({"email": "a@x.co"}), json!({"email": "unique:users"})),
        (json!({"email": "new@x.co"}), json!({"email": "unique:users"})),
        (json!({"email": "a@x.co"}), json!({"email": "unique:users,email,1"})),
        (json!({"email": "a@x.co"}), json!({"email": "unique:users,email,2"})),
        (json!({"mail": "a@x.co"}), json!({"mail": "unique:users,email"})),
        (json!({"id": 1}), json!({"id": "exists:users,id"})),
        (json!({"id": 99}), json!({"id": "exists:users,id"})),
        (json!({"id": "2"}), json!({"id": "exists:users,id"})),
        (json!({"email": "b@x.co"}), json!({"email": "exists:users"})),
        (json!({"email": "zz@x.co"}), json!({"email": "exists:users"})),
        (json!({"ids": [1, 2]}), json!({"ids": "array", "ids.*": "exists:users,id"})),
        (json!({"ids": [1, 99]}), json!({"ids": "array", "ids.*": "exists:users,id"})),
        (json!({"code": "A1"}), json!({"code": "unique:users,code,NULL,id"})),
        (json!({"code": "A1"}), json!({"code": "unique:users,code,1,id"})),
    ];
    run_cases(cases, Some(&l), db).await;
    let _ = std::fs::remove_file(path);
}

#[tokio::test]
async fn validation_422_body_shape() {
    let e = Validator::make(json!({}), [("email", "required|email"), ("name", "required")]).validate().await.unwrap_err();
    assert_eq!(
        e.to_json().to_string(),
        r#"{"message":"The email field is required. (and 1 more error)","errors":{"email":["The email field is required."],"name":["The name field is required."]}}"#
    );
    assert_eq!(laneshift::ValidationErrors::STATUS, 422);
}

// ------------------------------------------------------------------ 27 resources + pagination

fn items(a: i64, b: i64) -> Vec<J> {
    (a..=b).map(|i| json!({"id": i, "name": format!("n{i}")})).collect()
}

fn compare(kind: J, rust: J) {
    let (v, raw) = php3("paginate", kind.clone());
    assert_eq!(rust, v, "{kind}");
    // exact bytes, key order included (PHP escapes slashes; compare through our own re-encoding)
    assert_eq!(serde_json::to_string(&rust).unwrap(), serde_json::to_string(&serde_json::from_str::<J>(&raw).unwrap()).unwrap(), "{kind}");
}

#[test]
fn resources_and_length_aware_pagination_match_laravel() {
    let (v, raw) = php3("resource", json!({"item": {"a": 1}, "items": items(1, 2)}));
    assert_eq!(resource::Resource::make(json!({"a": 1})), v);
    assert_eq!(serde_json::to_string(&resource::Resource::collection(items(1, 2))).unwrap(), raw.trim());
    // first, middle, last, empty, and large page counts (the "..." window), with and without a query / full URL path
    for (total, per, page, path, query) in [
        (47, 5, 3, "http://x.test/api/products", vec![("q", "lamp")]),
        (47, 5, 1, "/api/products", vec![]),
        (47, 5, 10, "/api/products", vec![]),
        (0, 5, 1, "/api/products", vec![]),
        (1000, 10, 1, "/api/products", vec![]),
        (1000, 10, 6, "/api/products", vec![]),
        (1000, 10, 7, "/api/products", vec![]),
        (1000, 10, 8, "/api/products", vec![]),
        (1000, 10, 50, "/api/products", vec![]),
        (1000, 10, 93, "/api/products", vec![]),
        (1000, 10, 94, "/api/products", vec![]),
        (1000, 10, 100, "/api/products", vec![]),
        (131, 10, 8, "/api/products", vec![]),
        (131, 10, 7, "/p?x=1", vec![]),
        (47, 5, 2, "/api/products", vec![("q", "a b&c"), ("page", "9"), ("sort", "é")]),
    ] {
        let n = if total == 0 { 0 } else { 5.min(total) };
        let rows = items(1, n);
        let rust = resource::paginate(rows.clone(), total, per, page, path, &query);
        let q: serde_json::Map<String, J> = query.iter().map(|(k, v)| (k.to_string(), json!(v))).collect();
        compare(json!({"kind": "length", "items": rows, "total": total, "per_page": per, "page": page, "path": path, "query": q}), rust);
    }
}

#[test]
fn simple_pagination_matches_laravel() {
    for (n, per, page, query) in [(6, 5, 2, vec![("q", "lamp")]), (5, 5, 1, vec![]), (3, 5, 1, vec![]), (0, 5, 4, vec![]), (6, 5, 1, vec![])] {
        let rows = items(1, n);
        // Paginator::__construct trims to per_page and sets hasMore from the extra row
        let rust = resource::simple_paginate(rows.clone(), per, page, "/api/products", &query);
        let q: serde_json::Map<String, J> = query.iter().map(|(k, v)| (k.to_string(), json!(v))).collect();
        compare(json!({"kind": "simple", "items": rows, "per_page": per, "page": page, "path": "/api/products", "query": q}), rust);
    }
}

#[test]
fn cursor_pagination_matches_laravel_and_cursors_round_trip() {
    let path = "/api/products";
    // first page (no cursor), more rows exist
    let rows = items(1, 6);
    compare(json!({"kind": "cursor", "items": rows, "per_page": 5, "path": path, "columns": ["id"]}), resource::cursor_paginate(rows.clone(), 5, None, &["id"], path, &[]));
    // last page, no more
    let rows = items(1, 3);
    compare(json!({"kind": "cursor", "items": rows, "per_page": 5, "path": path, "columns": ["id"]}), resource::cursor_paginate(rows.clone(), 5, None, &["id"], path, &[]));
    // a cursor from Laravel decodes here, and one made here is accepted by Laravel
    let (v, _) = php3("paginate", json!({"kind": "cursor", "items": items(1, 6), "per_page": 5, "path": path, "columns": ["id"]}));
    let next = v["meta"]["next_cursor"].as_str().unwrap();
    let c = resource::Cursor::decode(next).unwrap();
    assert_eq!(c, resource::Cursor { params: vec![("id".into(), json!(5))], points_to_next: true });
    assert_eq!(c.encode(), next);
    for (rows, per, cur, query) in [
        (items(6, 11), 5, next.to_string(), vec![]),
        (items(6, 10), 5, next.to_string(), vec![("q", "lamp")]),
    ] {
        let cursor = resource::Cursor::decode(&cur).unwrap();
        let rust = resource::cursor_paginate(rows.clone(), per, Some(&cursor), &["id"], path, &query);
        let q: serde_json::Map<String, J> = query.iter().map(|(k, v)| (k.to_string(), json!(v))).collect();
        compare(json!({"kind": "cursor", "items": rows, "per_page": per, "path": path, "columns": ["id"], "cursor": cur, "query": q}), rust);
    }
    // previous direction: query returned rows in reverse; Laravel reverses them
    let prev = resource::Cursor { params: vec![("id".into(), json!(6))], points_to_next: false }.encode();
    for rows in [vec![items(5, 5), items(4, 4), items(3, 3), items(2, 2), items(1, 1)].concat(), vec![items(5, 5), items(4, 4), items(3, 3), items(2, 2), items(1, 1), items(0, 0)].concat()] {
        let cursor = resource::Cursor::decode(&prev).unwrap();
        let rust = resource::cursor_paginate(rows.clone(), 5, Some(&cursor), &["id"], path, &[]);
        compare(json!({"kind": "cursor", "items": rows, "per_page": 5, "path": path, "columns": ["id"], "cursor": prev}), rust);
    }
    assert!(resource::Cursor::decode("not base64 !!").is_none());
}

/// Like Laravel's `getMultiCount` (`distinct()->count`), two rows for one submitted value must not cover a value
/// that matches nothing; an object key from the request never picks the column.
#[tokio::test]
async fn exists_counts_distinct_values_like_laravel_and_ignores_request_keys_for_the_column() {
    let path = std::env::temp_dir().join(format!("laneshift-r3a-d-{}.sqlite", rid()));
    std::fs::File::create(&path).unwrap();
    let l = ls(json!({"database": {"url": format!("sqlite://{}", path.display())}})).await;
    for q in ["CREATE TABLE users (id INTEGER PRIMARY KEY, code TEXT, secret TEXT)", "INSERT INTO users VALUES (1,'A1','s1'),(2,'A1','s2')"] {
        sqlx::query(sqlx::AssertSqlSafe(q)).execute(l.db().unwrap()).await.unwrap();
    }
    let run = |input: J, rules: &'static str, key: &'static str| Validator::make(input, [(key, rules)]).with_db(&l).validate();
    assert!(run(json!({"codes": ["A1", "ZZ"]}), "exists:users,code", "codes.*").await.is_err());
    assert!(run(json!({"codes": ["ZZ"]}), "exists:users,code", "codes.*").await.is_err());
    assert!(run(json!({"codes": ["A1", "A1"]}), "exists:users,code", "codes.*").await.is_ok());
    assert!(run(json!({"code": "A1"}), "unique:users,code", "code").await.is_err()); // two rows, still taken
    assert!(run(json!({"code": "B2"}), "unique:users,code", "code").await.is_ok());
    // `data.*` over an object: the default column is derived from the rule key (`data`), not from "secret"
    assert!(run(json!({"data": {"secret": "s1"}}), "exists:users", "data.*").await.is_err());
    let _ = std::fs::remove_file(path);
}

/// Found by `laneshift:contracts:test`: Laravel names wildcard-expanded attributes verbatim
/// (`lines.0.unit_cents`), only plain keys get `_` -> space.
#[tokio::test]
async fn validation_wildcard_attribute_names_are_verbatim() {
    let e = Validator::make(json!({"unit_cents": -1, "lines": [{"unit_cents": -1}]}), [("unit_cents", "integer|min:0"), ("lines.*.unit_cents", "integer|min:0")]).validate().await.unwrap_err();
    assert_eq!(
        e.to_json()["errors"],
        json!({"unit_cents": ["The unit cents field must be at least 0."], "lines.0.unit_cents": ["The lines.0.unit_cents field must be at least 0."]})
    );
}

#[tokio::test]
async fn presence_and_digit_rules_match_laravel() {
    let ok = |input: J, rules: &'static str| Validator::make(input, [("a", rules)]).validate();
    // present: the key must exist, null and "" count
    assert!(ok(json!({"a": null}), "present").await.is_ok());
    assert!(ok(json!({"a": ""}), "present").await.is_ok());
    assert_eq!(ok(json!({}), "present").await.unwrap_err().to_json()["errors"], json!({"a": ["The a field must be present."]}));
    // filled: may be absent, but not empty when there
    assert!(ok(json!({}), "filled").await.is_ok());
    assert!(ok(json!({"a": "x"}), "filled").await.is_ok());
    for bad in [json!(""), json!(null), json!([]), json!("  ")] {
        assert_eq!(ok(json!({"a": bad}), "filled").await.unwrap_err().to_json()["errors"], json!({"a": ["The a field must have a value."]}));
    }
    // declined: "no", "off", "0", "false", 0, false; absent fails too
    for good in [json!("no"), json!("off"), json!("0"), json!("false"), json!(0), json!(false)] {
        assert!(ok(json!({"a": good}), "declined").await.is_ok());
    }
    for bad in [json!("yes"), json!(1), json!(true), json!(""), json!(null), json!("x")] {
        assert_eq!(ok(json!({"a": bad}), "declined").await.unwrap_err().to_json()["errors"], json!({"a": ["The a field must be declined."]}));
    }
    assert!(ok(json!({}), "declined").await.is_err());
    // digits_between:3,5 counts characters and rejects non-digits; blank is skipped
    for good in [json!("123"), json!("12345"), json!(1234)] {
        assert!(ok(json!({"a": good}), "digits_between:3,5").await.is_ok());
    }
    for bad in [json!("12"), json!("123456"), json!("12a"), json!("1.5"), json!(true)] {
        assert_eq!(ok(json!({"a": bad}), "digits_between:3,5").await.unwrap_err().to_json()["errors"], json!({"a": ["The a field must be between 3 and 5 digits."]}));
    }
    assert!(ok(json!({"a": ""}), "digits_between:3,5").await.is_ok());
}

#[test]
fn unknown_rule_fails_at_build() {
    assert_eq!(Validator::try_make(json!({}), [("a", "required|frobnicate:1")]).err().unwrap(), "validation rule \"frobnicate\" is not supported");
    assert!(Validator::try_make(json!({}), [("a", "required|digits_between:1,2|declined|filled|present")]).is_ok());
    assert!(std::panic::catch_unwind(|| Validator::make(json!({}), [("a", "nope")])).is_err());
}

#[test]
fn hash_check_refuses_huge_bcrypt_cost_without_computing() {
    let salt_hash = "N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy";
    let t = std::time::Instant::now();
    assert!(!Hash::check("x", &format!("$2y$31${salt_hash}")));
    assert!(!Hash::check("x", &format!("$2y$15${salt_hash}")));
    assert!(!Hash::check("x", "$2y$zz$short"));
    assert!(t.elapsed().as_millis() < 500, "refusal must not run bcrypt");
    // a cost under the ceiling still verifies; a lower ceiling refuses it
    let h = Hash::make_with_cost("pw", 5).unwrap();
    assert!(Hash::check("pw", &h) && Hash::check_with_max_cost("pw", &h, 5));
    assert!(!Hash::check_with_max_cost("pw", &h, 4));
}

#[test]
fn crypt_128_bit_keys_match_php() {
    let (k16, old16) = ("base64:AAECAwQFBgcICQoLDA0ODw==", "0123456789abcdef");
    for (name, c) in [("AES-128-CBC", Cipher::Cbc), ("AES-128-GCM", Cipher::Gcm)] {
        let crypt = Crypt::new(k16, &[old16.into()], c).unwrap();
        let payload = p("crypt_encrypt", json!({"key": k16, "cipher": name, "value": {"a": [1, 2]}})).as_str().unwrap().to_string();
        assert_eq!(crypt.decrypt(&payload).unwrap().to_json(), json!({"a": [1, 2]}), "{name} php->rust");
        let ours = crypt.encrypt(&Value::from(&json!("héllo"))).unwrap();
        assert_eq!(p("crypt_decrypt", json!({"key": k16, "cipher": name, "payload": ours})), json!("héllo"), "{name} rust->php");
        let old = p("crypt_encrypt", json!({"key": old16, "cipher": name, "value": "rotated"})).as_str().unwrap().to_string();
        assert_eq!(crypt.decrypt(&old).unwrap().to_json(), json!("rotated"), "{name} previous key");
    }
    let cookie = Crypt::new(k16, &[], Cipher::Cbc).unwrap().0;
    assert_eq!(cookie.decrypt_cookie("c", &cookie.encrypt_cookie("c", "v").unwrap()).as_deref(), Some("v"));
    for bad in ["short", "base64:AAECAwQFBgcICQoLDA0ODxAR", "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8fICEi"] {
        let e = Crypt::new(bad, &[], Cipher::Cbc).err().expect(bad).to_string();
        assert!(e.contains("16 or 32 bytes"), "{e}");
    }
}
