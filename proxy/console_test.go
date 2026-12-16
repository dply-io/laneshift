package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConsoleLoopbackRefusedBehindForwardingProxy(t *testing.T) {
	r := httptest.NewRequest("GET", "/__laneshift/stats", nil)
	r.RemoteAddr, r.Host = "127.0.0.1:5555", "localhost:8080"
	if !consoleAllowed("", true, r) {
		t.Fatal("plain loopback must be allowed with the opt-in")
	}
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if consoleAllowed("", true, r) {
		t.Error("loopback behind a forwarding proxy must need a token")
	}
}

func consoleFixture(t *testing.T, token string) (string, *Proxy) {
	t.Helper()
	l := lane("go", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			w.WriteHeader(500)
			return
		}
		time.Sleep(5 * time.Millisecond)
		fmt.Fprint(w, "ok")
	})
	t.Cleanup(l.Close)
	srv, p := newProxyServer(t, `{"path":"/api/*","lane":"go"},{"path":"/boom","lane":"go"}`, map[string]string{"go": l.URL}, "", func(p *Proxy) { p.ConsoleToken, p.ConsoleLocal = token, true })
	return srv.URL, p
}

func TestConsoleStatsAndHTMLOnLoopback(t *testing.T) {
	u, _ := consoleFixture(t, "")
	for i := 0; i < 5; i++ {
		get(t, u+"/api/x")
	}
	get(t, u+"/boom")
	r, b := get(t, u+"/__laneshift/stats")
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("stats: %d %v", r.StatusCode, r.Header)
	}
	var s StatsDoc
	if err := json.Unmarshal([]byte(b), &s); err != nil {
		t.Fatal(err, b)
	}
	g := s.Lanes["go"]
	if g.Requests != 6 || g.Errors != 1 || g.P95 <= 0 || s.Requests < 6 {
		t.Errorf("go lane = %+v total=%d", g, s.Requests)
	}
	var hits uint64
	for _, rt := range s.Routes {
		hits += rt.Hits
	}
	if hits != 6 {
		t.Errorf("route hits = %d", hits)
	}
	// console requests themselves are not counted
	_, b2 := get(t, u+"/__laneshift/stats")
	var s2 StatsDoc
	json.Unmarshal([]byte(b2), &s2)
	if s2.Requests != s.Requests {
		t.Errorf("console traffic counted: %d -> %d", s.Requests, s2.Requests)
	}
	r, page := get(t, u+"/__laneshift/console")
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") || !strings.Contains(page, "EventSource") && !strings.Contains(page, "/stream") {
		t.Errorf("console page: %d %q", r.StatusCode, r.Header.Get("Content-Type"))
	}
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "default-src") {
		t.Error("missing CSP")
	}
}

func TestConsoleDeniedForNonLoopback(t *testing.T) {
	_, p := consoleFixture(t, "")
	for _, path := range []string{"/__laneshift/console", "/__laneshift/stats", "/__laneshift/stream"} {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "203.0.113.5:4000"
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Errorf("%s = %d", path, rec.Code)
		}
	}
}

func TestConsoleTokenMode(t *testing.T) {
	u, _ := consoleFixture(t, "s3cret")
	if r, _ := get(t, u+"/__laneshift/stats"); r.StatusCode != 401 {
		t.Errorf("no token (even loopback) = %d", r.StatusCode)
	}
	if r, _ := get(t, u+"/__laneshift/stats", "Authorization", "Bearer nope"); r.StatusCode != 401 {
		t.Errorf("bad token = %d", r.StatusCode)
	}
	if r, _ := get(t, u+"/__laneshift/stats", "Authorization", "Bearer s3cret"); r.StatusCode != 200 {
		t.Errorf("bearer = %d", r.StatusCode)
	}
	// with a token the page must leave no link to the stats: a new tab cannot send the header
	if r, page := get(t, u+"/__laneshift/console?token=s3cret"); r.StatusCode != 200 || !strings.Contains(page, "removeAttribute('href')") {
		t.Errorf("page ?token = %d", r.StatusCode)
	}
	if r, _ := get(t, u+"/__laneshift/stats?token=s3cret"); r.StatusCode != 401 {
		t.Errorf("data via ?token must be refused, got %d", r.StatusCode)
	}
}

func TestConsoleStreamSendsStatsEvents(t *testing.T) {
	u, _ := consoleFixture(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u+"/__laneshift/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("content-type %q", resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	n := 0
	for sc.Scan() && n < 2 {
		if line := sc.Text(); strings.HasPrefix(line, "data:") {
			var s StatsDoc
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &s); err != nil {
				t.Fatal(err, line)
			}
			n++
		}
	}
	if n < 2 {
		t.Fatalf("got %d events", n)
	}
}
