package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPinsWinOverCatchAllAndExplicitRules(t *testing.T) {
	who := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, name) }
	}
	rust, php := lane("rust", who("rust")), lane("php", who("php"))
	defer rust.Close()
	defer php.Close()
	// "/*" -> rust stands in for a non-php fallback; "/livewire*" is a wrong explicit rule the pin must still beat.
	srv, _ := newProxyServer(t, `{"path":"/livewire-extra*","lane":"rust"},{"path":"/counter/data","lane":"rust"},{"path":"/*","lane":"rust"}`,
		map[string]string{"rust": rust.URL, "php": php.URL},
		`,"pins":[{"path":"/counter","methods":["GET","HEAD"],"reason":"livewire"},{"path":"/posts/*/edit","methods":["GET"]}]`, nil)

	post := func(path string) (*http.Response, string) {
		resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	for _, p := range []string{"/livewire/update", "/livewire-8f3a1c/update", "/livewire/upload-file", "/livewire/preview-file/abc.png"} {
		resp, body := post(p)
		if body != "php" || resp.Header.Get("X-Laneshift-Lane") != "php" || resp.Header.Get("X-Laneshift-Pinned") != "livewire" {
			t.Errorf("POST %s -> %q lane=%q pinned=%q", p, body, resp.Header.Get("X-Laneshift-Lane"), resp.Header.Get("X-Laneshift-Pinned"))
		}
	}
	for _, p := range []string{"/livewire/livewire.js", "/livewire/livewire.min.js", "/livewire-8f3a1c/livewire.min.js.map", "/livewire-8f3a1c/livewire.csp.min.js.map",
		"/livewire-8f3a1c/js/App.Counter.js", "/livewire-8f3a1c/css/App.Counter.css", "/livewire-8f3a1c/css/App.Counter.global.css", "/counter", "/posts/7/edit"} {
		resp, body := get(t, srv.URL+p)
		if body != "php" || resp.Header.Get("X-Laneshift-Pinned") != "livewire" {
			t.Errorf("GET %s -> %q pinned=%q", p, body, resp.Header.Get("X-Laneshift-Pinned"))
		}
	}
	// not pinned: other livewire-looking paths, pin methods, normal routes keep their lane
	for p, want := range map[string]string{"/livewire-extra/foo": "rust", "/counter/data": "rust", "/whatever": "rust", "/livewire/other": "rust"} {
		resp, body := get(t, srv.URL+p)
		if body != want || resp.Header.Get("X-Laneshift-Pinned") != "" {
			t.Errorf("GET %s -> %q (pinned %q), want %s", p, body, resp.Header.Get("X-Laneshift-Pinned"), want)
		}
	}
	if _, body := post("/counter"); body != "rust" { // pin is GET/HEAD only
		t.Errorf("POST /counter -> %q, want rust (method not pinned)", body)
	}
}

func TestBuiltinPinsSurviveNoExportAndBadExport(t *testing.T) {
	for _, extra := range []string{``, `,"pins":null`, `,"pins":[]`} {
		c, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://r:1"}},"routes":[{"path":"/*","lane":"rust"}]`+extra+`}`), "http://p:1")
		if err != nil {
			t.Fatalf("%s: %v", extra, err)
		}
		if rt, _ := c.MatchPinned("POST", "/livewire/update"); rt.Lane != "php" || rt.Pinned == "" {
			t.Errorf("%q: /livewire/update -> %+v", extra, rt)
		}
	}
}

func TestPinKeepsRateLimitOfHiddenRule(t *testing.T) {
	c, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://r:1"}},"routes":[{"path":"/livewire/*","lane":"rust","rate_limit":{"max":3,"window":10}}]}`), "http://p:1")
	if err != nil {
		t.Fatal(err)
	}
	rt, ok := c.MatchPinned("POST", "/livewire/update")
	if !ok || rt.Lane != "php" || rt.Pinned == "" || rt.Limit == nil || rt.Limit.Max != 3 {
		t.Errorf("got %+v", rt)
	}
}

// The literal-prefix and front-controller shortcuts must answer exactly what the regexps would.
func TestPinShortcutsAgreeWithRegexp(t *testing.T) {
	globs := []string{"/livewire*/update", "/LiveWire*/preview-file/*", "/sign-in", "/kasse/*", "/café/*", "/a", "*/x"}
	paths := []string{"", "/", "/a", "/A", "/livewire/update", "/LIVEWIRE-9/update", "/livewir", "/livewire-x/preview-file/1",
		"/ſign-in", "/Kasse/1", "/CAFÉ/1", "/index.php", "/INDEX.PHP/x", "/index.phpx", "/index.ph", "/q/x"}
	for _, path := range paths {
		for _, g := range globs {
			p := Pin{re: pinRegexp(g), lit: literalPrefix(g)}
			if got, want := p.matches(path), p.re.MatchString(path); got != want {
				t.Errorf("glob %q path %q: matches=%v regexp=%v", g, path, got, want)
			}
		}
		if got, want := stripFrontController(path), frontController.ReplaceAllString(path, "/"); got != want {
			t.Errorf("stripFrontController(%q) = %q, want %q", path, got, want)
		}
	}
}
