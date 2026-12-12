package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Login, logout, registration and password routes never reach a lane (docs/plans/login-writes.md).
// Every way the proxy can pick a lane is configured to pick one here; the lanes count what arrives.

// authFixture is shared with tests/AuthPinsTest.php, so both copies of the pattern meet the same paths.
func authFixture(t *testing.T) (f struct{ Auth, Spellings, Other []string }) {
	t.Helper()
	b, err := os.ReadFile("testdata/auth_paths.json")
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil || len(f.Auth) == 0 || len(f.Spellings) == 0 || len(f.Other) == 0 {
		t.Fatalf("testdata/auth_paths.json: %v", err)
	}
	return f
}

type counted struct {
	*httptest.Server
	hits atomic.Int64
}

func countedLane(t *testing.T, name string, status int) *counted {
	c := &counted{}
	// not a ServeMux: it would answer //login with its own redirect and hide the hit
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.hits.Add(1)
		w.WriteHeader(status)
		fmt.Fprint(w, name)
	}))
	t.Cleanup(c.Close)
	return c
}

func authReq(t *testing.T, method, url string, hdr ...string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader("_method=delete"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestAuthRoutesNeverReachALane(t *testing.T) {
	fix := authFixture(t)
	authPaths := append(fix.Auth, fix.Spellings...)
	catchAll := `{"path":"/*","lane":"rust"}`
	explicit := `{"path":"/login*","lane":"rust"},{"path":"/logout","lane":"go"},{"path":"/session*","lane":"rust","rate_limit":{"max":100000,"window":60}},{"path":"/*","lane":"go"}`
	// canary and shadow on a route that itself says "the origin": the pin must beat both
	canary := func(o string) string {
		return fmt.Sprintf(`{"path":"/*","lane":%q,"canary":{"percent":100,"lane":"rust","sticky":"none"}}`, o)
	}
	for _, origin := range []string{"php", "rails", "node"} {
		up, rust, golang := countedLane(t, origin, 200), countedLane(t, "rust", 200), countedLane(t, "go", 200)
		lanes := map[string]string{origin: up.URL, "rust": rust.URL, "go": golang.URL}
		base := fmt.Sprintf(`,"origin":%q`, origin)
		cases := map[string]struct {
			routes, extra string
			hdr           []string
			mod           func(*Proxy)
		}{
			"catch-all rule":  {routes: catchAll},
			"explicit rules":  {routes: explicit},
			"canary":          {routes: canary(origin)},
			"shadow":          {routes: fmt.Sprintf(`{"path":"/*","lane":%q,"shadow":true,"shadow_lane":"go"}`, origin), extra: `,"shadow":{"sample":1,"report":"` + t.TempDir() + `/s.jsonl"}`},
			"cache":           {routes: `{"path":"/*","lane":"rust","cache":{"ttl":60}}`},
			"fallback lane":   {extra: `,"fallback_lane":"rust","fallback_failover":"go"`},
			"redis override":  {mod: func(p *Proxy) { p.fb.override, p.fb.at = "rust", time.Now().Add(time.Hour) }},
			"visitor cookie":  {extra: `,"fallback_cookie":"laneshift_lane"`, hdr: []string{"Cookie", "laneshift_lane=go"}},
			"forced lane":     {extra: `,"allow_force_lane":true`, hdr: []string{forceLaneHeader, "rust"}},
			"forced catchall": {routes: catchAll, extra: `,"allow_force_lane":true`, hdr: []string{forceLaneHeader, "go"}},
			"exported junk":   {routes: catchAll, extra: `,"pins":[]`},
		}
		for name, tc := range cases {
			srv, p := newProxyServer(t, tc.routes, lanes, base+tc.extra, tc.mod)
			for _, path := range authPaths {
				for _, m := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
					before := rust.hits.Load() + golang.hits.Load()
					resp := authReq(t, m, srv.URL+path, tc.hdr...)
					p.wg.Wait() // shadow replays run after the response
					if got := rust.hits.Load() + golang.hits.Load(); got != before || resp.Header.Get("X-Laneshift-Lane") != origin || resp.Header.Get("X-Laneshift-Pinned") != "auth" {
						t.Fatalf("origin %s, %s: %s %s reached a lane (lane=%q pinned=%q hits %d->%d)", origin, name, m, path,
							resp.Header.Get("X-Laneshift-Lane"), resp.Header.Get("X-Laneshift-Pinned"), before, got)
					}
				}
			}
		}
	}
}

// Failover: with the origin failing, an auth GET is an error, never a lane's answer.
func TestAuthRoutesDoNotFailOver(t *testing.T) {
	up, rust := countedLane(t, "php", 500), countedLane(t, "rust", 200)
	srv, _ := newProxyServer(t, "", map[string]string{"php": up.URL, "rust": rust.URL}, `,"fallback_failover":"rust"`, nil)
	for _, path := range authFixture(t).Auth {
		if resp := authReq(t, "GET", srv.URL+path); resp.StatusCode != 500 || rust.hits.Load() != 0 {
			t.Fatalf("GET %s: status %d, rust hits %d", path, resp.StatusCode, rust.hits.Load())
		}
	}
}

func TestAuthRoutesWebSocketUpgradeStaysOnOrigin(t *testing.T) {
	up, rust := countedLane(t, "php", 200), countedLane(t, "rust", 200)
	srv, _ := newProxyServer(t, `{"path":"/*","lane":"rust"}`, map[string]string{"php": up.URL, "rust": rust.URL}, "", nil)
	wsDial(t, srv.URL, "/login")
	if rust.hits.Load() != 0 || up.hits.Load() != 1 {
		t.Fatalf("upgrade: rust %d origin %d", rust.hits.Load(), up.hits.Load())
	}
}

// An origin's custom auth path (exported with reason "auth") is protected like the built-ins.
func TestExportedAuthPins(t *testing.T) {
	up, rust := countedLane(t, "php", 200), countedLane(t, "rust", 200)
	srv, _ := newProxyServer(t, `{"path":"/*","lane":"rust"}`, map[string]string{"php": up.URL, "rust": rust.URL},
		`,"allow_force_lane":true,"pins":[{"path":"/Konto/anmelden","reason":"auth"}]`, nil)
	// Rails serves `.format`, PHP front controllers serve `/index.php/...`
	for _, path := range []string{"/Konto/anmelden", "/konto/anmelden/", "//Konto//anmelden", "/konto/anmelden.json", "/index.php/konto/anmelden"} {
		authReq(t, "POST", srv.URL+path)
		authReq(t, "POST", srv.URL+path, forceLaneHeader, "rust")
		if rust.hits.Load() != 0 {
			t.Fatalf("%s reached rust", path)
		}
	}
}

// Ordinary paths that merely look alike still move.
func TestAuthPinsDoNotSwallowOtherPaths(t *testing.T) {
	c, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://r:1"}},"routes":[{"path":"/*","lane":"rust"}]}`), "http://p:1")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range authFixture(t).Other {
		if rt, _ := c.MatchPinned("GET", path); rt.Lane != "rust" {
			t.Errorf("%s -> %s (pinned %q)", path, rt.Lane, rt.Pinned)
		}
	}
}

// A pin list the proxy cannot read must not be dropped quietly: that would unpin a custom login path.
func TestMalformedPinsRejectTheConfig(t *testing.T) {
	for _, pins := range []string{`"nope"`, `[{"path":"login","reason":"auth"}]`, `[{"reason":"auth"}]`} {
		if _, err := ParseConfig([]byte(`{"lanes":{},"routes":[],"pins":`+pins+`}`), "http://p:1"); err == nil {
			t.Errorf("pins %s accepted", pins)
		}
	}
}
