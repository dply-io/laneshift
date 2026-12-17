//! `app.flag("beta").on_for(user)`: shared feature flags. A stored object `{enabled, percentage, users, lanes}` is evaluated
//! per ARCHITECTURE §18 (`crc32("<name>:<user>") % 100 < percentage`); anything else is plain truthiness.
use super::App;
use crate::{flags::truthy, Result, LANE};
use serde_json::Value as J;

/// What [`Flag::on_for`] takes: an integer or string id, or an `Option` of one (`None` = guest).
pub trait UserId {
    fn user_id(self) -> Option<String>;
}
macro_rules! user_id {
    ($($t:ty),*) => {$(impl UserId for $t {
        fn user_id(self) -> Option<String> {
            Some(self.to_string())
        }
    })*};
}
user_id!(i32, i64, u32, u64, &str, String, &String);
impl<T: UserId> UserId for Option<T> {
    fn user_id(self) -> Option<String> {
        self.and_then(UserId::user_id)
    }
}

pub struct Flag {
    flags: Option<crate::flags::Flags>,
    name: String,
}

impl App {
    /// raw: `laneshift.flags()?.active(name)`
    pub fn flag(&self, name: &str) -> Flag {
        Flag { flags: self.raw().flags().ok(), name: name.into() }
    }
}

pub(crate) fn crc32(data: &[u8]) -> u32 {
    let mut crc = !0u32;
    for b in data {
        crc ^= *b as u32;
        for _ in 0..8 {
            crc = (crc >> 1) ^ (0xEDB8_8320 & (!(crc & 1)).wrapping_add(1));
        }
    }
    !crc
}

/// PHP's `(int)`: the leading number of a string, 0 when there is none.
fn to_int(v: &J) -> i64 {
    static PREFIX: std::sync::LazyLock<regex::Regex> =
        std::sync::LazyLock::new(|| regex::Regex::new(r"^[ \t\n\r\x0B\x0C]*([+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)").unwrap());
    match v {
        J::Number(n) => n.as_i64().unwrap_or_else(|| n.as_f64().unwrap_or(0.0) as i64),
        J::String(s) => PREFIX.captures(s).and_then(|c| c[1].parse::<f64>().ok()).filter(|f| f.is_finite()).map_or(0, |f| f as i64),
        other => truthy(other) as i64,
    }
}

/// `strval` of one `users` / `lanes` entry.
fn strval(v: &J) -> String {
    match v {
        J::Null => String::new(),
        J::Bool(b) => if *b { "1".into() } else { String::new() },
        J::String(s) => s.clone(),
        J::Number(n) if n.is_i64() => n.to_string(),
        J::Number(n) => crate::php::float_string(n.as_f64().unwrap_or(0.0)),
        _ => "Array".into(),
    }
}

/// `array_map('strval', array_values((array) $v))`.
fn str_list(v: Option<&J>) -> Vec<String> {
    match v {
        None | Some(J::Null) => vec![],
        Some(J::Array(a)) => a.iter().map(strval).collect(),
        Some(J::Object(o)) => o.values().map(strval).collect(),
        Some(x) => vec![strval(x)],
    }
}

pub(crate) fn evaluate(name: &str, v: &J, user: Option<&str>) -> bool {
    let empty = serde_json::Map::new();
    // `Flags::get`: a bool is {enabled}, an array is cast field by field, anything else is no flag
    let o = match v {
        J::Bool(b) => return *b,
        J::Object(o) => o,
        J::Array(_) => &empty,
        _ => return false,
    };
    if !o.get("enabled").is_some_and(truthy) {
        return false;
    }
    let uid = user.filter(|u| !u.is_empty());
    if uid.is_some_and(|u| str_list(o.get("users")).iter().any(|x| x == u)) {
        return true;
    }
    let lanes = str_list(o.get("lanes"));
    if !lanes.is_empty() && !lanes.iter().any(|l| l == LANE) {
        return false;
    }
    let pct = o.get("percentage").filter(|p| !p.is_null()).map_or(100, to_int).clamp(0, 100);
    if pct >= 100 {
        return true;
    }
    match uid {
        Some(u) if pct > 0 => ((crc32(format!("{name}:{u}").as_bytes()) % 100) as i64) < pct,
        _ => false,
    }
}

impl Flag {
    /// For a guest / no user. raw: `flags.active(name)`
    pub async fn on(&self) -> Result<bool> {
        self.on_for(None::<String>).await
    }
    /// raw: `flags.value(name)` + the §18 rules. `user` is an id of any kind, or an `Option` of one.
    pub async fn on_for(&self, user: impl UserId) -> Result<bool> {
        let user = user.user_id();
        let f = self.flags.as_ref().ok_or_else(|| crate::Error::Config("redis.url (or REDIS_URL) not set".into()))?;
        Ok(f.value(&self.name).await?.is_some_and(|v| evaluate(&self.name, &v, user.as_deref())))
    }
}
