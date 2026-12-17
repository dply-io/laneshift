//! Laravel `Illuminate\Cache\RateLimiter` over the shared Redis cache: same keys (`<key>` hit counter and
//! `<key>:timer` reset timestamp, after `cleanRateLimiterKey`), same raw-integer values, same semantics, so
//! PHP and Rust hits add up. Covers the cache `RateLimiter` (what `throttle:` uses by default);
//! `ThrottleRequestsWithRedis`/`DurationLimiter` uses a different key layout and is not covered.
use crate::{cache::Cache, entities::ENTITY, Laneshift, Result, Value};
use md5::{Digest, Md5};
use std::time::Duration;

#[derive(Clone)]
pub struct RateLimiter {
    cache: Cache,
}

/// Outcome of [`RateLimiter::throttle`], i.e. what `ThrottleRequests` decides plus its response headers.
#[derive(Debug, Clone, PartialEq)]
pub struct Throttle {
    pub allowed: bool,
    pub limit: i64,
    pub remaining: i64,
    /// Seconds until the window resets (only when blocked, like Laravel's `Retry-After`).
    pub retry_after: Option<i64>,
}

impl Throttle {
    /// `X-RateLimit-*` / `Retry-After` headers exactly as `ThrottleRequests::getHeaders` builds them.
    pub fn headers(&self) -> Vec<(&'static str, String)> {
        let mut h = vec![("X-RateLimit-Limit", self.limit.to_string()), ("X-RateLimit-Remaining", self.remaining.to_string())];
        if let Some(r) = self.retry_after {
            h.push(("Retry-After", r.to_string()));
            h.push(("X-RateLimit-Reset", (now() + r).to_string()));
        }
        h
    }
}

fn now() -> i64 {
    std::time::SystemTime::now().duration_since(std::time::UNIX_EPOCH).map_or(0, |d| d.as_secs() as i64)
}

/// `preg_replace('/&([a-z])[a-z]+;/i', '$1', htmlentities($key))`.
pub fn clean_key(key: &str) -> String {
    let mut esc = String::with_capacity(key.len());
    for c in key.chars() {
        match c {
            '&' => esc.push_str("&amp;"),
            '<' => esc.push_str("&lt;"),
            '>' => esc.push_str("&gt;"),
            '"' => esc.push_str("&quot;"),
            '\'' => esc.push_str("&#039;"),
            c if c.is_ascii() => esc.push(c),
            c => match ENTITY.iter().find(|(k, _)| *k == c) {
                Some((_, r)) => esc.push_str(r),
                None => esc.push(c),
            },
        }
    }
    // The regex pass: `&` + letter + letters + `;` collapses to that first letter.
    let b = esc.as_bytes();
    let mut out = String::with_capacity(esc.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'&' && b.get(i + 1).is_some_and(u8::is_ascii_alphabetic) {
            let mut j = i + 2;
            while b.get(j).is_some_and(u8::is_ascii_alphabetic) {
                j += 1;
            }
            if j > i + 2 && b.get(j) == Some(&b';') {
                out.push(b[i + 1] as char);
                i = j + 1;
                continue;
            }
        }
        // copy one full char
        let ch = esc[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

/// Key a named limiter (`RateLimiter::for('api', ...)` + `throttle:api`) stores under: `md5(name . key)`.
pub fn named_key(limiter: &str, key: &str) -> String {
    hex::encode(Md5::digest(format!("{limiter}{key}")))
}

impl RateLimiter {
    pub fn new(ls: &Laneshift) -> Result<Self> {
        Ok(Self { cache: ls.cache()? })
    }

    pub async fn attempts(&self, key: &str) -> Result<i64> {
        Ok(self.cache.get(&clean_key(key)).await?.and_then(|v| v.as_i64()).unwrap_or(0))
    }

    /// `hit`: returns the new counter. Same call sequence as Laravel's `increment` (add timer, add counter, incr).
    pub async fn hit(&self, key: &str, decay: Duration) -> Result<i64> {
        self.increment(key, decay, 1).await
    }

    pub async fn increment(&self, key: &str, decay: Duration, amount: i64) -> Result<i64> {
        let key = clean_key(key);
        let timer = format!("{key}:timer");
        let (added, hits) = self.cache.add_add_increment(&timer, now() + decay.as_secs() as i64, &key, decay, amount).await?;
        if !added && hits == amount {
            self.cache.put(&key, &Value::Int(amount), decay).await?;
        }
        Ok(hits)
    }

    pub async fn too_many_attempts(&self, key: &str, max: i64) -> Result<bool> {
        if self.attempts(key).await? >= max {
            if self.cache.get(&format!("{}:timer", clean_key(key))).await?.is_some() {
                return Ok(true);
            }
            self.reset_attempts(key).await?;
        }
        Ok(false)
    }

    pub async fn remaining(&self, key: &str, max: i64) -> Result<i64> {
        // Laravel cleans the key, then `attempts` cleans it again: a key that changes when cleaned reads another counter.
        Ok((max - self.attempts(&clean_key(key)).await?).max(0))
    }

    pub async fn available_in(&self, key: &str) -> Result<i64> {
        let t = self.cache.get(&format!("{}:timer", clean_key(key))).await?.and_then(|v| v.as_i64()).unwrap_or(0);
        Ok((t - now()).max(0))
    }

    pub async fn reset_attempts(&self, key: &str) -> Result<bool> {
        self.cache.forget(&clean_key(key)).await
    }

    pub async fn clear(&self, key: &str) -> Result<()> {
        self.reset_attempts(key).await?;
        self.cache.forget(&format!("{}:timer", clean_key(key))).await?;
        Ok(())
    }

    /// One `ThrottleRequests::handleRequest` step for a single limit: block if over, otherwise hit.
    pub async fn throttle(&self, key: &str, max: i64, decay: Duration) -> Result<Throttle> {
        if self.too_many_attempts(key, max).await? {
            return Ok(Throttle { allowed: false, limit: max, remaining: 0, retry_after: Some(self.available_in(key).await?) });
        }
        self.hit(key, decay).await?;
        Ok(Throttle { allowed: true, limit: max, remaining: self.remaining(key, max).await?, retry_after: None })
    }
}
