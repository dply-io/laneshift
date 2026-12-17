package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type cacheEnv struct {
	url      string
	p        *Proxy
	hits     atomic.Int64 // requests that reached the lane
	rdb      *RedisClient
	redisURL string
}

// cacheFixture serves /products* from a Go "lane" through the proxy with a response cache.
func cacheFixture(t *testing.T, cacheOpt string, h func(env *cacheEnv, w http.ResponseWriter, r *http.Request)) *cacheEnv {
	t.Helper()
	env := &cacheEnv{redisURL: startRedis(t)}
	env.rdb, _ = ParseRedisURL(env.redisURL)
	l := lane("go", func(w http.ResponseWriter, r *http.Request) {
		env.hits.Add(1)
		if h != nil {
			h(env, w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Laneshift-Cache-Tags", "products, listing")
		fmt.Fprintf(w, `{"n":%d,"q":%q}`, env.hits.Load(), r.URL.RawQuery)
	})
	t.Cleanup(l.Close)
	srv, p := newProxyServer(t, `{"path":"/products*","lane":"go","cache":`+cacheOpt+`}`,
		map[string]string{"go": l.URL}, `,"rate_limit":{"redis":"`+env.redisURL+`","prefix":"rc_"}`, nil)
	env.url, env.p = srv.URL, p
	return env
}

// waitStored waits for the asynchronous store after a MISS.
func (e *cacheEnv) waitStored(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		v, _ := e.rdb.Do(context.Background(), "KEYS", "rc_laneshift:rcache:*")
		if arr, _ := v.([]any); len(arr) >= n {
			return
		}
	}
	t.Fatalf("entry %d never stored", n)
}

func TestCacheMissThenHitServesFromRedis(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30,"tags":["catalog"]}`, nil)
	r1, b1 := get(t, env.url+"/products?page=1")
	if r1.StatusCode != 200 || r1.Header.Get("X-Laneshift-Cache") != "MISS" || r1.Header.Get("X-Laneshift-Lane") != "go" {
		t.Fatalf("first: %d cache=%q lane=%q", r1.StatusCode, r1.Header.Get("X-Laneshift-Cache"), r1.Header.Get("X-Laneshift-Lane"))
	}
	if r1.Header.Get("X-Laneshift-Cache-Tags") != "" {
		t.Error("tags header must be stripped before the client")
	}
	env.waitStored(t, 1)
	r2, b2 := get(t, env.url+"/products?page=1")
	if r2.Header.Get("X-Laneshift-Cache") != "HIT" || b2 != b1 {
		t.Fatalf("second: cache=%q body %q vs %q", r2.Header.Get("X-Laneshift-Cache"), b2, b1)
	}
	if r2.Header.Get("X-Laneshift-Lane") != "go" || r2.Header.Get("Content-Type") != "application/json" || r2.Header.Get("X-Laneshift-Request-Id") == "" {
		t.Errorf("hit headers = %v", r2.Header)
	}
	if r2.Header.Get("X-Laneshift-Cache-Tags") != "" {
		t.Error("tags leaked on a HIT")
	}
	if env.hits.Load() != 1 {
		t.Errorf("lane hit %d times, want 1", env.hits.Load())
	}
	// ids differ per request even on a HIT
	if r1.Header.Get("X-Laneshift-Request-Id") == r2.Header.Get("X-Laneshift-Request-Id") {
		t.Error("request id reused from the cached entry")
	}
	st := env.p.Stats().Routes[0]
	if st.Cache == nil || st.Cache.Hit != 1 || st.Cache.Miss != 1 || st.CacheHitRate == nil || *st.CacheHitRate != 0.5 {
		t.Errorf("stats = %+v", st.Cache)
	}
}

func TestCacheEntryLayoutAndTagIndex(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30,"tags":["catalog"]}`, nil)
	get(t, env.url+"/products?a=1")
	env.waitStored(t, 1)
	v, _ := env.rdb.Do(context.Background(), "KEYS", "rc_laneshift:rcache:*")
	key := v.([]any)[0].(string)
	if len(key) != len("rc_laneshift:rcache:")+40 {
		t.Errorf("key %q is not <prefix>laneshift:rcache:<sha1>", key)
	}
	raw, ttl := redisGet(t, env.rdb, key)
	var e struct {
		Status  int                 `json:"status"`
		Headers map[string][]string `json:"headers"`
		Body    string              `json:"body_b64"`
	}
	if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Status != 200 || e.Body == "" || e.Headers["Content-Type"][0] != "application/json" {
		t.Fatalf("entry = %s (%v)", raw, err)
	}
	if ttl < 25 || ttl > 30 {
		t.Errorf("ttl = %d, want about 30", ttl)
	}
	for _, tag := range []string{"catalog", "products", "listing"} { // route tag + both header tags
		m, _ := env.rdb.Do(context.Background(), "SMEMBERS", "rc_laneshift:rctag:"+tag)
		arr, _ := m.([]any)
		if len(arr) != 1 || arr[0] != key {
			t.Errorf("tag %s members = %v", tag, arr)
		}
		if pttl, _ := env.rdb.Do(context.Background(), "TTL", "rc_laneshift:rctag:"+tag); pttl.(int64) < 25 {
			t.Errorf("tag index %s has no expiry (%v)", tag, pttl)
		}
	}
}

func TestCacheForgetTagInvalidatesAtomically(t *testing.T) {
	env := cacheFixture(t, `{"ttl":60}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/products/7" {
			w.Header().Set("X-Laneshift-Cache-Tags", "product:7")
		} else {
			w.Header().Set("X-Laneshift-Cache-Tags", "products")
		}
		fmt.Fprintf(w, "hit#%d", env.hits.Load())
	})
	get(t, env.url+"/products")
	get(t, env.url+"/products/7")
	env.waitStored(t, 2)
	lm := env.p.limiter(env.p.cfg.Load())
	n, err := lm.ForgetTag(context.Background(), "products")
	if err != nil || n != 1 {
		t.Fatalf("forgot %d entries (err %v)", n, err)
	}
	if r, _ := get(t, env.url+"/products/7"); r.Header.Get("X-Laneshift-Cache") != "HIT" {
		t.Error("other tag's entry must survive")
	}
	if r, _ := get(t, env.url+"/products"); r.Header.Get("X-Laneshift-Cache") != "MISS" {
		t.Error("tagged entry must be gone")
	}
	if v, _ := env.rdb.Do(context.Background(), "EXISTS", "rc_laneshift:rctag:products"); v.(int64) != 1 {
		// re-created by the new MISS store: fine; what matters is the old set was deleted, covered above
		t.Log("tag set absent")
	}
}

func TestCacheNotCachedCases(t *testing.T) {
	cases := []struct {
		name    string
		handler func(w http.ResponseWriter, r *http.Request)
		method  string
		hdr     []string
	}{
		{"set-cookie", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1"})
			fmt.Fprint(w, "x")
		}, "GET", nil},
		{"404", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }, "GET", nil},
		{"500", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, "GET", nil},
		{"no-store", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			fmt.Fprint(w, "x")
		}, "GET", nil},
		{"private", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, max-age=1")
			fmt.Fprint(w, "x")
		}, "GET", nil},
		{"encoded", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "br")
			fmt.Fprint(w, "x")
		}, "GET", nil},
		{"post", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "x") }, "POST", nil},
		{"authorization", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "x") }, "GET", []string{"Authorization", "Bearer 1|abc"}},
		{"no-cache request", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "x") }, "GET", []string{"Cache-Control", "no-cache"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := cacheFixture(t, `{"ttl":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) { c.handler(w, r) })
			for i := 0; i < 2; i++ {
				req, _ := http.NewRequest(c.method, env.url+"/products", nil)
				for j := 0; j+1 < len(c.hdr); j += 2 {
					req.Header.Set(c.hdr[j], c.hdr[j+1])
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if got := resp.Header.Get("X-Laneshift-Cache"); got != "BYPASS" {
					t.Fatalf("request %d: X-Laneshift-Cache = %q, want BYPASS", i, got)
				}
			}
			time.Sleep(50 * time.Millisecond)
			if v, _ := env.rdb.Do(context.Background(), "KEYS", "rc_laneshift:rcache:*"); len(v.([]any)) != 0 {
				t.Errorf("entry stored for %s", c.name)
			}
			if env.hits.Load() != 2 {
				t.Errorf("lane hits = %d", env.hits.Load())
			}
		})
	}
}

func TestCacheAuthorizationCachedWhenListedInVary(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30,"vary":["Authorization"]}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("Authorization"))
	})
	for _, tok := range []string{"Bearer a", "Bearer b"} {
		r, body := get(t, env.url+"/products", "Authorization", tok)
		if r.Header.Get("X-Laneshift-Cache") != "MISS" || body != tok {
			t.Fatalf("%s: %q %q", tok, r.Header.Get("X-Laneshift-Cache"), body)
		}
	}
	env.waitStored(t, 2)
	for _, tok := range []string{"Bearer a", "Bearer b"} {
		r, body := get(t, env.url+"/products", "Authorization", tok)
		if r.Header.Get("X-Laneshift-Cache") != "HIT" || body != tok {
			t.Fatalf("%s: %q %q", tok, r.Header.Get("X-Laneshift-Cache"), body)
		}
	}
}

func TestCacheVaryAndSortedQuery(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30,"vary":["Accept-Language"]}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("Accept-Language")+"|"+r.URL.RawQuery)
	})
	r, b := get(t, env.url+"/products?a=1&b=2", "Accept-Language", "fr")
	if r.Header.Get("X-Laneshift-Cache") != "MISS" || b != "fr|a=1&b=2" {
		t.Fatal(r.Header, b)
	}
	env.waitStored(t, 1)
	if r, b := get(t, env.url+"/products?b=2&a=1", "Accept-Language", "fr"); r.Header.Get("X-Laneshift-Cache") != "HIT" || b != "fr|a=1&b=2" {
		t.Errorf("query order must not matter: %s %q", r.Header.Get("X-Laneshift-Cache"), b)
	}
	if r, b := get(t, env.url+"/products?a=1&b=2", "Accept-Language", "de"); r.Header.Get("X-Laneshift-Cache") != "MISS" || b != "de|a=1&b=2" {
		t.Errorf("vary header ignored: %s %q", r.Header.Get("X-Laneshift-Cache"), b)
	}
	if r, _ := get(t, env.url+"/products?a=1&b=3", "Accept-Language", "fr"); r.Header.Get("X-Laneshift-Cache") != "MISS" {
		t.Error("different query value must miss")
	}
}

func TestCacheHeadAndEncoding(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("Accept-Encoding reached the lane: %q", r.Header.Get("Accept-Encoding"))
		}
		fmt.Fprint(w, "hello body")
	})
	get(t, env.url+"/products", "Accept-Encoding", "gzip, br")
	env.waitStored(t, 1)
	req, _ := http.NewRequest("HEAD", env.url+"/products", nil)
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.Header.Get("X-Laneshift-Cache") != "MISS" { // HEAD has its own key: GET's entry is not served as HEAD
		t.Errorf("HEAD = %s", resp.Header.Get("X-Laneshift-Cache"))
	}
	time.Sleep(50 * time.Millisecond)
	r, b := get(t, env.url+"/products", "Accept-Encoding", "gzip")
	if r.Header.Get("X-Laneshift-Cache") != "HIT" || b != "hello body" || r.Header.Get("Content-Length") != "10" {
		t.Errorf("hit: %q %q cl=%q", r.Header.Get("X-Laneshift-Cache"), b, r.Header.Get("Content-Length"))
	}
}

func TestCacheStaleWhenLaneFails(t *testing.T) {
	var fail atomic.Bool
	env := cacheFixture(t, `{"ttl":1,"stale":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(503)
			fmt.Fprint(w, "down")
			return
		}
		fmt.Fprint(w, "fresh")
	})
	get(t, env.url+"/products")
	env.waitStored(t, 1)
	time.Sleep(1100 * time.Millisecond) // past fresh_until, still in Redis
	fail.Store(true)
	r, b := get(t, env.url+"/products")
	if r.StatusCode != 200 || r.Header.Get("X-Laneshift-Cache") != "STALE" || b != "fresh" {
		t.Fatalf("lane 503: %d %q %q", r.StatusCode, r.Header.Get("X-Laneshift-Cache"), b)
	}
	// lane unreachable entirely
	env.p.cfg.Load().Lanes["go"].Host = "127.0.0.1:1"
	r, b = get(t, env.url+"/products")
	if r.StatusCode != 200 || r.Header.Get("X-Laneshift-Cache") != "STALE" || b != "fresh" {
		t.Fatalf("lane down: %d %q %q", r.StatusCode, r.Header.Get("X-Laneshift-Cache"), b)
	}
	if st := env.p.Stats().Routes[0].Cache; st.Stale != 2 {
		t.Errorf("stale count %d", st.Stale)
	}
}

func TestCacheFailsOpenWhenRedisIsDown(t *testing.T) {
	l := lane("go", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	defer l.Close()
	srv, _ := newProxyServer(t, `{"path":"/products*","lane":"go","cache":{"ttl":30}}`, map[string]string{"go": l.URL},
		`,"rate_limit":{"redis":"redis://127.0.0.1:1/0","prefix":"x_"}`, nil)
	r, b := get(t, srv.URL+"/products")
	if r.StatusCode != 200 || b != "ok" {
		t.Fatalf("%d %q", r.StatusCode, b)
	}
	// without any Redis configured the route simply is not cached
	srv2, _ := newProxyServer(t, `{"path":"/products*","lane":"go","cache":{"ttl":30}}`, map[string]string{"go": l.URL}, "", nil)
	if r, _ := get(t, srv2.URL+"/products"); r.StatusCode != 200 || r.Header.Get("X-Laneshift-Cache") != "BYPASS" {
		t.Errorf("no redis: %d %q", r.StatusCode, r.Header.Get("X-Laneshift-Cache"))
	}
}

func TestCacheTagsHeaderStrippedOnEveryRoute(t *testing.T) {
	l := lane("go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Laneshift-Cache-Tags", "a")
		fmt.Fprint(w, "ok")
	})
	defer l.Close()
	srv, _ := newProxyServer(t, `{"path":"/plain*","lane":"go"}`, map[string]string{"go": l.URL}, "", nil)
	if r, _ := get(t, srv.URL+"/plain"); r.Header.Get("X-Laneshift-Cache-Tags") != "" || r.Header.Get("X-Laneshift-Cache") != "" {
		t.Errorf("headers = %v", r.Header)
	}
}

// While the app is down the lane answers (503, the secret cookie, `except`), never the cache.
func TestCacheStepsAsideDuringMaintenance(t *testing.T) {
	var down atomic.Bool
	env := cacheFixture(t, `{"ttl":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "ok")
	})
	file := filepath.Join(t.TempDir(), "down")
	env.p.DownFile = file
	get(t, env.url+"/products")
	env.waitStored(t, 1)
	ctx := context.Background()
	for name, set := range map[string][2]func(){
		"file driver": {func() { os.WriteFile(file, []byte("{}"), 0o600) }, func() { os.Remove(file) }},
		"cache driver": {func() { env.rdb.Do(ctx, "SET", "rc_illuminate:foundation:down", "a:0:{}") },
			func() { env.rdb.Do(ctx, "DEL", "rc_illuminate:foundation:down") }},
	} {
		down.Store(true)
		set[0]()
		if r, _ := get(t, env.url+"/products"); r.StatusCode != 503 || r.Header.Get("X-Laneshift-Cache") != "" {
			t.Errorf("%s: down got %d cache=%q", name, r.StatusCode, r.Header.Get("X-Laneshift-Cache"))
		}
		set[1]()
		down.Store(false)
		if r, _ := get(t, env.url+"/products"); r.Header.Get("X-Laneshift-Cache") != "HIT" {
			t.Errorf("%s: up again got cache=%q", name, r.Header.Get("X-Laneshift-Cache"))
		}
	}
}

func TestCacheConfigValidation(t *testing.T) {
	for _, c := range []string{`{"ttl":0}`, `{"ttl":10,"stale":-1}`} {
		if _, err := ParseConfig([]byte(`{"lanes":{"go":{"url":"http://127.0.0.1:1"}},"routes":[{"path":"/x*","lane":"go","cache":`+c+`}]}`), "http://127.0.0.1:1"); err == nil {
			t.Errorf("%s accepted", c)
		}
	}
}

// Entries the proxy writes are readable by PHP, and PHP's forgetTag (the §22 Lua through Laravel's
// own Redis connection) invalidates them.
func TestCacheInteropWithLaravel(t *testing.T) {
	env := cacheFixture(t, `{"ttl":45,"tags":["catalog"]}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Laneshift-Cache-Tags", "products")
		fmt.Fprintf(w, "héllo wörld #%d", env.hits.Load())
	})
	php := laravelRedis(t, env.redisURL)
	r1, b1 := get(t, env.url+"/products?x=1")
	env.waitStored(t, 1)
	var entries []struct {
		Key     string              `json:"key"`
		TTL     int                 `json:"ttl"`
		Status  int                 `json:"status"`
		Headers map[string][]string `json:"headers"`
		Body    string              `json:"body"`
		Keys    []string            `json:"keys"`
	}
	if err := json.Unmarshal(php("cache-read", "rc_"), &entries); err != nil || len(entries) != 1 {
		t.Fatalf("php read %v err %v", entries, err)
	}
	e := entries[0]
	if e.Status != 200 || e.Body != b1 || e.TTL < 40 || e.TTL > 45 || e.Headers["Content-Type"][0] != "text/plain; charset=utf-8" {
		t.Errorf("PHP sees %+v (client got %q)", e, b1)
	}
	if strings.Join(e.Keys, ",") != "status,headers,body_b64" {
		t.Errorf("entry fields %v, want exactly status,headers,body_b64 (no stale configured)", e.Keys)
	}
	var members []string
	json.Unmarshal(php("tag-members", "rc_", "products"), &members)
	if len(members) != 1 || members[0] != e.Key {
		t.Errorf("PHP sees tag members %v", members)
	}
	if r, _ := get(t, env.url+"/products?x=1"); r.Header.Get("X-Laneshift-Cache") != "HIT" {
		t.Fatal("expected HIT before invalidation")
	}
	var out struct{ Forgot int }
	json.Unmarshal(php("forget-tag", "rc_", "catalog"), &out)
	if out.Forgot != 1 {
		t.Errorf("PHP forgot %d", out.Forgot)
	}
	if r, b := get(t, env.url+"/products?x=1"); r.Header.Get("X-Laneshift-Cache") != "MISS" || b == b1 {
		t.Errorf("after PHP forgetTag: %q %q", r.Header.Get("X-Laneshift-Cache"), b)
	}
	_ = r1
}

func TestCacheBypassesSessionCookiesAndUpstreamVary(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Vary", r.URL.Query().Get("v"))
		}
		fmt.Fprint(w, "x")
	})
	r, _ := get(t, env.url+"/products", "Cookie", "laravel_session=abc")
	if r.Header.Get("X-Laneshift-Cache") != "BYPASS" {
		t.Errorf("session cookie: %q", r.Header.Get("X-Laneshift-Cache"))
	}
	if r, _ := get(t, env.url+"/products", "Cookie", "theme=dark"); r.Header.Get("X-Laneshift-Cache") != "BYPASS" {
		t.Errorf("any cookie: %q", r.Header.Get("X-Laneshift-Cache"))
	}
	for _, v := range []string{"*", "Cookie"} {
		if r, _ := get(t, env.url+"/products?v="+v); r.Header.Get("X-Laneshift-Cache") != "BYPASS" {
			t.Errorf("upstream Vary %s: %q", v, r.Header.Get("X-Laneshift-Cache"))
		}
	}
	if r, _ := get(t, env.url+"/products?v=Accept-Encoding"); r.Header.Get("X-Laneshift-Cache") != "MISS" {
		t.Errorf("Vary Accept-Encoding: %q", r.Header.Get("X-Laneshift-Cache"))
	}
}

func TestCacheKeyIncludesForwardedHost(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, func(env *cacheEnv, w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("X-Forwarded-Host"))
	})
	get(t, env.url+"/products", "X-Forwarded-Host", "a.test")
	env.waitStored(t, 1)
	if r, b := get(t, env.url+"/products", "X-Forwarded-Host", "b.test"); r.Header.Get("X-Laneshift-Cache") != "MISS" || b != "b.test" {
		t.Errorf("forwarded host shared a key: %q %q", r.Header.Get("X-Laneshift-Cache"), b)
	}
}
