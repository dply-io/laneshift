package laneshift

// Feature 22 (lane side): the response cache's tag invalidation and the tag header a lane sets.
//
// laneshift-proxy stores entries at `<prefix>laneshift:rcache:<sha1>` and indexes them per tag in the set
// `<prefix>laneshift:rctag:<tag>`. A lane tags its response with the X-Laneshift-Cache-Tags header
// (the proxy strips it before the client) and invalidates with ResponseCache.ForgetTag.

import (
	"context"
	"net/http"
	"strings"

	"github.com/redis/go-redis/v9"
)

// CacheTagsHeader is the response header a lane (or PHP) uses to tag a cacheable response.
const CacheTagsHeader = "X-Laneshift-Cache-Tags"

// SetCacheTags tags the response about to be written: `X-Laneshift-Cache-Tags: a,b`. Empty tags and
// commas inside a tag are dropped. Call it before WriteHeader.
func SetCacheTags(h http.Header, tags ...string) {
	var clean []string
	for _, t := range tags {
		t = strings.TrimSpace(strings.ReplaceAll(t, ",", ""))
		if t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		h.Del(CacheTagsHeader)
		return
	}
	h.Set(CacheTagsHeader, strings.Join(clean, ","))
}

// ResponseCache is the lane-side handle on the proxy's response cache.
type ResponseCache struct {
	rdb    redis.Cmdable
	Prefix string
}

// NewResponseCache uses the same <prefix> as the proxy (Laravel's Redis prefix + cache prefix).
func NewResponseCache(rdb redis.Cmdable, prefix string) *ResponseCache {
	return &ResponseCache{rdb: rdb, Prefix: prefix}
}

// NewResponseCacheFromConfig uses cfg.Redis.Prefix + cfg.Cache.Prefix.
func NewResponseCacheFromConfig(rdb redis.Cmdable, cfg *Config) *ResponseCache {
	return NewResponseCache(redisFor(rdb, cfg.Redis.CacheDB), cfg.Redis.Prefix+cfg.Cache.Prefix)
}

// TagKey is the Redis key of a tag's index set.
func (c *ResponseCache) TagKey(tag string) string { return c.Prefix + "laneshift:rctag:" + tag }

var forgetTagScript = redis.NewScript(`
local keys = redis.call('SMEMBERS', KEYS[1])
for _, k in ipairs(keys) do redis.call('DEL', k) end
redis.call('DEL', KEYS[1])
return #keys`)

// ForgetTag deletes every cached response carrying the tag and the tag's index, atomically (one Lua
// script: SMEMBERS, DEL each entry, DEL the set). It returns how many entries were indexed.
func (c *ResponseCache) ForgetTag(ctx context.Context, tag string) (int64, error) {
	return forgetTagScript.Run(ctx, c.rdb, []string{c.TagKey(tag)}).Int64()
}
