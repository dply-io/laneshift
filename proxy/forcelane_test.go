package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func laneStub(name string, seen *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = r.Header.Get(forceLaneHeader)
		w.Write([]byte(name))
	}))
}

func forceReq(t *testing.T, url, lane string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url+"/x", nil)
	if lane != "" {
		req.Header.Set(forceLaneHeader, lane)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 16)
	n, _ := resp.Body.Read(b)
	return resp, string(b[:n])
}

func TestForceLane(t *testing.T) {
	var seenP, seenR string
	php, rust := laneStub("php", &seenP), laneStub("rust", &seenR)
	defer php.Close()
	defer rust.Close()
	lanes := map[string]string{"php": php.URL, "rust": rust.URL}
	route := `{"path":"/x","lane":"rust"}`

	on, _ := newProxyServer(t, route, lanes, `,"allow_force_lane":true`, nil)
	if resp, body := forceReq(t, on.URL, "php"); body != "php" || resp.Header.Get("X-Laneshift-Forced") != "php" || resp.Header.Get("X-Laneshift-Lane") != "php" {
		t.Fatalf("force php: %q %v", body, resp.Header)
	}
	if seenP != "" {
		t.Fatal("force header leaked to lane")
	}
	if resp, body := forceReq(t, on.URL, ""); body != "rust" || resp.Header.Get("X-Laneshift-Forced") != "" {
		t.Fatalf("no header should route normally: %q", body)
	}
	if resp, body := forceReq(t, on.URL, "ruby"); body != "rust" || resp.Header.Get("X-Laneshift-Forced") != "" || seenR != "" {
		t.Fatalf("unknown lane ignored+stripped: %q seen=%q", body, seenR)
	}

	off, _ := newProxyServer(t, route, lanes, ``, nil)
	if resp, body := forceReq(t, off.URL, "php"); body != "rust" || resp.Header.Get("X-Laneshift-Forced") != "" || seenR != "" {
		t.Fatalf("flag off must ignore+strip: %q seen=%q", body, seenR)
	}
}

func TestForceLaneNonLoopback(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://127.0.0.1:1"}},"routes":[],"allow_force_lane":true}`), "http://127.0.0.1:2")
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]string{"127.0.0.1:5": "rust", "[::1]:5": "rust", "203.0.113.5:5": ""} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr, r.Host = addr, "127.0.0.1:8080"
		r.Header.Set(forceLaneHeader, "rust")
		if got := forcedLane(cfg, r); got != want {
			t.Errorf("%s: got %q want %q", addr, got, want)
		}
		if r.Header.Get(forceLaneHeader) != "" {
			t.Errorf("%s: header not stripped", addr)
		}
	}
}

// A loopback TLS terminator / reverse proxy adds forwarding headers: the visitor is not local, so refuse.
func TestForceLaneRefusedBehindForwarder(t *testing.T) {
	cfg, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://127.0.0.1:1"}},"routes":[],"allow_force_lane":true}`), "http://127.0.0.1:2")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-Ip"} {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr, r.Host = "127.0.0.1:5", "127.0.0.1:8080"
		r.Header.Set(forceLaneHeader, "rust")
		r.Header.Set(h, "198.51.100.7")
		if got := forcedLane(cfg, r); got != "" {
			t.Errorf("%s present: forced %q", h, got)
		}
	}
}
