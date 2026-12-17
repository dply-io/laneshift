package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func answer(name string, status int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__laneshift/health" {
			fmt.Fprintf(w, `{"ok":true,"lane":%q}`, name)
			return
		}
		w.WriteHeader(status)
		fmt.Fprintf(w, "%s %s", name, r.Method)
	}))
}

func fetch(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func consoleLocal(p *Proxy) { p.ConsoleLocal = true }

func fallbackStats(t *testing.T, base string) map[string]any {
	t.Helper()
	_, body := fetch(t, "GET", base+"/__laneshift/fallback")
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return m
}

const pins = `{"path":"/pinned*","lane":"php"},{"path":"/rustonly","lane":"rust"}`

func TestFallbackLaneServesUnmatchedAndPinsStay(t *testing.T) {
	php, rust := answer("php", 200), answer("rust", 200)
	defer php.Close()
	defer rust.Close()
	srv, _ := newProxyServer(t, pins, map[string]string{"php": php.URL, "rust": rust.URL}, `,"fallback_lane":"rust"`, consoleLocal)
	for path, want := range map[string]string{"/anything": "rust", "/pinned/x": "php", "/rustonly": "rust"} {
		resp, body := fetch(t, "GET", srv.URL+path)
		if got := resp.Header.Get("X-Laneshift-Lane"); got != want || !strings.HasPrefix(body, want) {
			t.Errorf("%s: header %q body %q, want %s", path, got, body, want)
		}
	}
	if s := fallbackStats(t, srv.URL); s["lane"] != "rust" || s["source"] != "config" {
		t.Errorf("stats %v", s)
	}
}

func TestFallbackConfigValidation(t *testing.T) {
	for _, extra := range []string{`,"fallback_lane":"go"`, `,"fallback_failover":"rust"`} {
		_, err := ParseConfig([]byte(`{"lanes":{"php":{"url":"http://127.0.0.1:1"}},"routes":[]`+extra+`}`), "")
		if err == nil {
			t.Errorf("%s accepted", extra)
		}
	}
}

func TestFallbackFailover(t *testing.T) {
	php, rust := answer("php", 200), answer("rust", 503)
	defer php.Close()
	srv, _ := newProxyServer(t, pins, map[string]string{"php": php.URL, "rust": rust.URL}, `,"fallback_lane":"rust","fallback_failover":"php"`, consoleLocal)

	resp, body := fetch(t, "GET", srv.URL+"/page")
	if resp.StatusCode != 200 || body != "php GET" || resp.Header.Get("X-Laneshift-Lane") != "php" || resp.Header.Get("X-Laneshift-Failover") != "rust" {
		t.Errorf("GET failover: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if resp, _ = fetch(t, "HEAD", srv.URL+"/page"); resp.Header.Get("X-Laneshift-Failover") != "rust" {
		t.Error("HEAD not retried")
	}
	// POST is never retried: the lane's own 503 is relayed and says rust.
	resp, body = fetch(t, "POST", srv.URL+"/page")
	if resp.StatusCode != 503 || body != "rust POST" || resp.Header.Get("X-Laneshift-Lane") != "rust" {
		t.Errorf("POST: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	// A matched route is not retried either.
	if resp, _ = fetch(t, "GET", srv.URL+"/rustonly"); resp.StatusCode != 503 || resp.Header.Get("X-Laneshift-Failover") != "" {
		t.Errorf("matched route retried: %d %v", resp.StatusCode, resp.Header)
	}
	s := fallbackStats(t, srv.URL)
	if s["failovers"] != float64(2) {
		t.Errorf("failovers = %v, want 2 (stats %v)", s["failovers"], s)
	}

	// Connection error: lane is down.
	rust.Close()
	resp, body = fetch(t, "GET", srv.URL+"/page2")
	if resp.StatusCode != 200 || body != "php GET" || resp.Header.Get("X-Laneshift-Lane") != "php" {
		t.Errorf("connect failover: %d %q", resp.StatusCode, body)
	}
	// Without fallback_failover the 5xx/502 is passed on.
	srv2, _ := newProxyServer(t, "", map[string]string{"php": php.URL, "rust": "http://127.0.0.1:1"}, `,"fallback_lane":"rust"`, consoleLocal)
	if resp, _ = fetch(t, "GET", srv2.URL+"/x"); resp.StatusCode != 502 {
		t.Errorf("no failover configured: %d", resp.StatusCode)
	}
}

func TestFallbackStartupAndReloadCheck(t *testing.T) {
	php := answer("php", 200)
	defer php.Close()
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"php":{"url":%q},"rust":{"url":"http://127.0.0.1:1"}},"routes":[],"fallback_lane":"rust"}`, php.URL)), "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(cfg)
	if err := p.checkFallback(cfg, 0); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("unreachable fallback accepted: %v", err)
	}
	p.Force = true
	if err := p.checkFallback(cfg, 0); err != nil {
		t.Fatalf("--force: %v", err)
	}
	cfg2, _ := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"php":{"url":%q}},"routes":[]}`, php.URL)), "")
	p.Force = false
	if err := p.checkFallback(cfg2, 0); err != nil {
		t.Fatalf("php fallback needs no check: %v", err)
	}
}

func TestFallbackRedisOverride(t *testing.T) {
	url := startRedis(t)
	php, rust := answer("php", 200), answer("rust", 200)
	defer php.Close()
	defer rust.Close()
	srv, p := newProxyServer(t, "", map[string]string{"php": php.URL, "rust": rust.URL}, `,"rate_limit":{"redis":"`+url+`","prefix":"t_"}`, consoleLocal)
	rdb, _ := ParseRedisURL(url)
	set := func(v string) {
		ctx := context.Background()
		var err error
		if v == "" {
			_, err = rdb.Do(ctx, "DEL", "t_"+fallbackKey)
		} else {
			_, err = rdb.Do(ctx, "SET", "t_"+fallbackKey, v)
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(fallbackPoll + 100*time.Millisecond)
	}
	lane := func() string { r, _ := fetch(t, "GET", srv.URL+"/x"); return r.Header.Get("X-Laneshift-Lane") }
	if lane() != "php" {
		t.Fatal("default is php")
	}
	set("rust")
	if lane() != "rust" {
		t.Error("override rust ignored")
	}
	if s := fallbackStats(t, srv.URL); s["source"] != "redis" {
		t.Errorf("source %v", s)
	}
	set("go") // not a configured lane: ignored
	if lane() != "php" {
		t.Error("unconfigured override honoured")
	}
	set("rust")
	set("")
	if lane() != "php" {
		t.Error("DEL did not return control to config")
	}
	_ = p
}
