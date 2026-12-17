//! Shared feature flags (ARCHITECTURE.md §18): flag `<name>` is the cache entry `<cache_prefix>laneshift:feature:<name>`
//! (PHP-serialized `['enabled', 'percentage', 'users', 'lanes']`, or a bare bool), names listed in `laneshift:feature-index`.
//! PHP writes (`Laneshift\Flags`, `artisan laneshift:flags`); lanes only read.
//! `active` is the §18 rules for a guest in this lane, `active_for` the same for a user. As in PHP's `Laneshift\Flags`, a flag is a bool or an array
//! (cast field by field); anything else, and a missing entry, is off.
use crate::{cache::Cache, Laneshift, Result};
use serde_json::Value;

#[derive(Clone)]
pub struct Flags {
    cache: Cache,
}

pub fn truthy(v: &Value) -> bool {
    match v {
        Value::Null => false,
        Value::Bool(b) => *b,
        Value::Number(n) => n.as_f64().is_some_and(|f| f != 0.0),
        Value::String(s) => !s.is_empty() && s != "0",
        Value::Array(a) => !a.is_empty(),
        Value::Object(o) => !o.is_empty(),
    }
}

const PREFIX: &str = "laneshift:feature:";
const INDEX: &str = "laneshift:feature-index";

impl Flags {
    pub(crate) fn new(ls: &Laneshift) -> Result<Self> {
        Ok(Self { cache: ls.cache()? })
    }

    /// The stored value as JSON (`None` = no such flag).
    pub async fn value(&self, name: &str) -> Result<Option<Value>> {
        Ok(self.cache.get(&format!("{PREFIX}{name}")).await?.map(|v| v.to_json()))
    }

    pub async fn active(&self, name: &str) -> Result<bool> {
        Ok(self.value(name).await?.is_some_and(|v| crate::helpers::flags::evaluate(name, &v, None)))
    }

    /// The §18 rules for a signed-in user in this lane (`users` list and percentage rollout).
    pub async fn active_for(&self, name: &str, user_id: impl std::fmt::Display) -> Result<bool> {
        let id = user_id.to_string();
        Ok(self.value(name).await?.is_some_and(|v| crate::helpers::flags::evaluate(name, &v, Some(&id))))
    }

    /// Every flag in the index, sorted by name.
    pub async fn all(&self) -> Result<Vec<(String, Value)>> {
        let names: Vec<String> = match self.cache.get(INDEX).await? {
            Some(crate::Value::Array(kv)) => kv.iter().filter_map(|(_, v)| v.as_str().map(String::from)).collect(),
            _ => vec![],
        };
        let mut out = vec![];
        for n in names {
            if let Some(v) = self.value(&n).await? {
                out.push((n, v));
            }
        }
        out.sort_by(|a, b| a.0.cmp(&b.0));
        Ok(out)
    }
}
