//! Tag invalidation for the proxy's response cache (feature 22). Entries live at
//! `<redis.prefix>laneshift:rcache:<hash>`, their tag index at `<redis.prefix>laneshift:rctag:<tag>` (a set of entry keys).
use crate::{Laneshift, Result};
use redis::aio::ConnectionManager;

pub const TAGS_HEADER: &str = "x-laneshift-cache-tags";

/// Atomically delete every entry in the tag set, then the set itself. Returns the number of entries removed.
const FORGET: &str = "local n = 0 for _, k in ipairs(redis.call('SMEMBERS', KEYS[1])) do n = n + redis.call('DEL', k) end redis.call('DEL', KEYS[1]) return n";

#[derive(Clone)]
pub struct ResponseCache {
    conn: ConnectionManager,
    prefix: String,
}

impl ResponseCache {
    pub(crate) fn new(ls: &Laneshift) -> Result<Self> {
        // the proxy and the Go/PHP lanes key on the Laravel cache prefix (plus the connection prefix, if any), not on redis.prefix alone
        Ok(Self { conn: ls.cache_redis()?, prefix: ls.config().cache_key("") })
    }

    /// Drop every cached response tagged `tag`. Returns how many entries were deleted.
    pub async fn forget_tag(&self, tag: &str) -> Result<u64> {
        let key = format!("{}laneshift:rctag:{tag}", self.prefix);
        Ok(redis::Script::new(FORGET).key(key).invoke_async(&mut self.conn.clone()).await?)
    }
}

/// Value for `X-Laneshift-Cache-Tags` (the proxy strips the header before the client sees it).
pub fn tags_header(tags: &[&str]) -> (http::HeaderName, http::HeaderValue) {
    let v = tags.iter().map(|t| t.trim()).filter(|t| !t.is_empty()).collect::<Vec<_>>().join(",");
    (http::HeaderName::from_static(TAGS_HEADER), http::HeaderValue::from_str(&v).unwrap_or_else(|_| http::HeaderValue::from_static("")))
}

/// Add the tags header to a response's headers.
pub fn tag_response(headers: &mut http::HeaderMap, tags: &[&str]) {
    let (k, v) = tags_header(tags);
    headers.insert(k, v);
}
