package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func lane(name string, h http.HandlerFunc) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/__laneshift/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"lane":%q}`, name)
	})
	if h == nil {
		h = func(http.ResponseWriter, *http.Request) {}
	}
	mux.HandleFunc("/", h)
	return httptest.NewServer(mux)
}

func cfgJSON(rust, php string, extra string) []byte {
	return []byte(fmt.Sprintf(`{"lanes":{"rust":{"url":%q},"php":{"url":%q}},"routes":[
	 {"path":"/search*","lane":"rust"},
	 {"path":"/export/*","lane":"rust","methods":["GET","POST"]},
	 {"path":"/api/v2/*","lane":"rust","shadow":true}]%s}`, rust, php, extra))
}

func get(t *testing.T, url string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestGlobMatching(t *testing.T) {
	c, err := ParseConfig(cfgJSON("http://r:1", "http://p:1", `,"shadow":{"sample":1}`), "")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		method, path string
		lane         string
		ok           bool
	}{
		{"GET", "/search", "rust", true},
		{"GET", "/search/a/b", "rust", true},
		{"GET", "/searching", "rust", true}, // trailing * matches any chars
		{"GET", "/export/x/y", "rust", true},
		{"PUT", "/export/x", "", false}, // method filtered
		{"GET", "/export", "", false},
		{"GET", "/api/v2/users", "rust", true},
		{"GET", "/other", "", false},
	}
	for _, tc := range cases {
		r, ok := c.Match(tc.method, tc.path)
		if ok != tc.ok || (ok && r.Lane != tc.lane) {
			t.Errorf("%s %s: got %v %v", tc.method, tc.path, r.Lane, ok)
		}
	}
	// first match wins
	c2, _ := ParseConfig([]byte(`{"lanes":{"a":{"url":"http://a:1"},"b":{"url":"http://b:1"}},
	 "routes":[{"path":"/x*","lane":"a"},{"path":"/x/y","lane":"b"}]}`), "http://p:1")
	if r, _ := c2.Match("GET", "/x/y"); r.Lane != "a" {
		t.Errorf("first match should win, got %s", r.Lane)
	}
	if r, _ := c.Match("GET", "/a.b"); r.Lane != "" {
		t.Error("regexp metachar leak")
	}
}

func TestConfigValidation(t *testing.T) {
	for _, bad := range []string{
		`{`, `{"lanes":{"x":{"url":"nope"}}}`,
		`{"routes":[{"path":"/a","lane":"ghost"}]}`,
		`{"routes":[{"path":"","lane":"php"}]}`,
		`{"shadow":{"sample":2}}`,
	} {
		if _, err := ParseConfig([]byte(bad), "http://p:1"); err == nil {
			t.Errorf("expected error for %s", bad)
		}
	}
}

func TestRoutingHeadersAndFallback(t *testing.T) {
	echo := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "%s|%s|%s|%s|%s|%s", name, r.URL.RequestURI(), r.Header.Get("X-Laneshift-Lane"),
				r.Header.Get("X-Laneshift-Request-Id"), r.Header.Get("X-Forwarded-Host"), r.Host)
		}
	}
	rust, php := lane("rust", echo("rust")), lane("php", echo("php"))
	defer rust.Close()
	defer php.Close()
	c, err := ParseConfig(cfgJSON(rust.URL, php.URL, `,"shadow":{"sample":0}`), "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewProxy(c))
	defer srv.Close()

	resp, body := get(t, srv.URL+"/search?q=1", "X-Laneshift-Request-Id", "abc")
	f := strings.Split(body, "|")
	if f[0] != "rust" || f[1] != "/search?q=1" || f[2] != "rust" || f[3] != "abc" || f[4] == "" || f[5] != strings.TrimPrefix(srv.URL, "http://") {
		t.Errorf("rust lane saw %q", body)
	}
	if resp.Header.Get("X-Laneshift-Request-Id") != "abc" {
		t.Error("request id not echoed")
	}
	_, body = get(t, srv.URL+"/dashboard")
	f = strings.Split(body, "|")
	if f[0] != "php" || f[2] != "php" || len(f[3]) != 32 {
		t.Errorf("php fallback saw %q", body)
	}
}

func TestLaneEchoDoesNotDuplicateHeaders(t *testing.T) {
	echo := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Laneshift-Request-Id", r.Header.Get("X-Laneshift-Request-Id"))
		w.Header().Set("X-Laneshift-Lane", "x")
		fmt.Fprint(w, "ok")
	}
	rust, php := lane("rust", echo), lane("php", echo)
	defer rust.Close()
	defer php.Close()
	c, err := ParseConfig(cfgJSON(rust.URL, php.URL, `,"shadow":{"sample":0}`), "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewProxy(c))
	defer srv.Close()
	resp, _ := get(t, srv.URL+"/search", "X-Laneshift-Request-Id", "abc")
	for _, h := range []string{"X-Laneshift-Request-Id", "X-Laneshift-Lane"} {
		if n := len(resp.Header.Values(h)); n != 1 {
			t.Errorf("%s has %d values, want 1", h, n)
		}
	}
	if resp.Header.Get("X-Laneshift-Lane") != "rust" || resp.Header.Get("X-Laneshift-Request-Id") != "abc" {
		t.Errorf("proxy values lost: %v", resp.Header)
	}
}

func TestBadGateway(t *testing.T) {
	php := lane("php", func(w http.ResponseWriter, r *http.Request) {})
	defer php.Close()
	c, err := ParseConfig(cfgJSON("http://127.0.0.1:1", php.URL, ``), "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(c)
	p.logf = func(string, ...any) {}
	srv := httptest.NewServer(p)
	defer srv.Close()
	resp, _ := get(t, srv.URL+"/search")
	if resp.StatusCode != 502 {
		t.Errorf("status %d", resp.StatusCode)
	}
}

func TestHealthAggregate(t *testing.T) {
	rust, php := lane("rust", nil), lane("php", nil)
	defer php.Close()
	c, err := ParseConfig(cfgJSON(rust.URL, php.URL, ``), "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewProxy(c))
	defer srv.Close()
	resp, body := get(t, srv.URL+"/__laneshift/health")
	if resp.StatusCode != 200 || !strings.Contains(body, `"ok":true`) || !strings.Contains(body, `"rust"`) {
		t.Errorf("healthy: %d %s", resp.StatusCode, body)
	}
	rust.Close()
	resp, body = get(t, srv.URL+"/__laneshift/health")
	if resp.StatusCode != 503 || !strings.Contains(body, `"ok":false`) {
		t.Errorf("degraded: %d %s", resp.StatusCode, body)
	}
}

func readReport(t *testing.T, path string) []Report {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Report
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r Report
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestShadow(t *testing.T) {
	var phpHits, phpShadow atomic.Int32
	rust := lane("rust", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/same") {
			io.WriteString(w, `{"b":1,"a":{"y":2,"x":[1,2]}}`)
		} else {
			io.WriteString(w, `{"v":"rust"}`)
		}
	})
	php := lane("php", func(w http.ResponseWriter, r *http.Request) {
		phpHits.Add(1)
		if r.Header.Get("X-Laneshift-Shadow") == "1" {
			phpShadow.Add(1)
		}
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/same") {
			io.WriteString(w, `{ "a": {"x":[1,2], "y":2}, "b": 1 }`) // different order/whitespace
		} else if strings.HasSuffix(r.URL.Path, "/status") {
			w.WriteHeader(404)
		} else {
			io.WriteString(w, `{"v":"php"}`)
		}
	})
	defer rust.Close()
	defer php.Close()
	report := filepath.Join(t.TempDir(), "sub", "shadow.jsonl")
	c, err := ParseConfig(cfgJSON(rust.URL, php.URL, fmt.Sprintf(`,"shadow":{"sample":0.5,"report":%q}`, report)), "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(c)
	srv := httptest.NewServer(p)
	defer srv.Close()

	// sampling: Rand above sample => no shadow
	p.Rand = func() float64 { return 0.9 }
	get(t, srv.URL+"/api/v2/same")
	p.wg.Wait()
	if len(readReport(t, report)) != 0 || phpHits.Load() != 0 {
		t.Fatal("unsampled request was shadowed")
	}
	p.Rand = func() float64 { return 0.1 }
	// non-shadow route and non-GET are never shadowed
	get(t, srv.URL+"/search")
	req, _ := http.NewRequest("POST", srv.URL+"/api/v2/same", strings.NewReader("x"))
	if r, err := http.DefaultClient.Do(req); err == nil {
		r.Body.Close()
	}
	p.wg.Wait()
	if phpHits.Load() != 0 {
		t.Fatalf("php hit %d times unexpectedly", phpHits.Load())
	}

	_, body := get(t, srv.URL+"/api/v2/same?z=1")
	if body != `{"b":1,"a":{"y":2,"x":[1,2]}}` {
		t.Errorf("client must get untouched primary body, got %s", body)
	}
	get(t, srv.URL+"/api/v2/diff")
	get(t, srv.URL+"/api/v2/status")
	p.wg.Wait()

	reps := readReport(t, report)
	if len(reps) != 3 || phpShadow.Load() != 3 {
		t.Fatalf("reports=%d phpShadow=%d", len(reps), phpShadow.Load())
	}
	byPath := map[string]Report{}
	for _, r := range reps {
		byPath[r.Path] = r
	}
	reps = []Report{byPath["/api/v2/same"], byPath["/api/v2/diff"], byPath["/api/v2/status"]}
	if r := reps[0]; !r.StatusMatch || r.BodyMatch == nil || !*r.BodyMatch || !strings.HasPrefix(r.Query, "z=") || r.Query == "z=1" || r.Shadow.MS < 15 {
		t.Errorf("same: %+v", r)
	}
	if r := reps[1]; !r.StatusMatch || *r.BodyMatch {
		t.Errorf("diff: %+v", r)
	}
	if r := reps[2]; r.StatusMatch || r.Shadow.Status != 404 || r.Primary.Status != 200 {
		t.Errorf("status: %+v", r)
	}
	if reps[0].RequestID == "" || reps[0].Primary.Lane != "rust" || reps[0].Shadow.Lane != "php" {
		t.Errorf("meta: %+v", reps[0])
	}
}

func TestHotReload(t *testing.T) {
	a := lane("a", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "A") })
	b := lane("b", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "B") })
	defer a.Close()
	defer b.Close()
	path := filepath.Join(t.TempDir(), "config.json")
	write := func(s string) {
		tmp := path + ".tmp"
		os.WriteFile(tmp, []byte(s), 0o644)
		os.Rename(tmp, path)
	}
	mk := func(u string) string {
		return fmt.Sprintf(`{"lanes":{"x":{"url":%q},"php":{"url":%q}},"routes":[{"path":"/r*","lane":"x"}]}`, u, a.URL)
	}
	write(mk(a.URL))
	c, _ := LoadConfig(path, "")
	p := NewProxy(c)
	var logs []string
	p.logf = func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	srv := httptest.NewServer(p)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go watchConfig(ctx, p, path, "", 10*time.Millisecond, nil)

	if _, body := get(t, srv.URL+"/r"); body != "A" {
		t.Fatal(body)
	}
	wait := func(want string) {
		t.Helper()
		for i := 0; i < 200; i++ {
			if _, body := get(t, srv.URL+"/r"); body == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("never saw %s", want)
	}
	write(mk(b.URL))
	wait("B")
	write(`{"routes":[{"path":"/r","lane":"nope"}]}`) // invalid: keep previous
	time.Sleep(100 * time.Millisecond)
	if _, body := get(t, srv.URL+"/r"); body != "B" {
		t.Errorf("invalid config replaced good one: %s", body)
	}
	write(mk(a.URL))
	wait("A")
}

func TestShadowHeadersSanitized(t *testing.T) {
	rust := lane("rust", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "x") })
	got := make(chan http.Header, 1)
	php := lane("php", func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- r.Header.Clone():
		default:
		}
		io.WriteString(w, "x")
	})
	defer rust.Close()
	defer php.Close()
	report := filepath.Join(t.TempDir(), "r.jsonl")
	c, err := ParseConfig(cfgJSON(rust.URL, php.URL, fmt.Sprintf(`,"shadow":{"sample":1,"report":%q}`, report)), "")
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(c)
	srv := httptest.NewServer(p)
	defer srv.Close()
	get(t, srv.URL+"/api/v2/h", "X-Forwarded-For", "6.6.6.6", "X-Real-Ip", "6.6.6.6", "Forwarded", "for=6.6.6.6")
	p.wg.Wait()
	h := <-got
	// a loopback peer is a local front, so its X-Forwarded-For hop is the visitor
	if h.Get("X-Forwarded-For") != "6.6.6.6" || h.Get("X-Real-Ip") != "" || h.Get("Forwarded") != "" {
		t.Errorf("spoofed headers leaked: %v", h)
	}
	if fi, err := os.Stat(report); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("report perms: %v %v", fi, err)
	}
}
