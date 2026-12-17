//! Broadcasting over the Pusher protocol (Reverb speaks it too), byte-compatible with Laravel's
//! `PusherBroadcaster` and the `pusher/pusher-php-server` SDK it wraps (feature 28).
use crate::{config::BroadcastCfg, php::json_encode as php_json, Error, Result};
use hmac::{Hmac, Mac};
use md5::{Digest, Md5};
use serde_json::{json, Value};
use sha2::Sha256;

fn err(m: impl Into<String>) -> Error {
    Error::Broadcast(m.into())
}
fn sign(secret: &str, msg: &str) -> String {
    let mut m = Hmac::<Sha256>::new_from_slice(secret.as_bytes()).expect("hmac takes any key length");
    m.update(msg.as_bytes());
    hex::encode(m.finalize().into_bytes())
}

/// What Laravel does with the prefix of a channel name.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ChannelKind {
    Public,
    Private,
    PrivateEncrypted,
    Presence,
}

impl ChannelKind {
    pub fn of(name: &str) -> Self {
        if name.starts_with("private-encrypted-") {
            Self::PrivateEncrypted
        } else if name.starts_with("private-") {
            Self::Private
        } else if name.starts_with("presence-") {
            Self::Presence
        } else {
            Self::Public
        }
    }
    /// `BroadcastManager`'s `isGuardedChannel`: only `private-*` and `presence-*` go through authorization.
    pub fn guarded(self) -> bool {
        self != Self::Public
    }
}

/// `Broadcaster::normalizeChannelName` for Pusher: the name without `private-`/`presence-`, as channel
/// authorization callbacks are registered (`orders.{id}`, not `private-orders.{id}`).
pub fn normalize_channel_name(name: &str) -> &str {
    name.strip_prefix("private-encrypted-").or_else(|| name.strip_prefix("private-")).or_else(|| name.strip_prefix("presence-")).unwrap_or(name)
}

/// Pusher's channel rule: `[-a-zA-Z0-9_=@,.;]+` (a leading `#` is allowed), at most 164 characters.
pub fn valid_channel(name: &str) -> bool {
    let n = name.strip_prefix('#').unwrap_or(name);
    !n.is_empty() && name.len() <= 164 && n.chars().all(|c| c.is_ascii_alphanumeric() || "-_=@,.;".contains(c))
}
/// `123.456`
pub fn valid_socket_id(id: &str) -> bool {
    matches!(id.split_once('.'), Some((a, b)) if !a.is_empty() && !b.is_empty() && a.bytes().all(|c| c.is_ascii_digit()) && b.bytes().all(|c| c.is_ascii_digit()))
}

/// The member a presence channel authorizes. `info` is dropped when empty, like the SDK does.
#[derive(Debug, Clone)]
pub struct PresenceUser {
    pub id: String,
    pub info: Option<Value>,
}

/// A fully signed `POST /apps/{id}/events`, ready to send (or to display).
#[derive(Debug, Clone)]
pub struct SignedRequest {
    pub url: String,
    pub body: String,
    pub body_md5: String,
    pub string_to_sign: String,
    pub auth_signature: String,
    /// Final query parameters in the order they are sent.
    pub query: Vec<(String, String)>,
}

#[derive(Clone)]
pub struct Broadcast {
    cfg: BroadcastCfg,
}

impl Broadcast {
    pub fn new(cfg: &BroadcastCfg) -> Self {
        Self { cfg: cfg.clone() }
    }
    pub fn config(&self) -> &BroadcastCfg {
        &self.cfg
    }

    /// Signed requests for `PusherBroadcaster::broadcast`: channels are chunked by 100, `data` is sent as a JSON
    /// string, one channel is `channel`, several are `channels`, `socket_id` excludes the sender.
    pub fn prepare_event(&self, channels: &[&str], event: &str, data: &Value, socket_id: Option<&str>, timestamp: i64) -> Result<Vec<SignedRequest>> {
        if channels.is_empty() {
            return Err(err("no channels"));
        }
        if self.cfg.app_id.is_empty() || self.cfg.key.is_empty() || self.cfg.secret.is_empty() {
            return Err(err("broadcast app_id/key/secret are not configured"));
        }
        if let Some(bad) = channels.iter().find(|c| !valid_channel(c)) {
            return Err(err(format!("Invalid channel name {bad}")));
        }
        if let Some(s) = socket_id.filter(|s| !valid_socket_id(s)) {
            return Err(err(format!("Invalid socket ID {s}")));
        }
        let data_str = php_json(data); // keeps the md5'd body identical to PHP's
        channels
            .chunks(100)
            .map(|chunk| {
                let mut body = format!("{{\"name\":{},\"data\":{}", php_json(&json!(event)), php_json(&json!(data_str)));
                if let [one] = chunk {
                    body += &format!(",\"channel\":{}", php_json(&json!(one)));
                } else {
                    body += &format!(",\"channels\":{}", php_json(&json!(chunk)));
                }
                if let Some(s) = socket_id {
                    body += &format!(",\"socket_id\":{}", php_json(&json!(s)));
                }
                body.push('}');
                Ok(self.sign_post(&format!("/apps/{}/events", self.cfg.app_id), body, timestamp))
            })
            .collect()
    }

    /// `Pusher::build_auth_query_params`: sorted `auth_key, auth_timestamp, auth_version, body_md5`, signed over
    /// `POST\n<path>\n<k=v&...>`.
    pub fn sign_post(&self, path: &str, body: String, timestamp: i64) -> SignedRequest {
        let md5 = hex::encode(Md5::digest(body.as_bytes()));
        let params = vec![
            ("auth_key".to_string(), self.cfg.key.clone()),
            ("auth_timestamp".into(), timestamp.to_string()),
            ("auth_version".into(), "1.0".into()),
            ("body_md5".into(), md5.clone()),
        ];
        let canon = params.iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join("&");
        let string_to_sign = format!("POST\n{path}\n{canon}");
        let sig = sign(&self.cfg.secret, &string_to_sign);
        let mut query = params;
        query.push(("auth_signature".into(), sig.clone()));
        let qs = query.iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join("&");
        SignedRequest { url: format!("{}{path}?{qs}", self.cfg.base_url()), body, body_md5: md5, string_to_sign, auth_signature: sig, query }
    }

    pub async fn send(&self, req: &SignedRequest) -> Result<Value> {
        let r = reqwest::Client::new()
            .post(&req.url)
            .header("content-type", "application/json")
            .header("x-pusher-library", "laneshift-rust")
            .body(req.body.clone())
            .timeout(std::time::Duration::from_secs(5))
            .send()
            .await
            .map_err(|e| err(e.to_string()))?;
        let status = r.status();
        let text = r.text().await.map_err(|e| err(e.to_string()))?;
        if status.as_u16() != 200 {
            return Err(err(format!("{} {}", status.as_u16(), text.chars().take(200).collect::<String>())));
        }
        serde_json::from_str(&text).map_err(|_| err("response is not JSON"))
    }

    /// `broadcast(channels, event, payload, socket)`: sign and POST. Returns the server's JSON reply.
    pub async fn event(&self, channels: &[&str], event: &str, data: &Value, socket_id: Option<&str>) -> Result<Value> {
        let mut last = json!({});
        for req in self.prepare_event(channels, event, data, socket_id, chrono::Utc::now().timestamp())? {
            last = self.send(&req).await?;
        }
        Ok(last)
    }

    /// Server side of the HTTP API (what Reverb/Pusher do): check `auth_key`, `auth_version`, `body_md5`, a
    /// timestamp within 600 s and the HMAC over `METHOD\npath\nsorted-query`. `query` excludes nothing: pass it all.
    pub fn verify_request(&self, method: &str, path: &str, query: &[(String, String)], body: &[u8], now: i64) -> std::result::Result<(), String> {
        let mut q: Vec<(String, String)> = query.to_vec();
        let sig = q.iter().position(|(k, _)| k == "auth_signature").map(|i| q.remove(i).1).ok_or("missing auth_signature")?;
        let get = |k: &str| q.iter().find(|(n, _)| n == k).map(|(_, v)| v.as_str()).ok_or(format!("missing {k}"));
        if get("auth_key")? != self.cfg.key {
            return Err("unknown auth_key".into());
        }
        if get("auth_version")? != "1.0" {
            return Err("unsupported auth_version".into());
        }
        if get("body_md5")? != hex::encode(Md5::digest(body)) {
            return Err("body_md5 does not match the body".into());
        }
        let ts: i64 = get("auth_timestamp")?.parse().map_err(|_| "bad auth_timestamp")?;
        if (ts - now).abs() > 600 {
            return Err("auth_timestamp is outside the 600 s window".into());
        }
        q.sort();
        let sts = format!("{method}\n{path}\n{}", q.iter().map(|(k, v)| format!("{k}={v}")).collect::<Vec<_>>().join("&"));
        use subtle::ConstantTimeEq;
        if bool::from(sign(&self.cfg.secret, &sts).as_bytes().ct_eq(sig.as_bytes())) { Ok(()) } else { Err("auth_signature does not match".into()) }
    }

    /// What a Pusher server checks when a client subscribes to a private/presence channel.
    pub fn verify_auth(&self, channel: &str, socket_id: &str, auth: &str, channel_data: Option<&str>) -> bool {
        use subtle::ConstantTimeEq;
        let msg = match channel_data {
            Some(d) => format!("{socket_id}:{channel}:{d}"),
            None => format!("{socket_id}:{channel}"),
        };
        let want = format!("{}:{}", self.cfg.key, sign(&self.cfg.secret, &msg));
        bool::from(want.as_bytes().ct_eq(auth.as_bytes()))
    }

    /// `validAuthenticationResponse`: `{"auth":"<key>:<sig>"}`; presence channels add `channel_data`
    /// (`{"user_id":..,"user_info":..}`, signed as `socket:channel:channel_data`). Public channels are refused
    /// like Laravel (they never reach the auth endpoint). Whether the user may join is the caller's decision.
    pub fn auth(&self, channel: &str, socket_id: &str, user: Option<&PresenceUser>) -> Result<Value> {
        if !valid_channel(channel) {
            return Err(err(format!("Invalid channel name {channel}")));
        }
        if !valid_socket_id(socket_id) {
            return Err(err(format!("Invalid socket ID {socket_id}")));
        }
        if !ChannelKind::of(channel).guarded() && !channel.starts_with("private") {
            return Err(err("public channels need no authorization"));
        }
        // Laravel: `str_starts_with(channel_name, 'private')` picks the plain private signature.
        if channel.starts_with("private") {
            let sig = sign(&self.cfg.secret, &format!("{socket_id}:{channel}"));
            return Ok(json!({"auth": format!("{}:{sig}", self.cfg.key)}));
        }
        let user = user.ok_or_else(|| err("presence channels need a user"))?;
        let mut data = serde_json::Map::new();
        data.insert("user_id".into(), json!(user.id));
        if let Some(info) = user.info.as_ref().filter(|i| !is_php_empty(i)) {
            data.insert("user_info".into(), info.clone());
        }
        let channel_data = php_json(&Value::Object(data));
        let sig = sign(&self.cfg.secret, &format!("{socket_id}:{channel}:{channel_data}"));
        Ok(json!({"auth": format!("{}:{sig}", self.cfg.key), "channel_data": channel_data}))
    }
}

/// PHP truthiness of a decoded JSON value (`if ($user_info)`).
fn is_php_empty(v: &Value) -> bool {
    match v {
        Value::Null => true,
        Value::Bool(b) => !b,
        Value::Number(n) => n.as_f64() == Some(0.0),
        Value::String(s) => s.is_empty() || s == "0",
        Value::Array(a) => a.is_empty(),
        Value::Object(o) => o.is_empty(),
    }
}
