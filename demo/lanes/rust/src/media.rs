//! Feature 28 demo: uploads and signed URLs through `laneshift::Storage`, S3 presign, and `laneshift::Broadcast`
//! with a Pusher-protocol receiver so there is always something real to deliver to. Pages: /demo/storage, /demo/broadcast.
//!
//! The receiver (`POST /apps/{id}/events` + a WebSocket speaking the Pusher client protocol) is a minimal stand-in
//! for Reverb, used only while `broadcast.app_id` is not configured. With `REVERB_*` set (php artisan reverb:start)
//! the same `Broadcast::event` call goes to the real server instead and the page says so.
use crate::{fail, lab, reply, AppState};
use axum::{
    body::Bytes,
    extract::{ws::{Message, WebSocket, WebSocketUpgrade}, OriginalUri, Path, Query, State},
    http::{header, HeaderMap, HeaderValue, StatusCode},
    response::{IntoResponse, Response},
    Json,
};
use laneshift::{broadcast::PresenceUser, config::{BroadcastCfg, DiskCfg}, Broadcast, Disk, Upload};
use serde::Deserialize;
use serde_json::{json, Value as J};
use std::{collections::{HashMap, VecDeque}, sync::{Mutex, OnceLock}, time::Duration};
use tokio::sync::mpsc::{unbounded_channel, UnboundedSender};

const MAX_FILES: usize = 40;

fn app_url() -> String {
    std::env::var("APP_URL").unwrap_or_else(|_| "http://localhost:8080".into()).trim_end_matches('/').to_string()
}

/// `public` disk from the exported `disks` config, else Laravel's default (`storage/app/public`).
fn disk(s: &AppState, name: &str, url: String) -> Result<Disk, laneshift::Error> {
    let cfg = s.ls.config();
    let mut d = cfg.disks.get("public").cloned().unwrap_or_else(|| {
        let root = std::env::var("LANESHIFT_CONFIG")
            .ok()
            .and_then(|c| std::path::Path::new(&c).ancestors().nth(3).map(|p| p.to_path_buf()))
            .unwrap_or_else(|| ".".into());
        DiskCfg { driver: "local".into(), root: root.join("storage/app/public").to_string_lossy().into(), visibility: "public".into(), ..Default::default() }
    });
    if d.url.is_empty() || name != "public" {
        d.url = url;
    }
    Disk::new(name, d, &cfg.app_key, &cfg.previous_keys)
}
fn public(s: &AppState) -> Result<Disk, laneshift::Error> {
    disk(s, "public", format!("{}/storage", app_url()))
}
/// Same files, but URLs that only work with a signature and are served by this lane.
fn signed(s: &AppState) -> Result<Disk, laneshift::Error> {
    disk(s, "signed", format!("{}/lane/rust/signed", app_url()))
}

fn is_image(path: &str) -> bool {
    ["png", "jpg", "gif", "webp"].iter().any(|e| path.ends_with(&format!(".{e}")))
}
fn image_ext(b: &[u8]) -> Option<&'static str> {
    Some(laneshift::storage::guess_extension(b)).filter(|e| ["png", "jpg", "gif", "webp"].contains(e))
}

pub async fn upload(State(s): State<AppState>, h: HeaderMap, body: Bytes) -> Response {
    if let Err(r) = lab::session_user(&s, &h).await {
        return r;
    }
    let ct = h.get(header::CONTENT_TYPE).and_then(|v| v.to_str().ok()).unwrap_or("");
    let (d, sd) = match (public(&s), signed(&s)) {
        (Ok(d), Ok(sd)) => (d, sd),
        (Err(e), _) | (_, Err(e)) => return fail(e),
    };
    let parts = match Upload::parse(ct, &body) {
        Ok(p) => p,
        Err(e) => return reply(400, json!({"lane": "rust", "error": e.to_string()})),
    };
    let Some(file) = parts.iter().find(|p| p.name == "file" && p.filename.is_some()) else {
        return reply(422, json!({"lane": "rust", "error": "send an image in the multipart field `file`"}));
    };
    if image_ext(&file.data).is_none() {
        return reply(422, json!({"lane": "rust", "error": "the file is not a png, jpeg, gif or webp image (checked by content, not by name)"}));
    }
    if d.list("uploads").await.map(|l| l.len()).unwrap_or(0) >= MAX_FILES {
        return reply(409, json!({"lane": "rust", "error": format!("demo storage is full ({MAX_FILES} files): delete some")}));
    }
    let original = file.filename.clone().unwrap_or_default();
    match Upload::from_multipart(&d, "uploads", ct, &body, "file").await {
        Ok(path) => {
            let exp = chrono::Utc::now().timestamp() + 60;
            reply(200, json!({
                "lane": "rust", "stored_as": path, "original_name": original, "bytes": file.data.len(),
                "disk": "public", "url": d.url(&path).ok(), "signed_url_60s": sd.temporary_url(&path, exp).ok(),
                "php_view": format!("/demo/rust-storage/file/{path}"),
                "note": "name and extension were chosen from the content; the client's file name is only echoed back",
            }))
        }
        Err(e) => fail(e),
    }
}

pub async fn uploads(State(s): State<AppState>, Query(q): Query<HashMap<String, String>>) -> Response {
    let (d, sd) = match (public(&s), signed(&s)) {
        (Ok(d), Ok(sd)) => (d, sd),
        (Err(e), _) | (_, Err(e)) => return fail(e),
    };
    let ttl = q.get("ttl").and_then(|t| t.parse::<i64>().ok()).unwrap_or(60).clamp(1, 3600);
    let exp = chrono::Utc::now().timestamp() + ttl;
    let mut files = vec![];
    for p in d.list("uploads").await.unwrap_or_default() {
        let size = d.size(&p).await.unwrap_or(0);
        files.push(json!({"path": p, "bytes": size, "image": is_image(&p), "php_view": format!("/demo/rust-storage/file/{p}"), "signed_url": sd.temporary_url(&p, exp).ok()}));
    }
    reply(200, json!({"lane": "rust", "disk": "public", "ttl": ttl, "files": files}))
}

#[derive(Deserialize)]
pub struct PathQ {
    path: String,
}

pub async fn delete_upload(State(s): State<AppState>, h: HeaderMap, Query(q): Query<PathQ>) -> Response {
    if let Err(r) = lab::session_user(&s, &h).await {
        return r;
    }
    // normalize first so `uploads/../x` cannot pass the prefix check; only direct children of uploads/
    let p = match laneshift::storage::normalize_path(&q.path) {
        Ok(p) if p.starts_with("uploads/") && !p["uploads/".len()..].contains('/') => p,
        _ => return reply(422, json!({"lane": "rust", "error": "only files directly in uploads/ can be deleted here"})),
    };
    match public(&s) {
        Ok(d) => match d.delete(&p).await {
            Ok(()) => reply(200, json!({"lane": "rust", "deleted": p})),
            Err(e) => fail(e),
        },
        Err(e) => fail(e),
    }
}

/// `GET /lane/rust/signed/{path}?expires=..&signature=..`: what a signed local URL points at.
pub async fn signed_file(State(s): State<AppState>, Path(path): Path<String>, OriginalUri(uri): OriginalUri) -> Response {
    let d = match signed(&s) {
        Ok(d) => d,
        Err(e) => return fail(e),
    };
    let raw = uri.path().trim_start_matches("/lane/rust/signed/");
    let url = format!("{}/lane/rust/signed/{raw}?{}", app_url(), uri.query().unwrap_or(""));
    if let Err(why) = d.verify_signed_url(&url) {
        let code = if why == "expired" { 410 } else { 403 };
        return reply(code, json!({"lane": "rust", "error": format!("{why} signature"), "checked": url}));
    }
    match d.get(&path).await {
        Ok(bytes) => {
            let ext = path.rsplit('.').next().unwrap_or("");
            let mut r = (StatusCode::OK, bytes).into_response();
            let h = r.headers_mut();
            h.insert(header::CONTENT_TYPE, HeaderValue::from_static(laneshift::storage::mime_for(if ext == "jpeg" { "jpg" } else { ext })));
            h.insert("x-content-type-options", HeaderValue::from_static("nosniff"));
            h.insert("content-security-policy", HeaderValue::from_static("default-src 'none'; sandbox"));
            h.insert("x-served-by", HeaderValue::from_static("rust"));
            r
        }
        Err(_) => reply(404, json!({"lane": "rust", "error": "no such file"})),
    }
}

/// A presigned S3 GET with throwaway credentials: shows the SigV4 URL; nothing is sent to AWS.
pub async fn s3_presign(Query(q): Query<PathQ>) -> Response {
    let cfg = DiskCfg {
        driver: "s3".into(), bucket: "laneshift-demo".into(), region: "eu-west-1".into(),
        key: "AKIAIOSFODNN7EXAMPLE".into(), secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY".into(), ..Default::default()
    };
    let d = Disk::new("s3", cfg, "", &[]).unwrap();
    let now = chrono::Utc::now();
    match d.temporary_url_at(&q.path, now.timestamp() + 300, now) {
        Ok(url) => {
            let qs: serde_json::Map<String, J> = url.split_once('?').map(|x| x.1).unwrap_or("").split('&').filter_map(|p| p.split_once('=')).map(|(k, v)| (k.to_string(), json!(v))).collect();
            reply(200, json!({"lane": "rust", "url": url, "query": qs, "public_url": d.url(&q.path).ok(),
                "note": "throwaway example credentials; the signature is valid SigV4 for them, no request is made to AWS"}))
        }
        Err(e) => reply(422, json!({"lane": "rust", "error": e.to_string()})),
    }
}

// ------------------------------------------------------------------ broadcasting

struct Sub {
    socket_id: String,
    channels: HashMap<String, Option<String>>, // channel -> presence channel_data
    tx: UnboundedSender<String>,
}
#[derive(Default)]
struct Hub {
    subs: Mutex<Vec<Sub>>,
    log: Mutex<VecDeque<J>>,
}
fn hub() -> &'static Hub {
    static H: OnceLock<Hub> = OnceLock::new();
    H.get_or_init(Hub::default)
}

/// Real server when `broadcast.app_id` is configured, else the receiver below on this lane's own port.
fn target(s: &AppState) -> (Broadcast, bool) {
    let c = &s.ls.config().broadcast;
    if !c.app_id.is_empty() && !c.key.is_empty() {
        return (Broadcast::new(c), false);
    }
    (builtin(), true)
}
/// Receiver secret: `hex(hmac_sha256(raw APP_KEY, "laneshift-demo-broadcast"))`, the same in the PHP, Rust and Go lanes so any
/// lane can send a genuine signed event to another's receiver. APP_KEY itself is never the secret. Random if APP_KEY is unusable.
pub fn init_secret(app_key: &str) {
    use base64::{engine::general_purpose::STANDARD as B64, Engine};
    use hmac::{Hmac, Mac};
    let k = app_key.trim();
    let raw = match k.strip_prefix("base64:") {
        Some(b) => B64.decode(b).unwrap_or_default(),
        None => k.as_bytes().to_vec(),
    };
    if raw.is_empty() {
        return;
    }
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(&raw).expect("hmac accepts any key length");
    m.update(b"laneshift-demo-broadcast");
    let hex: String = m.finalize().into_bytes().iter().map(|b| format!("{b:02x}")).collect();
    let _ = S.set(hex);
}
static S: OnceLock<String> = OnceLock::new();
fn secret() -> &'static str {
    S.get_or_init(|| {
        use rand::{distributions::Alphanumeric, Rng};
        rand::thread_rng().sample_iter(Alphanumeric).take(32).map(char::from).collect()
    })
}
fn builtin() -> Broadcast {
    let port = std::env::var("PORT").ok().and_then(|p| p.parse().ok()).unwrap_or(7001);
    Broadcast::new(&BroadcastCfg {
        driver: "reverb".into(), app_id: "laneshift-demo".into(), key: "laneshift-key".into(), secret: secret().into(),
        host: "127.0.0.1".into(), port, scheme: "http".into(),
    })
}

#[derive(Deserialize)]
pub struct SendBody {
    channel: String,
    event: String,
    message: String,
    socket_id: Option<String>,
}

pub async fn send(State(s): State<AppState>, h: HeaderMap, Json(b): Json<SendBody>) -> Response {
    let sess = match lab::session_user(&s, &h).await {
        Ok(x) => x,
        Err(r) => return r,
    };
    if !laneshift::broadcast::normalize_channel_name(&b.channel).starts_with("demo.") {
        return reply(403, json!({"lane": "rust", "error": "the demo only broadcasts on demo.* channels"}));
    }
    let (bc, is_builtin) = target(&s);
    let data = json!({"message": b.message, "from": "rust", "user_id": sess.user_id});
    let ts = chrono::Utc::now().timestamp();
    let reqs = match bc.prepare_event(&[b.channel.as_str()], &b.event, &data, b.socket_id.as_deref().filter(|x| !x.is_empty()), ts) {
        Ok(r) => r,
        Err(e) => return reply(422, json!({"lane": "rust", "error": e.to_string()})),
    };
    let r = &reqs[0];
    let t0 = std::time::Instant::now();
    let sent = bc.send(r).await;
    let ms = t0.elapsed().as_secs_f64() * 1000.0;
    let delivered = hub().log.lock().unwrap().back().cloned();
    let request = json!({"method": "POST", "url": r.url, "body": r.body, "body_md5": r.body_md5, "string_to_sign": r.string_to_sign, "auth_signature": r.auth_signature});
    let receiver = if is_builtin { "built-in Pusher-protocol receiver (Reverb is not configured)" } else { "the Reverb/Pusher server from the broadcast config" };
    match sent {
        Ok(resp) => reply(200, json!({
            "lane": "rust", "receiver": receiver, "request": request, "response": resp, "ms": ms,
            "delivery": if is_builtin { delivered.unwrap_or(J::Null) } else { J::Null },
        })),
        Err(e) => reply(502, json!({"lane": "rust", "error": e.to_string(), "request": request, "receiver": receiver})),
    }
}

#[derive(Deserialize)]
pub struct AuthForm {
    socket_id: String,
    channel_name: String,
}

/// `POST /lane/rust/broadcast/auth`, what `/broadcasting/auth` does in Laravel: needs the PHP session.
pub async fn auth(State(s): State<AppState>, h: HeaderMap, axum::Form(f): axum::Form<AuthForm>) -> Response {
    let sess = match lab::session_user(&s, &h).await {
        Ok(x) => x,
        Err(r) => return r,
    };
    let uid = sess.user_id.unwrap();
    let name: Option<(String,)> = sqlx::query_as("SELECT name FROM users WHERE id = ?").bind(&uid).fetch_optional(&s.pool).await.ok().flatten();
    let user = PresenceUser { id: uid,info: Some(json!({"name": name.map(|n| n.0).unwrap_or_default()})) };
    // authorization: any logged-in user may join `private-demo.*` / `presence-demo.*`
    if !(f.channel_name.starts_with("private-demo.") || f.channel_name.starts_with("presence-demo.")) {
        return reply(403, json!({"lane": "rust", "error": "only private-demo.* and presence-demo.* channels are authorized here"}));
    }
    match target(&s).0.auth(&f.channel_name, &f.socket_id, Some(&user)) {
        Ok(v) => reply(200, v),
        Err(e) => reply(422, json!({"lane": "rust", "error": e.to_string()})),
    }
}

/// `POST /apps/{app_id}/events`: the Pusher HTTP API the broadcaster calls.
pub async fn receive(Path(app_id): Path<String>, OriginalUri(uri): OriginalUri, body: Bytes) -> Response {
    let bc = builtin();
    let path = uri.path().to_string();
    let q: Vec<(String, String)> = uri.query().unwrap_or("").split('&').filter_map(|p| p.split_once('=')).map(|(k, v)| (k.into(), v.into())).collect();
    let verdict = if app_id != bc.config().app_id { Err("unknown app".to_string()) } else { bc.verify_request("POST", &path, &q, &body, chrono::Utc::now().timestamp()) };
    let mut entry = json!({"at": chrono::Utc::now().to_rfc3339(), "path": path, "signature_ok": verdict.is_ok(), "bytes": body.len()});
    if let Err(why) = &verdict {
        entry["error"] = json!(why);
        push_log(entry);
        return (StatusCode::UNAUTHORIZED, why.clone()).into_response();
    }
    let ev: J = serde_json::from_slice(&body).unwrap_or(J::Null);
    let chans: Vec<String> = match (ev["channel"].as_str(), ev["channels"].as_array()) {
        (Some(c), _) => vec![c.into()],
        (_, Some(a)) => a.iter().filter_map(|c| c.as_str().map(String::from)).collect(),
        _ => vec![],
    };
    let except = ev["socket_id"].as_str().unwrap_or("").to_string();
    let mut delivered = 0;
    for sub in hub().subs.lock().unwrap().iter().filter(|x| x.socket_id != except) {
        for c in chans.iter().filter(|c| sub.channels.contains_key(*c)) {
            let frame = json!({"event": ev["name"], "channel": c, "data": ev["data"]}).to_string();
            if sub.tx.send(frame).is_ok() {
                delivered += 1;
            }
        }
    }
    entry["event"] = ev["name"].clone();
    entry["channels"] = json!(chans);
    entry["delivered_to_sockets"] = json!(delivered);
    push_log(entry);
    Json(json!({})).into_response()
}

fn push_log(e: J) {
    let mut l = hub().log.lock().unwrap();
    l.push_back(e);
    while l.len() > 20 {
        l.pop_front();
    }
}

pub async fn log() -> Response {
    reply(200, json!({"lane": "rust", "requests": hub().log.lock().unwrap().iter().cloned().collect::<Vec<_>>(),
        "sockets": hub().subs.lock().unwrap().len()}))
}

/// Pusher client protocol: connection_established, subscribe (with auth for private/presence), ping.
pub async fn ws(up: WebSocketUpgrade) -> Response {
    up.on_upgrade(socket)
}

async fn socket(mut ws: WebSocket) {
    let bc = builtin();
    let socket_id = format!("{}.{}", rand::random::<u32>() % 900_000 + 100_000, rand::random::<u32>() % 900_000 + 100_000);
    let (tx, mut rx) = unbounded_channel::<String>();
    hub().subs.lock().unwrap().push(Sub { socket_id: socket_id.clone(), channels: HashMap::new(), tx });
    let hello = json!({"event": "pusher:connection_established", "data": json!({"socket_id": socket_id, "activity_timeout": 30}).to_string()});
    let _ = ws.send(Message::Text(hello.to_string().into())).await;
    loop {
        tokio::select! {
            Some(frame) = rx.recv() => { if ws.send(Message::Text(frame.into())).await.is_err() { break; } }
            msg = ws.recv() => {
                let t = match msg {
                    Some(Ok(Message::Text(t))) => t,
                    Some(Ok(Message::Close(_))) | None | Some(Err(_)) => break,
                    _ => continue,
                };
                let m: J = serde_json::from_str(&t).unwrap_or(J::Null);
                let out = match m["event"].as_str() {
                    Some("pusher:ping") => Some(json!({"event": "pusher:pong", "data": "{}"})),
                    Some("pusher:subscribe") => {
                        let ch = m["data"]["channel"].as_str().unwrap_or("").to_string();
                        let guarded = ch.starts_with("private-") || ch.starts_with("presence-");
                        let cdata = m["data"]["channel_data"].as_str().map(String::from);
                        let ok = !guarded || bc.verify_auth(&ch, &socket_id, m["data"]["auth"].as_str().unwrap_or(""), cdata.as_deref());
                        if !ok {
                            Some(json!({"event": "pusher:error", "data": json!({"code": 4009, "message": format!("Connection is unauthorized for {ch}")}).to_string()}))
                        } else {
                            let mut subs = hub().subs.lock().unwrap();
                            if let Some(me) = subs.iter_mut().find(|x| x.socket_id == socket_id) {
                                me.channels.insert(ch.clone(), cdata);
                            }
                            let data = if ch.starts_with("presence-") {
                                let members: Vec<J> = subs.iter().filter_map(|x| x.channels.get(&ch).cloned().flatten()).filter_map(|d| serde_json::from_str(&d).ok()).collect();
                                let ids: Vec<J> = members.iter().map(|m| m["user_id"].clone()).collect();
                                let hash: serde_json::Map<String, J> = members.iter().map(|m| (m["user_id"].as_str().unwrap_or("").to_string(), m["user_info"].clone())).collect();
                                json!({"presence": {"count": ids.len(), "ids": ids, "hash": hash}}).to_string()
                            } else { "{}".into() };
                            Some(json!({"event": "pusher_internal:subscription_succeeded", "channel": ch, "data": data}))
                        }
                    }
                    Some("pusher:unsubscribe") => {
                        let ch = m["data"]["channel"].as_str().unwrap_or("");
                        if let Some(me) = hub().subs.lock().unwrap().iter_mut().find(|x| x.socket_id == socket_id) { me.channels.remove(ch); }
                        None
                    }
                    _ => None,
                };
                if let Some(r) = out { if ws.send(Message::Text(r.to_string().into())).await.is_err() { break; } }
            }
            _ = tokio::time::sleep(Duration::from_secs(120)) => break,
        }
    }
    hub().subs.lock().unwrap().retain(|x| x.socket_id != socket_id);
}
