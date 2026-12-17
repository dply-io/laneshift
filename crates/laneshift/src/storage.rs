//! Laravel filesystem disks (feature 28): `local` and `s3`, with Flysystem path rules, S3 SigV4 (presign and
//! header auth), signed local URLs and multipart uploads.
use crate::{config::DiskCfg, Config, Error, Result};
use hmac::{Hmac, Mac};
use sha2::{Digest, Sha256};
use std::path::PathBuf;

type HmacSha256 = Hmac<Sha256>;
fn err(m: impl Into<String>) -> Error {
    Error::Storage(m.into())
}
fn hmac(key: &[u8], msg: &[u8]) -> Vec<u8> {
    let mut m = HmacSha256::new_from_slice(key).expect("hmac takes any key length");
    m.update(msg);
    m.finalize().into_bytes().to_vec()
}

/// Flysystem's `WhitespacePathNormalizer`: `\` -> `/`, drops `.` and empty parts, `..` pops a part and is an
/// error when it would leave the root; control characters are rejected.
pub fn normalize_path(path: &str) -> Result<String> {
    if path.chars().any(|c| c.is_control()) {
        return Err(err(format!("corrupted path detected: {path:?}")));
    }
    let mut parts: Vec<&str> = vec![];
    let unified = path.replace('\\', "/");
    for p in unified.split('/') {
        match p {
            "" | "." => {}
            ".." => {
                if parts.pop().is_none() {
                    return Err(err(format!("path traversal detected: {path}")));
                }
            }
            p => parts.push(p),
        }
    }
    Ok(parts.join("/"))
}

/// Options for [`Disk::put`].
#[derive(Debug, Clone, Default)]
pub struct PutOptions {
    /// `public` or `private`; defaults to the disk's `visibility`.
    pub visibility: Option<String>,
    pub content_type: Option<String>,
}

/// `Storage::disk(&config, "name")`.
pub struct Storage;
impl Storage {
    pub fn disk(config: &Config, name: &str) -> Result<Disk> {
        let cfg = config.disks.get(name).ok_or_else(|| err(format!("disk [{name}] is not configured")))?;
        Disk::new(name, cfg.clone(), &config.app_key, &config.previous_keys)
    }
}

#[derive(Clone)]
pub struct Disk {
    name: String,
    cfg: DiskCfg,
    app_key: Vec<u8>,
    previous_keys: Vec<Vec<u8>>,
}

impl Disk {
    pub fn new(name: &str, cfg: DiskCfg, app_key: &str, previous: &[String]) -> Result<Self> {
        match cfg.driver.as_str() {
            "local" if cfg.root.is_empty() => return Err(err("local disk needs a root")),
            "local" => {}
            "s3" if cfg.bucket.is_empty() || cfg.key.is_empty() => return Err(err("s3 disk needs bucket and key")),
            "s3" => {}
            d => return Err(err(format!("unsupported driver [{d}]"))),
        }
        Ok(Self { name: name.into(), cfg, app_key: app_key.as_bytes().to_vec(), previous_keys: previous.iter().map(|k| k.as_bytes().to_vec()).collect() })
    }
    pub fn name(&self) -> &str {
        &self.name
    }
    fn is_s3(&self) -> bool {
        self.cfg.driver == "s3"
    }
    fn local(&self, path: &str) -> Result<PathBuf> {
        let rel = normalize_path(path)?;
        Ok(PathBuf::from(&self.cfg.root).join(rel))
    }

    pub async fn put(&self, path: &str, bytes: &[u8], opts: PutOptions) -> Result<()> {
        let vis = opts.visibility.clone().filter(|v| !v.is_empty()).or_else(|| Some(self.cfg.visibility.clone()).filter(|v| !v.is_empty()));
        if self.is_s3() {
            let mut h = vec![];
            if let Some(v) = vis {
                h.push(("x-amz-acl".to_string(), if v == "public" { "public-read" } else { "private" }.to_string()));
            }
            if let Some(ct) = opts.content_type {
                h.push(("content-type".into(), ct));
            }
            self.s3_send("PUT", path, &[], &h, bytes).await.map(|_| ())
        } else {
            let full = self.local(path)?;
            if let Some(dir) = full.parent() {
                tokio::fs::create_dir_all(dir).await?;
            }
            tokio::fs::write(&full, bytes).await?;
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                let mode = if vis.as_deref() == Some("private") { 0o600 } else { 0o644 };
                tokio::fs::set_permissions(&full, std::fs::Permissions::from_mode(mode)).await?;
            }
            Ok(())
        }
    }

    pub async fn get(&self, path: &str) -> Result<Vec<u8>> {
        if self.is_s3() {
            Ok(self.s3_send("GET", path, &[], &[], b"").await?.bytes().await.map_err(|e| err(e.to_string()))?.to_vec())
        } else {
            Ok(tokio::fs::read(self.local(path)?).await?)
        }
    }

    pub async fn exists(&self, path: &str) -> Result<bool> {
        if self.is_s3() {
            match self.s3_send("HEAD", path, &[], &[], b"").await {
                Ok(_) => Ok(true),
                Err(Error::Storage(m)) if m.starts_with("s3 404") => Ok(false),
                Err(e) => Err(e),
            }
        } else {
            Ok(tokio::fs::metadata(self.local(path)?).await.map(|m| m.is_file()).unwrap_or(false))
        }
    }

    /// Deleting a missing file is not an error (Flysystem/Laravel return true).
    pub async fn delete(&self, path: &str) -> Result<()> {
        if self.is_s3() {
            self.s3_send("DELETE", path, &[], &[], b"").await.map(|_| ())
        } else {
            match tokio::fs::remove_file(self.local(path)?).await {
                Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(e.into()),
                _ => Ok(()),
            }
        }
    }

    pub async fn size(&self, path: &str) -> Result<u64> {
        if self.is_s3() {
            let r = self.s3_send("HEAD", path, &[], &[], b"").await?;
            r.headers().get("content-length").and_then(|v| v.to_str().ok()).and_then(|v| v.parse().ok()).ok_or_else(|| err("no content-length"))
        } else {
            Ok(tokio::fs::metadata(self.local(path)?).await?.len())
        }
    }

    /// Immediate children of `dir` (files and directories), root-relative, sorted. Like Flysystem `listContents(dir, false)`.
    pub async fn list(&self, dir: &str) -> Result<Vec<String>> {
        let dir = normalize_path(dir)?;
        let mut out = vec![];
        if self.is_s3() {
            let prefix = if dir.is_empty() { String::new() } else { format!("{dir}/") };
            let mut token: Option<String> = None;
            loop {
                let mut q = vec![("list-type".to_string(), "2".to_string()), ("delimiter".into(), "/".into()), ("prefix".into(), prefix.clone())];
                if let Some(t) = &token {
                    q.push(("continuation-token".into(), t.clone()));
                }
                let xml = self.s3_send("GET", "", &q, &[], b"").await?.text().await.map_err(|e| err(e.to_string()))?;
                for k in xml_all(&xml, "Key") {
                    if k != prefix {
                        out.push(k);
                    }
                }
                out.extend(xml_all_raw(&xml, "CommonPrefixes").iter().flat_map(|c| xml_all(c, "Prefix")).map(|p| p.trim_end_matches('/').to_string()));
                token = xml_all(&xml, "NextContinuationToken").into_iter().next();
                if token.is_none() {
                    break;
                }
            }
        } else {
            let base = self.local("")?.join(&dir);
            let mut rd = match tokio::fs::read_dir(&base).await {
                Ok(r) => r,
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(out),
                Err(e) => return Err(e.into()),
            };
            while let Some(e) = rd.next_entry().await? {
                let n = e.file_name().to_string_lossy().to_string();
                out.push(if dir.is_empty() { n } else { format!("{dir}/{n}") });
            }
        }
        out.sort();
        out.dedup();
        Ok(out)
    }

    /// `Storage::url()`: the disk `url` + path, else the S3 object URL.
    pub fn url(&self, path: &str) -> Result<String> {
        let path = normalize_path(path)?;
        if !self.cfg.url.is_empty() {
            return Ok(format!("{}/{}", self.cfg.url.trim_end_matches('/'), path));
        }
        if self.is_s3() {
            let (host, uri) = self.s3_target(&path);
            return Ok(format!("{}://{host}{uri}", self.s3_scheme()));
        }
        Ok(format!("/storage/{path}"))
    }

    /// Local disks: a signed URL like Laravel's (`hmac_sha256` over the path and query including `expires`, keyed
    /// with `config('app.key')` as written, `base64:` and all).
    /// S3: SigV4 query presign. `expires_at` is a unix timestamp.
    pub fn temporary_url(&self, path: &str, expires_at: i64) -> Result<String> {
        self.temporary_url_at(path, expires_at, chrono::Utc::now())
    }

    pub fn temporary_url_at(&self, path: &str, expires_at: i64, now: chrono::DateTime<chrono::Utc>) -> Result<String> {
        let path = normalize_path(path)?;
        if self.is_s3() {
            let secs = (expires_at - now.timestamp()).clamp(1, 604800);
            return Ok(self.s3_presign("GET", &path, now, secs as u64));
        }
        let url = format!("{}/{}?expires={expires_at}", self.url_base().trim_end_matches('/'), route_path(&path));
        Ok(format!("{url}&signature={}", hex::encode(hmac(&self.app_key, path_and_query(&url).as_bytes()))))
    }

    fn url_base(&self) -> String {
        if self.cfg.url.is_empty() { "/storage".into() } else { self.cfg.url.clone() }
    }

    /// Check a URL made by `temporary_url` here, in Go or by Laravel (`hasValidRelativeSignature`): signature over the
    /// path and query but `signature` (a scheme and host are ignored) under `APP_KEY` or any `APP_PREVIOUS_KEYS`, constant-time compare, then `expires` must be in the future.
    pub fn verify_signed_url(&self, url: &str) -> std::result::Result<(), &'static str> {
        let (head, sig) = url.rfind("&signature=").map(|i| (&url[..i], &url[i + 11..])).ok_or("invalid")?;
        use subtle::ConstantTimeEq;
        let all: Vec<&[u8]> = std::iter::once(self.app_key.as_slice()).chain(self.previous_keys.iter().map(|k| k.as_slice())).collect();
        if !all.iter().any(|k| hex::encode(hmac(k, path_and_query(head).as_bytes())).as_bytes().ct_eq(sig.as_bytes()).into()) {
            return Err("invalid");
        }
        let exp = head.split(['?', '&']).find_map(|p| p.strip_prefix("expires=")).and_then(|v| v.parse::<i64>().ok());
        match exp {
            Some(e) if e < chrono::Utc::now().timestamp() => Err("expired"),
            _ => Ok(()),
        }
    }

    // ---- S3 ----

    fn s3_scheme(&self) -> &str {
        if self.cfg.endpoint.starts_with("http://") { "http" } else { "https" }
    }
    /// (host[:port], canonical uri) for an object, path-style or virtual-hosted like the AWS SDK.
    fn s3_target(&self, path: &str) -> (String, String) {
        let c = &self.cfg;
        let endpoint_host = c.endpoint.trim_start_matches("https://").trim_start_matches("http://").trim_end_matches('/').to_string();
        let region = if c.region.is_empty() { "us-east-1" } else { &c.region };
        let enc = encode_path(path);
        if endpoint_host.is_empty() {
            if c.use_path_style_endpoint {
                (format!("s3.{region}.amazonaws.com"), format!("/{}/{enc}", c.bucket))
            } else {
                (format!("{}.s3.{region}.amazonaws.com", c.bucket), format!("/{enc}"))
            }
        } else if c.use_path_style_endpoint {
            (endpoint_host, format!("/{}/{enc}", c.bucket))
        } else {
            (format!("{}.{endpoint_host}", c.bucket), format!("/{enc}"))
        }
    }
    fn region(&self) -> &str {
        if self.cfg.region.is_empty() { "us-east-1" } else { &self.cfg.region }
    }

    fn s3_presign(&self, method: &str, path: &str, now: chrono::DateTime<chrono::Utc>, expires: u64) -> String {
        let (host, uri) = self.s3_target(path);
        let c = &self.cfg;
        let (date, stamp) = (now.format("%Y%m%d").to_string(), now.format("%Y%m%dT%H%M%SZ").to_string());
        let scope = format!("{date}/{}/s3/aws4_request", self.region());
        // Same parameters and order as the AWS SDK's presigner (it signs `X-Amz-Content-Sha256` too).
        let mut q: Vec<(String, String)> = vec![
            ("X-Amz-Content-Sha256".into(), "UNSIGNED-PAYLOAD".into()),
            ("X-Amz-Algorithm".into(), "AWS4-HMAC-SHA256".into()),
            ("X-Amz-Credential".into(), format!("{}/{scope}", c.key)),
            ("X-Amz-Date".into(), stamp.clone()),
            ("X-Amz-SignedHeaders".into(), "host".into()),
            ("X-Amz-Expires".into(), expires.to_string()),
        ];
        if !c.token.is_empty() {
            q.push(("X-Amz-Security-Token".into(), c.token.clone()));
        }
        let canonical = format!("{method}\n{uri}\n{}\nhost:{host}\n\nhost\nUNSIGNED-PAYLOAD", canonical_query(&q));
        let sig = self.sign(&date, &stamp, &scope, &canonical);
        let qs = q.iter().map(|(k, v)| format!("{}={}", enc(k), enc(v))).collect::<Vec<_>>().join("&");
        format!("{}://{host}{uri}?{qs}&X-Amz-Signature={sig}", self.s3_scheme())
    }

    fn sign(&self, date: &str, stamp: &str, scope: &str, canonical: &str) -> String {
        let sts = format!("AWS4-HMAC-SHA256\n{stamp}\n{scope}\n{}", hex::encode(Sha256::digest(canonical.as_bytes())));
        let k = hmac(format!("AWS4{}", self.cfg.secret).as_bytes(), date.as_bytes());
        let k = hmac(&k, self.region().as_bytes());
        let k = hmac(&k, b"s3");
        let k = hmac(&k, b"aws4_request");
        hex::encode(hmac(&k, sts.as_bytes()))
    }

    /// Header-auth SigV4 (what the SDK does for `PutObject` etc.): returns the headers to send.
    pub fn s3_auth_headers(&self, method: &str, path: &str, query: &[(String, String)], extra: &[(String, String)], body: &[u8], now: chrono::DateTime<chrono::Utc>) -> Vec<(String, String)> {
        let (host, mut uri) = self.s3_target(path);
        if path.is_empty() && !self.cfg.use_path_style_endpoint && uri.is_empty() {
            uri = "/".into();
        }
        let (date, stamp) = (now.format("%Y%m%d").to_string(), now.format("%Y%m%dT%H%M%SZ").to_string());
        let scope = format!("{date}/{}/s3/aws4_request", self.region());
        let payload = hex::encode(Sha256::digest(body));
        let mut hs: Vec<(String, String)> = vec![("host".into(), host), ("x-amz-content-sha256".into(), payload.clone()), ("x-amz-date".into(), stamp.clone())];
        if !self.cfg.token.is_empty() {
            hs.push(("x-amz-security-token".into(), self.cfg.token.clone()));
        }
        hs.extend(extra.iter().map(|(k, v)| (k.to_ascii_lowercase(), v.trim().to_string())));
        hs.sort();
        let signed = hs.iter().map(|(k, _)| k.as_str()).collect::<Vec<_>>().join(";");
        let canon_h: String = hs.iter().map(|(k, v)| format!("{k}:{v}\n")).collect();
        let canonical = format!("{method}\n{uri}\n{}\n{canon_h}\n{signed}\n{payload}", canonical_query(query));
        let sig = self.sign(&date, &stamp, &scope, &canonical);
        hs.push(("authorization".into(), format!("AWS4-HMAC-SHA256 Credential={}/{scope}, SignedHeaders={signed}, Signature={sig}", self.cfg.key)));
        hs
    }

    async fn s3_send(&self, method: &str, path: &str, query: &[(String, String)], extra: &[(String, String)], body: &[u8]) -> Result<reqwest::Response> {
        let path = normalize_path(path)?;
        let headers = self.s3_auth_headers(method, &path, query, extra, body, chrono::Utc::now());
        let (host, uri) = self.s3_target(&path);
        let qs = canonical_query(query);
        let url = format!("{}://{host}{uri}{}", self.s3_scheme(), if qs.is_empty() { String::new() } else { format!("?{qs}") });
        let mut rb = reqwest::Client::new().request(method.parse().map_err(|_| err("method"))?, url).body(body.to_vec());
        for (k, v) in headers.iter().filter(|(k, _)| k != "host") {
            rb = rb.header(k, v);
        }
        let r = rb.send().await.map_err(|e| err(e.to_string()))?;
        if r.status().is_success() {
            Ok(r)
        } else {
            let s = r.status().as_u16();
            Err(err(format!("s3 {s}: {}", r.text().await.unwrap_or_default().chars().take(300).collect::<String>())))
        }
    }
}

const UNRESERVED: &percent_encoding::AsciiSet = &percent_encoding::NON_ALPHANUMERIC.remove(b'-').remove(b'_').remove(b'.').remove(b'~');
fn enc(s: &str) -> String {
    percent_encoding::utf8_percent_encode(s, UNRESERVED).to_string()
}
fn encode_path(p: &str) -> String {
    p.split('/').map(enc).collect::<Vec<_>>().join("/")
}
/// What a local disk link signs: an absolute URL without its scheme and host, anything else unchanged.
fn path_and_query(url: &str) -> &str {
    match url.split_once("://") {
        Some((scheme, rest)) if !scheme.contains(['/', '?']) => rest.find('/').map_or("", |i| &rest[i..]),
        _ => url,
    }
}
/// `UrlGenerator::route()` parameter encoding: `rawurlencode`, then Laravel's `$dontEncode` characters put back.
fn route_path(p: &str) -> String {
    let mut s = encode_path(p);
    for (from, to) in [("%40", "@"), ("%3A", ":"), ("%3B", ";"), ("%2C", ","), ("%3D", "="), ("%2B", "+"), ("%21", "!"), ("%2A", "*"), ("%7C", "|")] {
        s = s.replace(from, to);
    }
    s
}
fn canonical_query(q: &[(String, String)]) -> String {
    let mut v: Vec<(String, String)> = q.iter().map(|(k, v)| (enc(k), enc(v))).collect();
    v.sort();
    v.iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join("&")
}

fn unxml(s: &str) -> String {
    s.replace("&lt;", "<").replace("&gt;", ">").replace("&quot;", "\"").replace("&apos;", "'").replace("&amp;", "&")
}
/// Inner text of every `<tag>..</tag>`, unescaped.
fn xml_all(xml: &str, tag: &str) -> Vec<String> {
    xml_all_raw(xml, tag).iter().map(|s| unxml(s)).collect()
}
fn xml_all_raw(xml: &str, tag: &str) -> Vec<String> {
    let (open, close) = (format!("<{tag}>"), format!("</{tag}>"));
    let mut out = vec![];
    let mut rest = xml;
    while let Some(i) = rest.find(&open) {
        let after = &rest[i + open.len()..];
        match after.find(&close) {
            Some(j) => {
                out.push(after[..j].to_string());
                rest = &after[j + close.len()..];
            }
            None => break,
        }
    }
    out
}

// ---- uploads ----

/// One part of a `multipart/form-data` body.
#[derive(Debug, Clone)]
pub struct Part {
    pub name: String,
    pub filename: Option<String>,
    pub content_type: Option<String>,
    pub data: Vec<u8>,
}

pub struct Upload;

/// Limits for [`Upload::from_multipart_with`] (Go's `Upload.MaxSize` and `Upload.AllowedExtensions`).
#[derive(Debug, Clone, Default)]
pub struct UploadOptions {
    /// Refuse a file bigger than this many bytes; `None` = unlimited.
    pub max_size: Option<u64>,
    /// When non-empty, only these extensions (lower case, no dot, e.g. `"png"`) are accepted. The extension is the
    /// one guessed from the content, so a file with no known type has the extension `""` and is refused.
    pub allowed_extensions: Vec<String>,
}

impl Upload {
    pub fn parse(content_type: &str, body: &[u8]) -> Result<Vec<Part>> {
        let b = content_type
            .split(';')
            .skip(1)
            .find_map(|p| p.trim().strip_prefix("boundary=").map(|v| v.trim_matches('"').to_string()))
            .filter(|b| !b.is_empty() && b.len() <= 70) // RFC 2046
            .ok_or_else(|| err("not a multipart request (no boundary)"))?;
        let delim = format!("--{b}").into_bytes();
        let find = |h: &[u8], n: &[u8], from: usize| h[from..].windows(n.len()).position(|w| w == n).map(|i| i + from);
        let mut parts = vec![];
        let mut pos = find(body, &delim, 0).ok_or_else(|| err("malformed multipart body"))?;
        loop {
            pos += delim.len();
            if body[pos..].starts_with(b"--") {
                break;
            }
            let start = pos + body[pos..].iter().take_while(|c| **c == b'\r' || **c == b'\n').count();
            let hend = find(body, b"\r\n\r\n", start).ok_or_else(|| err("malformed multipart headers"))?;
            let head = String::from_utf8_lossy(&body[start..hend]).to_string();
            let next = find(body, &delim, hend + 4).ok_or_else(|| err("unterminated multipart body"))?;
            let end = if next >= 2 && &body[next - 2..next] == b"\r\n" { next - 2 } else { next };
            let (mut name, mut filename, mut ct) = (String::new(), None, None);
            for line in head.lines() {
                let (k, v) = line.split_once(':').unwrap_or(("", ""));
                if k.eq_ignore_ascii_case("content-disposition") {
                    name = disp_param(v, "name").unwrap_or_default();
                    filename = disp_param(v, "filename");
                } else if k.eq_ignore_ascii_case("content-type") {
                    ct = Some(v.trim().to_string());
                }
            }
            parts.push(Part { name, filename, content_type: ct, data: body[hend + 4..end.max(hend + 4)].to_vec() });
            pos = next;
        }
        Ok(parts)
    }

    /// Like `$request->file($field)->store($dir, $disk)`: the file is stored under `dir` as a random 40-char name
    /// plus the extension guessed from the *content* (`guessExtension()`), never anything the client named.
    /// Returns the stored path. The caller bounds the body size; use [`Upload::from_multipart_with`] to limit the file.
    pub async fn from_multipart(disk: &Disk, dir: &str, content_type: &str, body: &[u8], field: &str) -> Result<String> {
        Self::from_multipart_with(disk, dir, content_type, body, field, &UploadOptions::default()).await
    }

    /// [`Upload::from_multipart`] with a size limit and an extension allow-list. An oversize or disallowed file is an
    /// error and nothing is written. Markup (HTML, SVG, XML) is stored as `application/octet-stream` with no extension.
    pub async fn from_multipart_with(disk: &Disk, dir: &str, content_type: &str, body: &[u8], field: &str, opts: &UploadOptions) -> Result<String> {
        use rand::{distributions::Alphanumeric, Rng};
        // the last file of a repeated field name, as PHP keeps it; an input left empty is no file
        let part = Self::parse(content_type, body)?
            .into_iter()
            .rfind(|p| p.name == field && p.filename.is_some())
            .filter(|p| p.filename.as_deref() != Some(""))
            .ok_or_else(|| err(format!("no file in field [{field}]")))?;
        if opts.max_size.is_some_and(|m| part.data.len() as u64 > m) {
            return Err(err("uploaded file too large"));
        }
        let ext = if is_markup(&part.data) { "" } else { guess_extension(&part.data) };
        if !opts.allowed_extensions.is_empty() && !opts.allowed_extensions.iter().any(|a| a == ext) {
            return Err(err("uploaded file type not allowed"));
        }
        let name: String = rand::thread_rng().sample_iter(Alphanumeric).take(40).map(char::from).collect();
        let path = normalize_path(&format!("{dir}/{name}{}", if ext.is_empty() { String::new() } else { format!(".{ext}") }))?;
        disk.put(&path, &part.data, PutOptions { content_type: Some(mime_for(ext).into()), ..Default::default() }).await?;
        Ok(path)
    }
}

/// Text that opens with a tag (HTML, SVG, XML) could run as a page if served; it is never kept as text.
fn is_markup(b: &[u8]) -> bool {
    b.strip_prefix(b"\xef\xbb\xbf").unwrap_or(b).trim_ascii_start().starts_with(b"<")
}

/// `UploadedFile::guessExtension()` for the types that matter: magic bytes, else `txt` for plain UTF-8 text.
pub fn guess_extension(b: &[u8]) -> &'static str {
    match b {
        [0x89, b'P', b'N', b'G', ..] => "png",
        [0xff, 0xd8, 0xff, ..] => "jpg",
        [b'G', b'I', b'F', b'8', ..] => "gif",
        [b'R', b'I', b'F', b'F', _, _, _, _, b'W', b'E', b'B', b'P', ..] => "webp",
        [b'%', b'P', b'D', b'F', ..] => "pdf",
        [b'P', b'K', 3, 4, ..] => "zip",
        _ if !b.is_empty() && !b.contains(&0) && std::str::from_utf8(b).is_ok() => "txt",
        _ => "",
    }
}

/// The stored Content-Type follows the sniffed content, never the client's header.
pub fn mime_for(ext: &str) -> &'static str {
    match ext {
        "png" => "image/png",
        "jpg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "pdf" => "application/pdf",
        "zip" => "application/zip",
        "txt" => "text/plain; charset=utf-8",
        _ => "application/octet-stream",
    }
}

fn disp_param(v: &str, key: &str) -> Option<String> {
    v.split(';').skip(1).find_map(|p| {
        let (k, val) = p.trim().split_once('=')?;
        (k == key).then(|| val.trim_matches('"').replace("\\\"", "\"").to_string())
    })
}
