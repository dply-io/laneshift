//! `app.flag("beta").on_for(user)`: shared feature flags. A stored object `{enabled, percentage, users, lanes}` is evaluated
//! per ARCHITECTURE §18 (`crc32("<name>:<user>") % 100 < percentage`); anything else is plain truthiness.
use super::App;
use crate::{flags::truthy, Result, LANE};
use serde_json::Value as J;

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

pub(crate) fn evaluate(name: &str, v: &J, user: Option<i64>) -> bool {
    let Some(o) = v.as_object().filter(|o| ["enabled", "percentage", "users", "lanes"].iter().any(|k| o.contains_key(*k))) else {
        return truthy(v);
    };
    if !o.get("enabled").is_some_and(truthy) {
        return false;
    }
    let uid = user.map(|u| u.to_string());
    let list = |k: &str| o.get(k).and_then(J::as_array).map(|a| a.iter().filter_map(|x| x.as_str().map(String::from).or_else(|| x.as_i64().map(|i| i.to_string()))).collect::<Vec<_>>());
    if let (Some(u), Some(users)) = (&uid, list("users")) {
        if users.contains(u) {
            return true;
        }
    }
    if let Some(lanes) = list("lanes").filter(|l| !l.is_empty()) {
        if !lanes.iter().any(|l| l == LANE) {
            return false;
        }
    }
    let pct = o.get("percentage").and_then(J::as_i64).unwrap_or(100);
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
        self.on_for(None::<i64>).await
    }
    /// raw: `flags.value(name)` + the §18 rules
    pub async fn on_for(&self, user: impl Into<Option<i64>>) -> Result<bool> {
        let f = self.flags.as_ref().ok_or_else(|| crate::Error::Config("redis.url (or REDIS_URL) not set".into()))?;
        Ok(f.value(&self.name).await?.is_some_and(|v| evaluate(&self.name, &v, user.into())))
    }
}
