//! Signed URLs exactly like `UrlGenerator::signedRoute/temporarySignedRoute` + `hasValidSignature`:
//! `signature` = hex `hmac_sha256(url, key)` over the URL with query keys sorted (as `ksort` does when Laravel
//! builds it) and `expires` included. The key is the raw `APP_KEY` string (including any `base64:` prefix),
//! because that is what Laravel's key resolver hands to `hash_hmac`.
mod query;

use hmac::{Hmac, Mac};
use subtle::ConstantTimeEq;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SignedError {
    /// No signature, or it does not match the URL under any key.
    Invalid,
    /// Signature fine, `expires` is in the past.
    Expired,
}
impl std::fmt::Display for SignedError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(match self { Self::Invalid => "Invalid signature.", Self::Expired => "Signature expired." })
    }
}
impl std::error::Error for SignedError {}

#[derive(Clone)]
pub struct Signed {
    /// Current `APP_KEY` first, then `APP_PREVIOUS_KEYS` (verification tries all, signing uses the first).
    keys: Vec<String>,
}

fn hmac_hex(key: &str, data: &str) -> String {
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(key.as_bytes()).unwrap();
    m.update(data.as_bytes());
    hex::encode(m.finalize().into_bytes())
}

fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map_or(0, |d| d.as_secs() as i64)
}

fn name(pair: &str) -> &str {
    pair.split('=').next().unwrap_or("")
}

fn decode(s: &str) -> String {
    percent_encoding::percent_decode_str(&s.replace('+', " ")).decode_utf8_lossy().into_owned()
}

/// Lowercases scheme and host and drops the scheme's default port, as `getSchemeAndHttpHost` does.
fn request_root(url: &str) -> String {
    let Some((scheme, rest)) = url.split_once("://") else { return url.to_string() };
    let (host, path) = rest.split_at(rest.find('/').unwrap_or(rest.len()));
    let (scheme, host) = (scheme.to_ascii_lowercase(), host.to_ascii_lowercase());
    let port = match scheme.as_str() {
        "http" => ":80",
        "https" => ":443",
        _ => "",
    };
    let host = host.strip_suffix(port).unwrap_or(&host);
    format!("{scheme}://{host}{path}")
}

/// Laravel's `$expires && now > $expires`: PHP compares a numeric string as a number and any other string as text.
fn expired(e: &str, now: i64) -> bool {
    if e.is_empty() || e == "0" {
        return false;
    }
    let t = e.trim_matches([' ', '\t', '\n', '\r', '\x0B', '\x0C']);
    // f64's parser also takes "inf" and "nan", which PHP does not call numeric
    match t.parse::<f64>() {
        Ok(n) if t.bytes().all(|c| c.is_ascii_digit() || b"+-.eE".contains(&c)) => now as f64 > n,
        _ => now.to_string().as_str() > e,
    }
}

impl Signed {
    pub fn new(app_key: &str, previous: &[String]) -> Self {
        Self { keys: std::iter::once(app_key.to_string()).chain(previous.iter().cloned()).collect() }
    }

    /// `signedRoute` / `temporarySignedRoute` for an absolute URL (`expires_at` = unix seconds).
    pub fn make(&self, url: &str, expires_at: Option<i64>) -> String {
        let url = url.split('#').next().unwrap_or("");
        let (base, query) = url.split_once('?').unwrap_or((url, ""));
        let mut params = query::parse_str(query);
        params.del(b"signature");
        params.del(b"expires");
        if let Some(e) = expires_at.filter(|e| *e != 0) {
            params.set(b"expires", e.to_string().into_bytes());
        }
        params.ksort();
        let (root, path) = match base.find("://") {
            Some(i) => base.split_at(base[i + 3..].find('/').map_or(base.len(), |j| i + 3 + j)),
            None => ("", base),
        };
        // trimmed of slashes, as route() and verification do; a relative root stays "/"
        let base = match query::encode_path(path) {
            path if path.is_empty() && !root.is_empty() => root.to_string(),
            path => format!("{root}/{path}"),
        };
        let signature = hmac_hex(&self.keys[0], &format!("{base}{}", query::route_query(&params, None)));
        format!("{base}{}", query::route_query(&params, Some(&signature)))
    }

    /// Same as [`make`](Self::make) for `route(..., absolute: false)`: pass the path (+ query) only.
    pub fn make_relative(&self, path_and_query: &str, expires_at: Option<i64>) -> String {
        self.make(path_and_query, expires_at)
    }

    /// `hasValidSignature($request, absolute: true, $ignore)` on the full request URL.
    pub fn verify(&self, request_url: &str, ignore: &[&str]) -> Result<(), SignedError> {
        self.check(request_url, ignore, true, now())
    }

    /// `hasValidRelativeSignature`: only the request path + query are signed.
    pub fn verify_relative(&self, request_url: &str, ignore: &[&str]) -> Result<(), SignedError> {
        self.check(request_url, ignore, false, now())
    }

    /// [`verify`](Self::verify) / [`verify_relative`](Self::verify_relative) with an explicit clock (tests).
    pub fn check(&self, request_url: &str, ignore: &[&str], absolute: bool, now: i64) -> Result<(), SignedError> {
        let url = request_url.split('#').next().unwrap_or("");
        let (path, query) = url.split_once('?').unwrap_or((url, ""));
        let url = if absolute {
            request_root(path).trim_end_matches('/').to_string()
        } else {
            // '/'.$request->path(): the root path is "/", so Laravel ends up with "//" there.
            let rest = match path.find("://") {
                Some(i) => path[i + 3..].find('/').map_or("", |j| &path[i + 3 + j..]),
                None => path,
            };
            format!("/{}", match rest.trim_matches('/') { "" => "/", p => p })
        };
        let kept = query.split('&').filter(|p| name(p) != "signature" && !ignore.contains(&name(p))).collect::<Vec<_>>().join("&");
        let original = format!("{url}?{kept}");
        let original = original.trim_end_matches('?');
        // PHP reads a value by its decoded name, the last duplicate wins, and `name[..]` makes it an array
        // (`Some(None)`).
        let q = |k: &str| {
            query.split('&').rev().find_map(|p| {
                let (n, v) = p.split_once('=').unwrap_or((p, ""));
                let n = decode(n);
                let rest = n.strip_prefix(k)?;
                (rest.is_empty() || rest.starts_with('[')).then(|| rest.is_empty().then(|| decode(v)))
            })
        };
        let sig = q("signature").flatten().ok_or(SignedError::Invalid)?;
        if !self.keys.iter().any(|k| bool::from(hmac_hex(k, original).as_bytes().ct_eq(sig.as_bytes()))) {
            return Err(SignedError::Invalid);
        }
        match q("expires") {
            Some(None) => Err(SignedError::Invalid),
            Some(Some(e)) if expired(&e, now) => Err(SignedError::Expired),
            _ => Ok(()),
        }
    }
}
