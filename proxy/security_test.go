package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestExportedSessionCookieBypassesCache(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, nil)
	cfg, err := ParseConfig([]byte(`{"lanes":{"go":{"url":"`+env.p.cfg.Load().Lanes["go"].String()+`"}},"session":{"cookie":"sid"},`+
		`"rate_limit":{"redis":"`+env.redisURL+`"},"routes":[{"path":"/products*","lane":"go","cache":{"ttl":30}}]}`), "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	env.p.SetConfig(cfg)
	if r, _ := get(t, env.url+"/products", "Cookie", "sid=abc"); r.Header.Get("X-Laneshift-Cache") != "BYPASS" {
		t.Errorf("SESSION_COOKIE=sid: %q", r.Header.Get("X-Laneshift-Cache"))
	}
}

func TestClientIPBehindLoopbackFront(t *testing.T) {
	for remote, want := range map[string]string{"127.0.0.1:5": "198.51.100.7", "203.0.113.9:5": "203.0.113.9"} {
		in := httptest.NewRequest("GET", "/", nil)
		in.RemoteAddr = remote
		in.Header["X-Forwarded-For"] = []string{"1.1.1.1", "2.2.2.2, 198.51.100.7"}
		pr := &httputil.ProxyRequest{In: in, Out: in.Clone(context.Background())}
		setForwarded(pr)
		if got := clientIP(in); got != want {
			t.Errorf("%s: rate limit key %q, want %q", remote, got, want)
		}
		if got := pr.Out.Header.Get("X-Forwarded-For"); got != want {
			t.Errorf("%s: lane sees %q, want %q", remote, got, want)
		}
	}
}

func TestInboundForwardedHeadersDropped(t *testing.T) {
	in := &http.Request{URL: &url.URL{Path: "/"}, Host: "a.test", RemoteAddr: "127.0.0.1:5", Header: http.Header{
		"X-Forwarded-Port": {"81"}, "X-Forwarded-Prefix": {"/evil"}, "X_forwarded_prefix": {"/evil"}, "X-Forwarded-Proto": {"https"}}}
	pr := &httputil.ProxyRequest{In: in, Out: in.Clone(context.Background())}
	setForwarded(pr)
	for _, h := range []string{"X-Forwarded-Port", "X-Forwarded-Prefix", "X_forwarded_prefix"} {
		if v := pr.Out.Header[h]; v != nil {
			t.Errorf("%s reached the lane: %v", h, v)
		}
	}
	if pr.Out.Header.Get("X-Forwarded-Proto") != "https" {
		t.Error("loopback proto lost")
	}
}

func TestClientAbortIsNotACanaryError(t *testing.T) {
	l := lane("go", func(w http.ResponseWriter, r *http.Request) {})
	defer l.Close()
	report := t.TempDir() + "/shadow.jsonl"
	_, p := newProxyServer(t, `{"path":"/x","lane":"php","shadow":true,"canary":{"percent":100,"lane":"go"}}`,
		map[string]string{"go": l.URL, "php": l.URL}, `,"shadow":{"sample":1,"report":"`+report+`"}`, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil).WithContext(ctx))
	p.wg.Wait()
	p.canaries.Range(func(_, v any) bool {
		ct := v.(*canaryTracker)
		for _, s := range ct.win {
			if s.total+s.errs+s.shadow > 0 {
				t.Errorf("abort recorded: %+v", s)
			}
		}
		return true
	})
}

func TestCacheKeyUsesEscapedPathAndLane(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, nil)
	get(t, env.url+"/products/a%2Fb")
	env.waitStored(t, 1)
	if r, _ := get(t, env.url+"/products/a/b"); r.Header.Get("X-Laneshift-Cache") != "MISS" {
		t.Errorf("a%%2Fb and a/b share an entry: %q", r.Header.Get("X-Laneshift-Cache"))
	}
	env.waitStored(t, 2)
	cfg := *env.p.cfg.Load()
	other := lane("rust", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "rust") })
	defer other.Close()
	u, _ := url.Parse(other.URL)
	cfg.Lanes = map[string]*url.URL{"go": cfg.Lanes["go"], "php": cfg.Lanes["php"], "rust": u}
	cfg.Routes = append([]Route(nil), cfg.Routes...)
	cfg.Routes[0].Lane = "rust"
	env.p.SetConfig(&cfg)
	if r, b := get(t, env.url+"/products/a/b"); r.Header.Get("X-Laneshift-Cache") != "MISS" || b != "rust" {
		t.Errorf("lanes share an entry: %q %q", r.Header.Get("X-Laneshift-Cache"), b)
	}
}

func TestDirtyPathKeepsRouteLimit(t *testing.T) {
	redis := startRedis(t)
	l := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})) // no ServeMux: it redirects dirty paths
	defer l.Close()
	srv, _ := newProxyServer(t, `{"path":"/export/*","lane":"php","rate_limit":{"max":1,"window":60}}`,
		map[string]string{"php": l.URL}, `,"rate_limit":{"redis":"`+redis+`"}`, nil)
	get(t, srv.URL+"/export/x")
	for _, p := range []string{"//export/x", "/a/../export/x", "/index.php/export/x", "/export//x"} {
		if r, _ := get(t, srv.URL+p); r.StatusCode != 429 {
			t.Errorf("%s: %d, want 429", p, r.StatusCode)
		}
	}
}

func TestLoopbackTrustNeedsLoopbackHost(t *testing.T) {
	cfg, _ := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://127.0.0.1:1"}},"routes":[],"allow_force_lane":true}`), "http://127.0.0.1:2")
	for host, ok := range map[string]bool{"127.0.0.1:8080": true, "localhost": true, "[::1]:8080": true, "rebind.example": false, "laneshift.test": false} {
		r := httptest.NewRequest("GET", "/__laneshift/stats", nil)
		r.RemoteAddr, r.Host = "127.0.0.1:5", host
		r.Header.Set(forceLaneHeader, "rust")
		if got := consoleAllowed("", true, r); got != ok {
			t.Errorf("console %s: %v", host, got)
		}
		if got := forcedLane(cfg, r) == "rust"; got != ok {
			t.Errorf("force lane %s: %v", host, got)
		}
		r.Header.Set("Authorization", "Bearer demo")
		if !consoleAllowed("demo", false, r) {
			t.Errorf("token path refused for Host %s", host)
		}
	}
}

func TestShadowSkippedWhenFull(t *testing.T) {
	release := make(chan struct{})
	var shadows atomic.Int64
	l := lane("php", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Laneshift-Shadow") != "" {
			shadows.Add(1)
			<-release
		}
	})
	defer l.Close()
	srv, p := newProxyServer(t, `{"path":"/x","lane":"go","shadow":true}`, map[string]string{"go": l.URL, "php": l.URL},
		`,"shadow":{"sample":1,"report":"`+t.TempDir()+`/s.jsonl"}`, nil)
	for i := 0; i < maxShadows+10; i++ {
		get(t, srv.URL+"/x")
	}
	time.Sleep(200 * time.Millisecond)
	if n := shadows.Load(); n > int64(maxShadows) {
		t.Errorf("%d shadows in flight, max %d", n, maxShadows)
	}
	close(release)
	p.wg.Wait()
}

func TestStorePrunesDeadTagMembers(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30,"tags":["catalog"]}`, nil)
	ctx := context.Background()
	const set = "rc_laneshift:rctag:catalog"
	if _, err := env.rdb.Do(ctx, "SADD", set, "dead1", "dead2", "dead3"); err != nil {
		t.Fatal(err)
	}
	get(t, env.url+"/products")
	env.waitStored(t, 1)
	if n, _ := env.rdb.Do(ctx, "SCARD", set); n != int64(1) {
		t.Errorf("tag set holds %v members, want 1", n)
	}
}

func TestCleanedPathNeverLoosensLimit(t *testing.T) {
	c, err := ParseConfig([]byte(`{"routes":[{"path":"/export/*","lane":"php","rate_limit":{"max":1,"window":60}},`+
		`{"path":"/public","lane":"php","rate_limit":{"max":100,"window":60}}]}`), "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if rt, _ := c.MatchPinned("GET", "/export/../public"); rt.Limit == nil || rt.Limit.Max != 1 {
		t.Errorf("limit %+v, want the stricter one", rt.Limit)
	}
}

// An SSE stream normally ends with the client hanging up: that is a success, and must stay in the canary's window.
func TestClosedStreamStillCountsForCanary(t *testing.T) {
	l := lane("go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: x\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	defer l.Close()
	srv, p := newProxyServer(t, `{"path":"/x","lane":"php","canary":{"percent":100,"lane":"go"}}`,
		map[string]string{"go": l.URL, "php": l.URL}, "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/x", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	resp.Body.Close()
	srv.Close() // waits for the handler
	var total int
	p.canaries.Range(func(_, v any) bool {
		for _, s := range v.(*canaryTracker).win {
			total += s.total
		}
		return true
	})
	if total != 1 {
		t.Errorf("recorded %d, want 1", total)
	}
}

// Named limits count in separate buckets, so a dirty path must pass both: its own and that of the path PHP resolves.
func TestDirtyPathEnforcesBothBuckets(t *testing.T) {
	redis := startRedis(t)
	l := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer l.Close()
	srv, _ := newProxyServer(t, `{"path":"/a/*","lane":"php","rate_limit":{"max":2,"window":60,"name":"a"}},`+
		`{"path":"/public","lane":"php","rate_limit":{"max":1,"window":1,"name":"p"}},`+
		`{"path":"/b/*","lane":"php","rate_limit":{"max":1,"window":60,"name":"b"}},`+
		`{"path":"/wide","lane":"php","rate_limit":{"max":100,"window":3600,"name":"w"}}`,
		map[string]string{"php": l.URL}, `,"rate_limit":{"redis":"`+redis+`"}`, nil)
	get(t, srv.URL+"/public") // PHP's bucket for /public is now full
	if r, _ := get(t, srv.URL+"/a/../public"); r.StatusCode != 429 {
		t.Errorf("resolved route's bucket skipped: %d", r.StatusCode)
	}
	get(t, srv.URL+"/b/../wide")
	if r, _ := get(t, srv.URL+"/b/../wide"); r.StatusCode != 429 {
		t.Errorf("path-as-sent bucket skipped: %d", r.StatusCode)
	}
}
