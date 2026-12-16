//! `app.cache()`: typed cache with plain-integer seconds. Values go through serde and are stored exactly like Laravel
//! stores them (ints raw, everything else PHP-serialized), so PHP reads what Rust wrote.
use super::App;
use crate::{php::Value as P, Cache, Result};
use serde::{de::DeserializeOwned, Serialize};
use serde_json::Value as J;
use std::{future::Future, time::Duration};

/// Helper over [`Cache`]. Cheap to clone.
#[derive(Clone)]
pub struct Store {
    raw: Option<Cache>,
}

#[doc(hidden)]
pub fn to_php(j: &J) -> P {
    match j {
        J::Null => P::Null,
        J::Bool(b) => P::Bool(*b),
        J::Number(n) => n.as_i64().map(P::Int).unwrap_or_else(|| P::Float(n.as_f64().unwrap_or(0.0))),
        J::String(s) => P::Str(s.as_bytes().to_vec()),
        J::Array(a) => P::Array(a.iter().enumerate().map(|(i, v)| (P::Int(i as i64), to_php(v))).collect()),
        J::Object(o) => P::Array(o.iter().map(|(k, v)| (P::Str(k.as_bytes().to_vec()), to_php(v))).collect()),
    }
}

fn pack<T: Serialize>(v: &T) -> Result<P> {
    Ok(to_php(&serde_json::to_value(v)?))
}
fn unpack<T: DeserializeOwned>(v: P) -> Result<T> {
    Ok(serde_json::from_value(v.to_json())?)
}

impl App {
    /// raw: `Cache` from `laneshift.cache()`
    pub fn cache(&self) -> Store {
        Store { raw: self.raw().cache().ok() }
    }
}

impl Store {
    /// The raw store, for `Value`-level access (errors when no Redis is configured).
    pub fn raw(&self) -> Result<&Cache> {
        self.raw.as_ref().ok_or_else(|| crate::Error::Config("redis.url (or REDIS_URL) not set".into()))
    }
    /// raw: `cache.get(key).await?` then `Value::to_json` + serde
    pub async fn get<T: DeserializeOwned>(&self, key: &str) -> Result<Option<T>> {
        self.raw()?.get(key).await?.map(unpack).transpose()
    }
    /// raw: `cache.put(key, &Value, Duration::from_secs(secs)).await?`
    pub async fn put<T: Serialize>(&self, key: &str, value: &T, secs: u64) -> Result<()> {
        self.raw()?.put(key, &pack(value)?, Duration::from_secs(secs)).await
    }
    /// Store only if absent. raw: `cache.add(..)`
    pub async fn add<T: Serialize>(&self, key: &str, value: &T, secs: u64) -> Result<bool> {
        self.raw()?.add(key, &pack(value)?, Duration::from_secs(secs)).await
    }
    /// raw: `cache.get(key).await?.is_some()`
    pub async fn has(&self, key: &str) -> Result<bool> {
        Ok(self.raw()?.get(key).await?.is_some())
    }
    /// raw: `cache.forget(key).await?`
    pub async fn forget(&self, key: &str) -> Result<bool> {
        self.raw()?.forget(key).await
    }
    /// raw: `cache.increment(key, by).await?`
    pub async fn increment(&self, key: &str, by: i64) -> Result<i64> {
        self.raw()?.increment(key, by).await
    }
    /// raw: `cache.remember(key, Duration::from_secs(secs), || async { Value }).await?`
    pub async fn remember<T, F, Fut>(&self, key: &str, secs: u64, f: F) -> Result<T>
    where
        T: Serialize + DeserializeOwned,
        F: FnOnce() -> Fut,
        Fut: Future<Output = T>,
    {
        if let Some(v) = self.get::<T>(key).await? {
            return Ok(v);
        }
        let v = f().await;
        self.put(key, &v, secs).await?;
        Ok(v)
    }

    /// `get` with a default. raw: `cache.get(key)` then `unwrap_or`
    pub async fn get_or<T: DeserializeOwned>(&self, key: &str, default: T) -> Result<T> {
        Ok(self.get(key).await?.unwrap_or(default))
    }
    /// Get and forget. raw: `cache.get(key)` + `cache.forget(key)`
    pub async fn pull<T: DeserializeOwned>(&self, key: &str) -> Result<Option<T>> {
        let v = self.get(key).await?;
        if v.is_some() {
            self.forget(key).await?;
        }
        Ok(v)
    }
    /// No expiry, like `Cache::forever`.
    pub async fn forever<T: Serialize>(&self, key: &str, value: &T) -> Result<()> {
        self.raw()?.forever(key, &pack(value)?).await
    }
    /// raw: `remember` with a huge TTL
    pub async fn remember_forever<T, F, Fut>(&self, key: &str, f: F) -> Result<T>
    where
        T: Serialize + DeserializeOwned,
        F: FnOnce() -> Fut,
        Fut: Future<Output = T>,
    {
        self.remember(key, 10 * 365 * 86400, f).await
    }
}
