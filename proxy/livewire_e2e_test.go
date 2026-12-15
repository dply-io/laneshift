package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// End to end with a real Livewire v3 component: demo/ app (php -S) behind the proxy, a stub Rust lane taking
// everything else ("/*" -> rust stands in for fallback_lane=rust, §29). Skipped when php or demo/vendor is missing.
func TestLivewireStaysOnPHPThroughProxy(t *testing.T) {
	demo, _ := filepath.Abs("../demo")
	if _, err := os.Stat(filepath.Join(demo, "vendor/livewire/livewire")); err != nil {
		t.Skip("demo/vendor/livewire missing (cd demo && composer install)")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php not installed")
	}
	tmp := t.TempDir()
	env := append(os.Environ(), "APP_KEY=base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=", "APP_ENV=testing", "APP_DEBUG=false",
		"SESSION_DRIVER=file", "CACHE_STORE=file", "QUEUE_CONNECTION=sync", "DB_CONNECTION=sqlite", "DB_DATABASE="+filepath.Join(tmp, "db.sqlite"),
		"LARAVEL_STORAGE_PATH="+tmp, "PHP_CLI_SERVER_WORKERS=4", "APP_URL=http://127.0.0.1")
	for _, d := range []string{"framework/sessions", "framework/cache/data", "framework/views", "logs"} {
		_ = os.MkdirAll(filepath.Join(tmp, d), 0o755)
	}

	// the real exporter: pins come from the router, not from this test
	cfgPath := filepath.Join(tmp, "config.json")
	cmd := exec.Command(php, "artisan", "laneshift:export-config", "--path="+cfgPath)
	cmd.Dir, cmd.Env = demo, env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("export-config: %v\n%s", err, out)
	}
	var exported struct {
		Pins   []json.RawMessage `json:"pins"`
		Routes []json.RawMessage `json:"routes"`
	}
	b, _ := os.ReadFile(cfgPath)
	if err := json.Unmarshal(b, &exported); err != nil || len(exported.Pins) == 0 {
		t.Fatalf("exported config has no pins: %v\n%s", err, b)
	}

	// a PHP pin for the counter fragment, as exported
	var counter []json.RawMessage
	for _, r := range exported.Routes {
		if strings.Contains(strings.ReplaceAll(string(r), `\/`, "/"), `"/demo/livewire/counter"`) {
			counter = append(counter, r)
		}
	}
	if len(counter) == 0 {
		t.Fatal("exported config does not pin /demo/livewire/counter")
	}

	port := freePort(t)
	srv := exec.Command(php, "-S", fmt.Sprintf("127.0.0.1:%d", port), filepath.Join(demo, "vendor/laravel/framework/src/Illuminate/Foundation/resources/server.php"))
	srv.Dir, srv.Env = filepath.Join(demo, "public"), append(env, "PHP_CLI_SERVER_WORKERS=4")
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Process.Kill(); _ = srv.Wait() })
	phpURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitUp(t, phpURL+"/__laneshift/health")

	var rustHits atomic.Int32
	var seenCSRF, seenCookie atomic.Value
	rust := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__laneshift/health" {
			fmt.Fprint(w, `{"ok":true,"lane":"rust"}`)
			return
		}
		rustHits.Add(1)
		seenCSRF.Store(r.Header.Get("X-CSRF-TOKEN"))
		seenCookie.Store(r.Header.Get("Cookie"))
		fmt.Fprint(w, `{"lane":"rust","results":[]}`)
	}))
	defer rust.Close()

	cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"rust":{"url":%q},"php":{"url":%q}},"routes":[%s,{"path":"/demo/livewire","lane":"php"},{"path":"/*","lane":"rust"}],"pins":[%s]}`,
		rust.URL, phpURL, joinRaw(counter), joinRaw(exported.Pins))), phpURL)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(cfg)
	p.logf = func(string, ...any) {}
	edge := httptest.NewServer(p)
	defer edge.Close()

	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	do := func(method, path string, hdr map[string]string, body string) (*http.Response, string) {
		req, _ := http.NewRequestWithContext(context.Background(), method, edge.URL+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp, string(out)
	}

	// 1. the page is a shell any lane can serve (PHP here, for its CSRF token); the component comes from a fragment pinned to PHP even though "/*" says rust
	resp, page := do("GET", "/demo/livewire", nil, "")
	token := regexp.MustCompile(`data-csrf="([^"]+)"`).FindStringSubmatch(page)
	if resp.StatusCode != 200 || token == nil {
		t.Fatalf("page: %d, no Livewire script\n%.600s", resp.StatusCode, page)
	}
	resp, fragment := do("GET", "/demo/livewire/counter", nil, "")
	snap := regexp.MustCompile(`wire:snapshot="([^"]+)"`).FindStringSubmatch(fragment)
	if resp.StatusCode != 200 || resp.Header.Get("X-Laneshift-Lane") != "php" || resp.Header.Get("X-Laneshift-Pinned") == "" || snap == nil {
		t.Fatalf("counter: %d lane=%s pinned=%s\n%.300s", resp.StatusCode, resp.Header.Get("X-Laneshift-Lane"), resp.Header.Get("X-Laneshift-Pinned"), fragment)
	}

	// 2. a real Livewire round trip: POST /livewire/update stays on PHP and the component state moves
	call := func(tok string, headers map[string]string) (*http.Response, string) {
		payload, _ := json.Marshal(map[string]any{"_token": tok, "components": []any{map[string]any{
			"snapshot": html.UnescapeString(snap[1]), "updates": map[string]any{}, "calls": []any{map[string]any{"path": "", "method": "increment", "params": []any{}}}}}})
		h := map[string]string{"Content-Type": "application/json", "X-Livewire": "1", "Accept": "text/html, application/xhtml+xml"}
		for k, v := range headers {
			h[k] = v
		}
		return do("POST", "/livewire/update", h, string(payload))
	}
	resp, body := call(token[1], map[string]string{"X-CSRF-TOKEN": token[1]})
	if resp.StatusCode != 200 || resp.Header.Get("X-Laneshift-Lane") != "php" || resp.Header.Get("X-Laneshift-Pinned") != "livewire" || !strings.Contains(body, `count\":1`) {
		t.Fatalf("/livewire/update: %d lane=%s\n%.500s", resp.StatusCode, resp.Header.Get("X-Laneshift-Lane"), body)
	}
	// 3. a bad CSRF token is still PHP's 419, not a lane's
	if resp, _ = call("wrong", map[string]string{"X-CSRF-TOKEN": "wrong"}); resp.StatusCode != 419 || resp.Header.Get("X-Laneshift-Lane") != "php" {
		t.Errorf("bad csrf: %d lane=%s", resp.StatusCode, resp.Header.Get("X-Laneshift-Lane"))
	}
	// 4. Livewire's JS asset is PHP too
	if resp, _ = do("GET", "/livewire/livewire.min.js", nil, ""); resp.StatusCode != 200 || resp.Header.Get("X-Laneshift-Lane") != "php" {
		t.Errorf("livewire.min.js: %d lane=%s", resp.StatusCode, resp.Header.Get("X-Laneshift-Lane"))
	}
	if n := rustHits.Load(); n != 0 {
		t.Fatalf("rust lane received %d Livewire requests", n)
	}
	// 5. the page's API call is a lane: same session cookie and the same CSRF token reach it
	resp, _ = do("GET", "/search?q=lamp", map[string]string{"X-CSRF-TOKEN": token[1]}, "")
	if resp.Header.Get("X-Laneshift-Lane") != "rust" || resp.Header.Get("X-Laneshift-Pinned") != "" || seenCSRF.Load() != token[1] ||
		!strings.Contains(fmt.Sprint(seenCookie.Load()), "session=") {
		t.Errorf("search: lane=%s csrf=%v cookie=%v", resp.Header.Get("X-Laneshift-Lane"), seenCSRF.Load(), seenCookie.Load())
	}
}

func joinRaw(m []json.RawMessage) string {
	s := make([]string, len(m))
	for i, r := range m {
		s[i] = string(r)
	}
	return strings.Join(s, ",")
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitUp(t *testing.T, url string) {
	for i := 0; i < 60; i++ {
		if r, err := http.Get(url); err == nil {
			r.Body.Close()
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("%s never came up", url)
}
