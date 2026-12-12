//! Laravel Redis cache store + `RedisLock`, byte-compatible with PHP's keys and value encoding.
use crate::{php, Laneshift, Result, Value};
use rand::{distributions::Alphanumeric, Rng};
use redis::aio::ConnectionManager;
use std::{future::Future, time::Duration};

#[derive(Clone)]
pub struct Cache {
    conn: ConnectionManager,
    ls: Laneshift,
}

impl Cache {
    pub(crate) fn new(ls: &Laneshift) -> Result<Self> {
        Ok(Self { conn: ls.cache_redis()?, ls: ls.clone() })
    }
    fn key(&self, k: &str) -> String {
        self.ls.config().cache_key(k)
    }

    pub async fn get(&self, key: &str) -> Result<Option<Value>> {
        let raw: Option<Vec<u8>> = redis::cmd("GET").arg(self.key(key)).query_async(&mut self.conn.clone()).await?;
        raw.map(|r| decode(&r)).transpose()
    }

    pub async fn put(&self, key: &str, value: &Value, ttl: Duration) -> Result<()> {
        let secs = ttl.as_secs_f64().ceil().max(1.0) as u64;
        redis::cmd("SETEX").arg(self.key(key)).arg(secs).arg(encode(value)).query_async::<()>(&mut self.conn.clone()).await?;
        Ok(())
    }

    /// Laravel `Cache::add`: store only if the key is absent. True if stored.
    pub async fn add(&self, key: &str, value: &Value, ttl: Duration) -> Result<bool> {
        let secs = ttl.as_secs_f64().ceil().max(1.0) as u64;
        let r: Option<String> =
            redis::cmd("SET").arg(self.key(key)).arg(encode(value)).arg("EX").arg(secs).arg("NX").query_async(&mut self.conn.clone()).await?;
        Ok(r.is_some())
    }

    /// Laravel `Cache::increment` on the Redis store (`INCRBY`, creates the key without TTL if absent).
    pub async fn increment(&self, key: &str, by: i64) -> Result<i64> {
        Ok(redis::cmd("INCRBY").arg(self.key(key)).arg(by).query_async(&mut self.conn.clone()).await?)
    }

    pub async fn forget(&self, key: &str) -> Result<bool> {
        let n: i64 = redis::cmd("DEL").arg(self.key(key)).query_async(&mut self.conn.clone()).await?;
        Ok(n > 0)
    }

    pub async fn remember<F, Fut>(&self, key: &str, ttl: Duration, f: F) -> Result<Value>
    where
        F: FnOnce() -> Fut,
        Fut: Future<Output = Value>,
    {
        if let Some(v) = self.get(key).await? {
            return Ok(v);
        }
        let v = f().await;
        self.put(key, &v, ttl).await?;
        Ok(v)
    }
}

/// Laravel stores finite numbers raw and everything else serialized.
fn encode(v: &Value) -> Vec<u8> {
    match v {
        Value::Int(i) => i.to_string().into_bytes(),
        Value::Float(f) if f.is_finite() => f.to_string().into_bytes(),
        _ => php::serialize(v),
    }
}

fn decode(raw: &[u8]) -> Result<Value> {
    if let Some(s) = std::str::from_utf8(raw).ok().filter(|s| !s.is_empty()) {
        if let Ok(i) = s.parse::<i64>() {
            return Ok(Value::Int(i));
        }
        if !s.contains(|c: char| c.is_alphabetic() && c != 'e' && c != 'E') {
            if let Ok(f) = s.parse::<f64>() {
                return Ok(Value::Float(f));
            }
        }
    }
    php::unserialize(raw)
}

/// Namespace for `Lock::acquire`, mirroring Laravel's `Cache::lock($name, $seconds)->get()`.
pub struct Lock;

/// Held lock. Call [`Guard::release`]; if dropped it expires on its own at the TTL.
pub struct Guard {
    conn: ConnectionManager,
    key: String,
    owner: String,
}

const RELEASE: &str = "if redis.call('get', KEYS[1]) == ARGV[1] then return redis.call('del', KEYS[1]) else return 0 end";

impl Lock {
    pub async fn acquire(cache: &Cache, name: &str, ttl: Duration) -> Result<Option<Guard>> {
        let owner: String = rand::thread_rng().sample_iter(Alphanumeric).take(16).map(char::from).collect();
        let key = cache.key(name);
        // Laravel's `lock_connection`, which a stock app sets to `default` rather than the cache's
        let mut conn = cache.ls.lock_redis()?;
        let ok: Option<String> = redis::cmd("SET")
            .arg(&key)
            .arg(&owner)
            .arg("NX")
            .arg("PX")
            .arg(ttl.as_millis().max(1) as u64)
            .query_async(&mut conn)
            .await?;
        Ok(ok.map(|_| Guard { conn, key, owner }))
    }
}

impl Guard {
    pub fn owner(&self) -> &str {
        &self.owner
    }
    /// Compare-and-delete; false if the lock expired or someone else owns it now.
    pub async fn release(self) -> Result<bool> {
        let n: i64 = redis::Script::new(RELEASE).key(&self.key).arg(&self.owner).invoke_async(&mut self.conn.clone()).await?;
        Ok(n > 0)
    }
}
