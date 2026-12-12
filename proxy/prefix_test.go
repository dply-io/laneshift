package main

import (
	"net/http"
	"testing"
)

// Laravel names a key <database.redis.options.prefix><cache.prefix><key>; the proxy's RESP client adds neither.
func TestKeysCarryTheExportedRedisAndCachePrefixes(t *testing.T) {
	url := startRedis(t)
	rust := lane("rust", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	t.Cleanup(rust.Close)
	str := func(s string) *string { return &s }
	for name, tc := range map[string]struct {
		extra        string
		redis, cache *string // REDIS_PREFIX, --cache-prefix/CACHE_PREFIX
		rateLimit    string
		want         string
	}{
		"exported":                {extra: `,"redis":{"prefix":"db-"},"cache":{"prefix":"c-"}`, want: "db-c-"},
		"env wins":                {extra: `,"redis":{"prefix":"db-"},"cache":{"prefix":"c-"}`, redis: str("env-"), cache: str("own-"), want: "env-own-"},
		"rate_limit.prefix":       {extra: `,"redis":{"prefix":"db-"},"cache":{"prefix":"c-"},"rate_limit":{"prefix":"rl-"}`, want: "db-rl-"},
		"empty":                   {extra: `,"redis":{"prefix":""},"cache":{"prefix":""}`, want: ""},
		"no export, nothing made": {extra: ``, want: ""},
	} {
		_, p := newProxyServer(t, `{"path":"/x","lane":"rust"}`, map[string]string{"rust": rust.URL}, tc.extra,
			func(p *Proxy) { p.RedisURL, p.RedisPrefix, p.CachePrefix = url, tc.redis, tc.cache })
		if got := p.limiter(p.cfg.Load()).Prefix; got != tc.want {
			t.Errorf("%s: prefix %q, want %q", name, got, tc.want)
		}
	}
}
