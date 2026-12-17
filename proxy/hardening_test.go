package main

// Regression tests for request handling at the trust boundary.

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rawDo(t *testing.T, method, url, body string, hdr map[string]string) (string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range hdr {
		req.Header[k] = []string{v} // keep the spelling (underscores)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.Header
}

// A GET/HEAD with a body is neither stored nor served from the response cache, whatever its framing.
func TestGetWithBodyBypassesCache(t *testing.T) {
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, "body="+string(b))
	}))
	t.Cleanup(lane.Close)
	rds := startRedis(t)
	srv, _ := newProxyServer(t, `{"path":"/catalog","lane":"go","cache":{"ttl":60}}`,
		map[string]string{"go": lane.URL}, "", func(p *Proxy) { p.RedisURL = rds })
	rawDo(t, "GET", srv.URL+"/catalog", "FIRST", nil)
	time.Sleep(200 * time.Millisecond)
	if b, _ := rawDo(t, "GET", srv.URL+"/catalog", "", nil); b != "body=" {
		t.Fatalf("stored the answer to a body: %q", b)
	}
	time.Sleep(200 * time.Millisecond)
	b, h := rawDo(t, "GET", srv.URL+"/catalog", "MINE", nil)
	if b != "body=MINE" || h.Get("X-Laneshift-Cache") != "BYPASS" {
		t.Fatalf("served from cache despite a body: %q %q", h.Get("X-Laneshift-Cache"), b)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/catalog", io.MultiReader(strings.NewReader("chunked"))) // unknown length
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if s := resp.Header.Get("X-Laneshift-Cache"); s != "BYPASS" {
		t.Fatalf("chunked body: %q", s)
	}
}

// A GET with a JSON body changes what Laravel answers, but not the cache key: such a request is never stored.
func TestFatGetNotCachedByLaravel(t *testing.T) {
	autoload := os.Getenv("LARAVEL_AUTOLOAD")
	if autoload == "" {
		t.Skip("set LARAVEL_AUTOLOAD")
	}
	router := filepath.Join(t.TempDir(), "router.php")
	os.WriteFile(router, []byte(`<?php require getenv('LARAVEL_AUTOLOAD');
$r = Illuminate\Http\Request::capture();
header('Cache-Control: public, max-age=60');
echo 'q='.$r->input('q', 'default').' page='.$r->input('page', '1');`), 0o600)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command("php", "-S", addr, router)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	rds := startRedis(t)
	srv, _ := newProxyServer(t, `{"path":"/catalog","lane":"php","cache":{"ttl":60}}`,
		map[string]string{"php": "http://" + addr}, "", func(p *Proxy) { p.RedisURL = rds })

	b, h := rawDo(t, "GET", srv.URL+"/catalog", `{"q":"FIRST","page":999}`, map[string]string{"Content-Type": "application/json"})
	t.Log("first:", h.Get("X-Laneshift-Cache"), b)
	time.Sleep(200 * time.Millisecond)
	b, h = rawDo(t, "GET", srv.URL+"/catalog", "", nil)
	t.Log("second:", h.Get("X-Laneshift-Cache"), b)
	if strings.Contains(b, "FIRST") {
		t.Fatal("a later request got the answer to another request's body")
	}
}

// A request carrying any cookie or credential-looking header is not served from, or stored in, the cache
// unless the route varies on that header.
func TestCredentialedRequestsNotShared(t *testing.T) {
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie("token")
		who := r.Header.Get("X-Api-Key") + r.Header.Get("Api-Token") + r.Header.Get("X-Auth") + r.Header.Get("X-Forwarded-User")
		if c != nil {
			who += c.Value
		}
		io.WriteString(w, "data for "+who)
	}))
	t.Cleanup(lane.Close)
	rds := startRedis(t)
	srv, _ := newProxyServer(t, `{"path":"/me","lane":"go","cache":{"ttl":60}},{"path":"/varied","lane":"go","cache":{"ttl":60,"vary":["X-Api-Key"]}}`,
		map[string]string{"go": lane.URL}, "", func(p *Proxy) { p.RedisURL = rds })
	for _, h := range []map[string]string{{"X-Api-Key": "alice"}, {"Api-Token": "alice"}, {"X-Auth": "alice"}, {"X-Forwarded-User": "alice"}, {"Cookie": "token=alice"}} {
		rawDo(t, "GET", srv.URL+"/me", "", h)
		time.Sleep(100 * time.Millisecond)
		if b, hdr := rawDo(t, "GET", srv.URL+"/me", "", nil); strings.Contains(b, "alice") {
			t.Fatalf("%v: anonymous got %s %q", h, hdr.Get("X-Laneshift-Cache"), b)
		}
		if b, hdr := rawDo(t, "GET", srv.URL+"/me", "", h); hdr.Get("X-Laneshift-Cache") != "BYPASS" {
			t.Fatalf("%v: %s %q", h, hdr.Get("X-Laneshift-Cache"), b)
		}
	}
	rawDo(t, "GET", srv.URL+"/varied", "", map[string]string{"X-Api-Key": "alice"})
	time.Sleep(100 * time.Millisecond)
	if _, hdr := rawDo(t, "GET", srv.URL+"/varied", "", map[string]string{"X-Api-Key": "alice"}); hdr.Get("X-Laneshift-Cache") != "HIT" {
		t.Fatalf("a varied header is part of the key: %s", hdr.Get("X-Laneshift-Cache"))
	}
}

// PHP reads X_Real_Ip as X-Real-Ip, so no header with an underscore is forwarded (nginx's default).
func TestUnderscoreHeadersNotForwarded(t *testing.T) {
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range r.Header {
			if strings.Contains(k, "_") {
				io.WriteString(w, k+"="+v[0]+";")
			}
		}
	}))
	t.Cleanup(lane.Close)
	srv, _ := newProxyServer(t, ``, map[string]string{"php": lane.URL}, "", nil)
	b, _ := rawDo(t, "GET", srv.URL+"/", "", map[string]string{"X_Real_Ip": "6.6.6.6", "X_Forwarded_For": "7.7.7.7", "X_Laneshift_Lane": "spoofed"})
	t.Log(b)
	if b != "" {
		t.Fatal("underscore headers reached the lane: " + b)
	}
}

// Laravel serves HEAD with GET handlers, so a GET route (and its limit) covers HEAD.
func TestHeadCountsAgainstGetRouteLimit(t *testing.T) {
	hits := 0
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	t.Cleanup(lane.Close)
	rds := startRedis(t)
	srv, _ := newProxyServer(t, `{"path":"/export","lane":"php","methods":["GET"],"rate_limit":{"max":1,"window":60}}`,
		map[string]string{"php": lane.URL}, "", func(p *Proxy) { p.RedisURL = rds })
	for i := 0; i < 5; i++ {
		rawDo(t, "HEAD", srv.URL+"/export", "", nil)
	}
	t.Log("lane handled", hits, "HEADs with max=1")
	if hits != 1 {
		t.Fatal("HEAD skipped the limit")
	}
}

// nginx's default `proxy_pass http://127.0.0.1:8080;` sends a loopback Host and no forwarding headers, so
// "looks local" is not enough: without a token the console is closed unless ConsoleLocal opts in.
func TestConsoleClosedBehindDefaultProxyPass(t *testing.T) {
	_, p := newProxyServer(t, `{"path":"/admin-secret*","lane":"php"}`, map[string]string{}, "", nil)
	ask := func() int {
		req := httptest.NewRequest("GET", "/__laneshift/stats", nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8080"
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		return w.Code
	}
	if c := ask(); c != 403 {
		t.Fatal("open without opt-in:", c)
	}
	p.ConsoleLocal = true
	if c := ask(); c != 200 {
		t.Fatal("opt-in:", c)
	}
}

// /__laneshift/fallback is guarded like the console.
func TestFallbackStatusNeedsConsoleAccess(t *testing.T) {
	_, p := newProxyServer(t, ``, map[string]string{}, `,"console":{"token":"s3cret"}`, nil)
	req := httptest.NewRequest("GET", "/__laneshift/fallback", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	t.Log(w.Code, w.Body.String())
	if w.Code != 401 {
		t.Fatal("open:", w.Code)
	}
	req.Header.Set("Authorization", "Bearer s3cret")
	w = httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal("with token:", w.Code)
	}
}

// `*` covers newlines: Laravel matches /items/{id} for "1\n", so the route and its limit must too.
func TestNewlineStaysInRouteLimit(t *testing.T) {
	hits := 0
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	t.Cleanup(lane.Close)
	rds := startRedis(t)
	srv, _ := newProxyServer(t, `{"path":"/items/*","lane":"php","rate_limit":{"max":1,"window":60}}`,
		map[string]string{"php": lane.URL}, "", func(p *Proxy) { p.RedisURL = rds })
	for i := 0; i < 5; i++ {
		rawDo(t, "GET", srv.URL+"/items/1%0A", "", nil)
	}
	t.Log("lane handled", hits, "with max=1")
	if hits != 1 {
		t.Fatal("%0A skipped the limit")
	}
}

// The built-in auth pins cover a newline suffix too.
func TestNewlineStaysPinned(t *testing.T) {
	c, err := ParseConfig([]byte(`{"routes":[{"path":"*","lane":"php"}]}`), "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/login/a\nb", "/users/auth/x\ny/callback"} {
		if rt, _ := c.MatchPinned("POST", path); !rt.Guarded {
			t.Errorf("%q not pinned", path)
		}
	}
}
