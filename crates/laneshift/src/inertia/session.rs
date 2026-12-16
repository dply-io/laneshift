//! Inertia's view of the shared Laravel session: `errors`, `_old_input`, `inertia.flash_data`,
//! `inertia.clear_history`, `inertia.preserve_fragment` (note the dot keys are nested arrays in the payload,
//! exactly as `Arr::set` stores them), and Laravel's flash aging (`_flash.old` / `_flash.new`).
use super::InertiaResponse;
use crate::{php, session::decode_payload, Error, Laneshift, Result, Session, Value};
use http::HeaderMap;
use serde_json::{Map, Value as J};

/// `bag name -> field -> messages` in PHP order (a `ViewErrorBag`).
pub type ErrorBags = Vec<(String, Vec<(String, Vec<String>)>)>;

#[derive(Clone, Debug, Default, PartialEq)]
pub struct SessionState {
    pub errors: ErrorBags,
    pub old: Map<String, J>,
    pub flash: Map<String, J>,
    pub clear_history: bool,
    pub preserve_fragment: bool,
}

type Arr = Vec<(Value, Value)>;

fn key_str(k: &Value) -> String {
    match k {
        Value::Str(b) => String::from_utf8_lossy(b).into_owned(),
        Value::Int(i) => i.to_string(),
        _ => String::new(),
    }
}
fn find<'a>(a: &'a Arr, k: &str) -> Option<&'a Value> {
    a.iter().find(|(x, _)| key_str(x) == k).map(|(_, v)| v)
}
fn set(a: &mut Arr, k: &str, v: Value) {
    match a.iter_mut().find(|(x, _)| key_str(x) == k) {
        Some(e) => e.1 = v,
        None => a.push((Value::str(k), v)),
    }
}
/// `Arr::get` for `a.b`.
fn dot_get<'a>(a: &'a Arr, path: &str) -> Option<&'a Value> {
    let (head, rest) = path.split_once('.').map_or((path, None), |(h, r)| (h, Some(r)));
    let v = find(a, head)?;
    match (rest, v) {
        (None, v) => Some(v),
        (Some(r), Value::Array(inner)) => dot_get(inner, r),
        _ => None,
    }
}
/// `Arr::set` for `a.b`.
fn dot_set(a: &mut Arr, path: &str, v: Value) {
    match path.split_once('.') {
        None => set(a, path, v),
        Some((h, r)) => {
            if !matches!(find(a, h), Some(Value::Array(_))) {
                set(a, h, Value::Array(vec![]));
            }
            if let Some((_, Value::Array(inner))) = a.iter_mut().find(|(x, _)| key_str(x) == h) {
                dot_set(inner, r, v);
            }
        }
    }
}
fn dot_forget(a: &mut Arr, path: &str) {
    match path.split_once('.') {
        None => a.retain(|(x, _)| key_str(x) != path),
        Some((h, r)) => {
            if let Some((_, Value::Array(inner))) = a.iter_mut().find(|(x, _)| key_str(x) == h) {
                dot_forget(inner, r);
            }
        }
    }
}
fn str_list(v: Option<&Value>) -> Vec<String> {
    match v {
        Some(Value::Array(a)) => a.iter().filter_map(|(_, v)| v.as_str().map(String::from)).collect(),
        _ => vec![],
    }
}
fn list(v: &[String]) -> Value {
    Value::Array(v.iter().enumerate().map(|(i, s)| (Value::Int(i as i64), Value::str(s))).collect())
}
fn truthy(v: Option<&Value>) -> bool {
    matches!(v, Some(Value::Bool(true))) || matches!(v, Some(Value::Int(i)) if *i != 0)
}
fn json_obj(v: Option<&Value>) -> Map<String, J> {
    match v.map(|v| v.to_json()) {
        Some(J::Object(m)) => m,
        _ => Map::new(),
    }
}

impl SessionState {
    /// Extract Inertia's keys from a loaded session (any driver).
    pub fn from_session(s: &Session) -> Self {
        let mut st = SessionState::default();
        if !s.exists {
            return st;
        }
        // a ViewErrorBag object, or `{bag: {format, messages}}` in a JSON session
        let bags = match s.get("errors") {
            Some(Value::Object { props, .. }) => props.iter().find(|(k, _)| k == "bags").map(|(_, v)| v),
            v => v,
        };
        if let Some(Value::Array(bags)) = bags {
            for (name, bag) in bags {
                let mut fields = Vec::new();
                if let Some(Value::Array(msgs)) = bag.get("messages") {
                    for (f, m) in msgs {
                        fields.push((key_str(f), str_list(Some(m))));
                    }
                }
                st.errors.push((key_str(name), fields));
            }
        }
        st.old = json_obj(s.get("_old_input"));
        if let Some(Value::Array(inertia)) = s.get("inertia") {
            st.flash = json_obj(find(inertia, "flash_data"));
            st.clear_history = truthy(find(inertia, "clear_history"));
            st.preserve_fragment = truthy(find(inertia, "preserve_fragment"));
        }
        st
    }

    /// Load the session, extract the state, then age flash data as the end of this request would
    /// (Redis driver; other drivers are read-only and are not aged).
    pub async fn read(ls: &Laneshift, headers: &HeaderMap) -> Result<(Session, SessionState)> {
        let s = Session::load(ls, headers).await?;
        let st = Self::from_session(&s);
        if s.exists && matches!(ls.config().session.driver.as_str(), "redis" | "cache") {
            update(ls, &s.id, |a| {
                let flash = find(a, "_flash").and_then(|f| if let Value::Array(f) = f { Some(f.clone()) } else { None });
                let Some(f) = flash else { return false };
                let (old, new) = (str_list(find(&f, "old")), str_list(find(&f, "new")));
                if old.is_empty() && new.is_empty() {
                    return false;
                }
                for k in &old {
                    dot_forget(a, k);
                }
                set(a, "_flash", Value::Array(vec![(Value::str("old"), list(&new)), (Value::str("new"), list(&[]))]));
                true
            })
            .await?;
        }
        Ok((s, st))
    }

    fn is_empty(&self) -> bool {
        self.errors.is_empty() && self.old.is_empty() && self.flash.is_empty()
    }

    /// Flash this state for the next request: `errors` (ViewErrorBag), `_old_input`, `inertia.flash_data`,
    /// listed in `_flash.old` (the form Laravel leaves after aging at the end of the flashing request).
    pub async fn write_flash(&self, ls: &Laneshift, session_id: &str) -> Result<()> {
        if self.is_empty() {
            return Ok(());
        }
        update(ls, session_id, |a| {
            let mut keys = vec![];
            if !self.errors.is_empty() {
                set(a, "errors", view_error_bag(&self.errors));
                keys.push("errors".to_string());
            }
            if !self.old.is_empty() {
                set(a, "_old_input", (&J::Object(self.old.clone())).into());
                keys.push("_old_input".into());
            }
            if !self.flash.is_empty() {
                let mut merged = json_obj(dot_get(a, "inertia.flash_data"));
                merged.extend(self.flash.clone());
                dot_set(a, "inertia.flash_data", (&J::Object(merged)).into());
                keys.push("inertia.flash_data".into());
            }
            let f = find(a, "_flash").and_then(|f| if let Value::Array(f) = f { Some(f.clone()) } else { None }).unwrap_or_default();
            let mut old = str_list(find(&f, "old"));
            for k in keys {
                if !old.contains(&k) {
                    old.push(k);
                }
            }
            set(a, "_flash", Value::Array(vec![(Value::str("old"), list(&old)), (Value::str("new"), list(&str_list(find(&f, "new"))))]));
            true
        })
        .await
    }

    /// After `Inertia::finish`: re-flash what this request consumed when the response asks for it, and drop the
    /// one-shot keys rendering pulled.
    pub async fn commit(&self, ls: &Laneshift, session_id: &str, resp: &InertiaResponse) -> Result<()> {
        if resp.reflash {
            self.write_flash(ls, session_id).await?;
        }
        if let Some((url, route)) = &resp.previous_url {
            update(ls, session_id, |a| {
                dot_set(a, "_previous.url", Value::str(url));
                dot_set(a, "_previous.route", route.as_deref().map_or(Value::Null, Value::str));
                true
            })
            .await?;
        }
        if !resp.forget.is_empty() {
            update(ls, session_id, |a| {
                for k in &resp.forget {
                    dot_forget(a, k);
                }
                true
            })
            .await?;
        }
        Ok(())
    }

    /// Put `inertia.clear_history` (what `Inertia::clearHistory()` does).
    pub async fn set_clear_history(ls: &Laneshift, session_id: &str) -> Result<()> {
        update(ls, session_id, |a| {
            dot_set(a, "inertia.clear_history", Value::Bool(true));
            true
        })
        .await
    }
}

fn view_error_bag(e: &ErrorBags) -> Value {
    let bags = e
        .iter()
        .map(|(name, fields)| {
            let msgs = fields.iter().map(|(f, m)| (Value::str(f), list(m))).collect();
            let bag = Value::Object {
                class: "Illuminate\\Support\\MessageBag".into(),
                props: vec![
                    ("\0*\0messages".into(), Value::Array(msgs)),
                    ("\0*\0format".into(), Value::str(":message")),
                ],
            };
            (Value::str(name), bag)
        })
        .collect();
    Value::Object { class: "Illuminate\\Support\\ViewErrorBag".into(), props: vec![("\0*\0bags".into(), Value::Array(bags))] }
}

/// A `ViewErrorBag` as Laravel writes it into a JSON session (`Store::prepareErrorBagForSerialization`).
fn plain(v: &Value) -> Value {
    match v {
        Value::Object { class, props } if class.ends_with("ViewErrorBag") => props.first().map_or(Value::Null, |(_, bags)| plain(bags)),
        Value::Object { props, .. } => {
            Value::Array(props.iter().map(|(k, v)| (Value::str(k.rsplit('\0').next().unwrap_or(k)), plain(v))).collect())
        }
        Value::Array(kv) => Value::Array(kv.iter().map(|(k, v)| (k.clone(), plain(v))).collect()),
        v => v.clone(),
    }
}

/// Read-modify-write of the Redis session payload, keeping Laravel's serialization and wrapping.
async fn update(ls: &Laneshift, id: &str, f: impl FnOnce(&mut Arr) -> bool) -> Result<()> {
    let cfg = ls.config();
    if !matches!(cfg.session.driver.as_str(), "redis" | "cache") {
        return Err(Error::Config(format!("inertia session writes need the redis session driver, not '{}'", cfg.session.driver)));
    }
    let mut c = ls.session_redis()?;
    let key = cfg.cache_key(id);
    let raw: Option<Vec<u8>> = redis::cmd("GET").arg(&key).query_async(&mut c).await?;
    let Some(raw) = raw else { return Err(Error::Config("session not found in redis".into())) };
    let (v, double, json) = decode_payload(&raw)?;
    let Value::Array(mut a) = v else { return Err(Error::Php("session payload is not an array".into())) };
    if !f(&mut a) {
        return Ok(());
    }
    let data = Value::Array(a);
    let mut out = if json { serde_json::to_vec(&plain(&data).to_json())? } else { php::serialize(&data) };
    if double {
        out = php::serialize(&Value::Str(out));
    }
    // XX: never resurrect a session that logout/expiry deleted since we read it (the read-modify-write is not
    // atomic, as in Laravel's own handler).
    let set: Option<String> = redis::cmd("SET").arg(&key).arg(out).arg("XX").arg("EX").arg(cfg.session.lifetime * 60).query_async(&mut c).await?;
    set.map(|_| ()).ok_or_else(|| Error::Config("session vanished while updating it".into()))
}
