package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFallbackCookiePerVisitor(t *testing.T) {
	var seen string
	php, rust := laneStub("php", &seen), laneStub("rust", &seen)
	defer php.Close()
	defer rust.Close()
	lanes := map[string]string{"php": php.URL, "rust": rust.URL}
	route := `{"path":"/pinned","lane":"php","pinned":"needs \"artisan\""}`

	get := func(url, path, cookie string) (string, http.Header) {
		req, _ := http.NewRequest("GET", url+path, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "lsl", Value: cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.Header.Get("X-Laneshift-Lane"), resp.Header
	}
	on, _ := newProxyServer(t, route, lanes, `,"fallback_cookie":"lsl"`, func(p *Proxy) { p.ConsoleLocal = true })
	if l, h := get(on.URL, "/x", "rust"); l != "rust" || !strings.Contains(strings.Join(h.Values("Server-Timing"), ","), `lane;desc="rust"`) {
		t.Fatalf("cookie picks the lane: %q %v", l, h)
	}
	if l, _ := get(on.URL, "/x", ""); l != "php" {
		t.Fatalf("another visitor is unaffected: %q", l)
	}
	if l, _ := get(on.URL, "/x", "ruby"); l != "php" {
		t.Fatalf("unknown lane ignored: %q", l)
	}
	if l, h := get(on.URL, "/pinned", "rust"); l != "php" || h.Get("X-Laneshift-Pinned") != `needs "artisan"` ||
		!strings.Contains(strings.Join(h.Values("Server-Timing"), ","), `pin;desc="needs \"artisan\""`) {
		t.Fatalf("pinned route wins and says why: %q %v", l, h)
	}
	resp, err := http.Get(on.URL + "/__laneshift/fallback")
	if err != nil {
		t.Fatal(err)
	}
	status, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(status), `"lanes":["php","rust"]`) || !strings.Contains(string(status), `"origin":"php"`) {
		t.Fatalf("status names the lanes and the origin: %s", status)
	}
	off, _ := newProxyServer(t, route, lanes, ``, nil)
	if l, _ := get(off.URL, "/x", "rust"); l != "php" {
		t.Fatalf("cookie is opt-in: %q", l)
	}
}
