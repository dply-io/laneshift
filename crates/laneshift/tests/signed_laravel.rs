//! The URLs Laravel 13.48 built and judged (tests/parity/oracle.php wrote them): Rust builds the same bytes and
//! gives the same verdict, without needing PHP here.
use laneshift::signed::Signed;
use serde_json::Value;

const KEY: &str = "base64:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=";

#[test]
fn matches_recorded_laravel() {
    // the cases are only in the repository, not in the published crate
    let Ok(raw) = std::fs::read_to_string(concat!(env!("CARGO_MANIFEST_DIR"), "/../../tests/parity/cases/signed.json")) else { return };
    let cases: Vec<Value> = serde_json::from_str(&raw).unwrap();
    for c in cases {
        let strings = |k: &str| c[k].as_array().into_iter().flatten().map(|v| v.as_str().unwrap().to_string()).collect::<Vec<_>>();
        let signed = Signed::new(KEY, &strings("previous"));
        let absolute = c["absolute"].as_bool().unwrap();
        if c["kind"] == "make" {
            let (input, expires) = (c["input"].as_str().unwrap(), c["expires"].as_i64());
            let got = if absolute { signed.make(input, expires) } else { signed.make_relative(input, expires) };
            assert_eq!(got, c["url"].as_str().unwrap(), "{input}");
            continue;
        }
        let ignore = strings("ignore");
        let ignore: Vec<&str> = ignore.iter().map(String::as_str).collect();
        let got = signed.check(c["url"].as_str().unwrap(), &ignore, absolute, 1_800_000_000).is_ok();
        assert_eq!(got, c["valid"].as_bool().unwrap(), "{}", c["url"]);
    }
}

#[test]
fn decrypt_string_gives_phps_bytes() {
    let crypt = laneshift::crypt::Crypt::new(KEY, &[], laneshift::crypt::Cipher::Cbc).unwrap();
    let payload = crypt.0.encrypt(b"\xff\xfe").unwrap();
    assert_eq!(crypt.decrypt_string_bytes(&payload).unwrap(), b"\xff\xfe");
    assert!(crypt.decrypt_string(&payload).is_err(), "never lossy");
}

/// PHP's `parse_str` and `ksort` corners (the same table as the Go test).
#[test]
fn query_like_parse_str() {
    let signed = Signed::new("k", &[]);
    for (input, want) in [
        ("a[]=1&a=2", "a=2"),
        ("a=1&a[]=2", "a%5B0%5D=2"),
        ("a[b=1", "a_b=1"),
        ("a[b][c=1", "a%5Bb%5D=1"),
        ("a.b+c[x.y]=1", "a_b_c%5Bx.y%5D=1"),
        ("a[b]c=1", "a%5Bb%5D=1"),
        ("[x]=1&y=2", "y=2"),
        ("b[2]=1&b[]=2&b[1]=3", "b%5B2%5D=1&b%5B3%5D=2&b%5B1%5D=3"),
        ("x=%zz&y=100%", "x=%25zz&y=100%25"),
        ("signature=1&expires=2&z=", "z="),
    ] {
        let url = signed.make_relative(&format!("/p?{input}"), None);
        assert_eq!(url.split("signature=").next().unwrap(), format!("/p?{want}&"), "{input}");
    }
}
