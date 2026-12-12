package main

import (
	"net/http"
	"strings"
	"testing"
)

// REDIS_URL names the server; the export names the database of Laravel's cache (1 by default).
func TestExportedCacheDatabaseReplacesTheRedisURLs(t *testing.T) {
	url := startRedis(t) // .../0
	rust := lane("rust", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	t.Cleanup(rust.Close)
	srv, p := newProxyServer(t, `{"path":"/limited","lane":"rust","rate_limit":{"max":5,"window":60}}`,
		map[string]string{"rust": rust.URL}, `,"redis":{"default_db":0,"session_db":0,"cache_db":1}`,
		func(p *Proxy) { p.RedisURL = url })
	get(t, srv.URL+"/limited")

	if p.limiter(p.cfg.Load()).rdb.db != 1 {
		t.Fatal("the proxy must use the cache database")
	}
	rdb, _ := ParseRedisURL(strings.TrimSuffix(url, "/0") + "/1")
	if n, _ := rdb.Do(t.Context(), "DBSIZE"); n == int64(0) {
		t.Fatal("no rate limit counter on database 1")
	}

	// rate_limit.redis is a deliberate choice in config/laneshift.php: used as written
	_, p = newProxyServer(t, ``, map[string]string{"rust": rust.URL},
		`,"redis":{"cache_db":1},"rate_limit":{"redis":"`+url+`"}`, nil)
	if db := p.limiter(p.cfg.Load()).rdb.db; db != 0 {
		t.Fatalf("rate_limit.redis was changed to database %d", db)
	}
}
