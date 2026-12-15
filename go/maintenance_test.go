package laneshift

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("passed")) })

func downPayload(over map[string]any) map[string]any {
	p := map[string]any{"except": []string{"healthz", "api/ping*"}, "redirect": nil, "retry": 60, "refresh": nil, "secret": "letmein", "status": 503, "template": nil}
	for k, v := range over {
		p[k] = v
	}
	return p
}

// Writes the down file with Laravel's FileBasedMaintenanceMode and returns its path.
func laravelDown(t *testing.T, payload map[string]any) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "down")
	php(t, map[string]any{"op": "maint_down", "driver": "file", "file": f, "payload": payload})
	return f
}

func TestMaintenanceBypassCookieMatchesLaravel(t *testing.T) {
	// PHP-minted cookie validates in Go; Go-minted cookie validates in PHP.
	pc := php(t, map[string]any{"op": "maint_cookie", "secret": "s3cret"})
	if !ValidBypassCookie(pc["value"].(string), "s3cret", time.Now()) {
		t.Fatal("go rejects laravel's cookie")
	}
	if ValidBypassCookie(pc["value"].(string), "other", time.Now()) {
		t.Fatal("wrong secret accepted")
	}
	if ValidBypassCookie(pc["value"].(string), "s3cret", time.Now().Add(13*time.Hour)) {
		t.Fatal("expired cookie accepted")
	}
	c := BypassCookie("s3cret", time.Now(), "/")
	if v := php(t, map[string]any{"op": "maint_cookie", "secret": "s3cret", "validate": c.Value}); v["valid"] != true {
		t.Fatalf("laravel rejects go's cookie: %v", v)
	}
	if v := php(t, map[string]any{"op": "maint_cookie", "secret": "nope", "validate": c.Value}); v["valid"] != false {
		t.Fatal("laravel accepted wrong secret")
	}
	if d := int(c.Expires.Sub(time.Now()).Hours()); d != 11 && d != 12 || !c.HttpOnly || c.MaxAge != 43200 {
		t.Fatalf("cookie attrs %+v", c)
	}
	for _, bad := range []string{"", "!!!", "e30=", "bm90LWpzb24="} {
		if ValidBypassCookie(bad, "s3cret", time.Now()) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// Go's middleware and Laravel's real PreventRequestsDuringMaintenance agree request by request.
func TestMaintenanceMiddlewareAgreesWithLaravel(t *testing.T) {
	file := laravelDown(t, downPayload(map[string]any{"refresh": 15}))
	m := &Maintenance{File: file}
	h := m.Middleware(okHandler)
	goCookie := BypassCookie("letmein", time.Now(), "/").Value

	cases := []struct {
		name, uri, cookie string
		json              bool
	}{
		{"down", "/x", "", false},
		{"down json", "/x", "", true},
		{"secret", "/letmein", "", false},
		{"cookie from go", "/x", goCookie, false},
		{"bad cookie", "/x", "garbage", false},
		{"root", "/", "", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.uri, nil)
		if c.cookie != "" {
			req.AddCookie(&http.Cookie{Name: MaintenanceCookie, Value: c.cookie})
		}
		if c.json {
			req.Header.Set("Accept", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		p := php(t, map[string]any{"op": "maint_middleware", "base": t.TempDir(), "file": file, "uri": c.uri, "cookie": c.cookie, "json": c.json})
		if float64(rec.Code) != p["status"].(float64) {
			t.Errorf("%s: go %d laravel %v", c.name, rec.Code, p["status"])
			continue
		}
		hdr, _ := p["headers"].(map[string]any)
		for _, h := range []string{"Retry-After", "Refresh"} {
			if p["status"].(float64) == 503 && rec.Header().Get(h) == "" && hdr[h] != nil {
				t.Errorf("%s: missing %s (laravel sent %v)", c.name, h, hdr[h])
			}
		}
		if (len(p["cookies"].([]any)) > 0) != (len(rec.Result().Cookies()) > 0) {
			t.Errorf("%s: cookie set go=%v laravel=%v", c.name, rec.Result().Cookies(), p["cookies"])
		}
		if rec.Code == 200 && rec.Body.String() != "passed" {
			t.Errorf("%s: body %q", c.name, rec.Body)
		}
	}
	// And the cookie Go gets from visiting the secret is accepted by the real middleware.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/letmein", nil))
	set := rec.Result().Cookies()
	if rec.Code != 302 || len(set) != 1 || set[0].Name != MaintenanceCookie || rec.Header().Get("Location") != "/" {
		t.Fatalf("secret visit: %d %v", rec.Code, rec.Header())
	}
	p := php(t, map[string]any{"op": "maint_middleware", "base": t.TempDir(), "file": file, "uri": "/x", "cookie": set[0].Value})
	if p["status"].(float64) != 200 {
		t.Fatalf("laravel rejects the cookie go issued: %v", p)
	}
}

func TestMaintenanceHeadersExceptRedirectTemplate(t *testing.T) {
	file := laravelDown(t, downPayload(map[string]any{"refresh": 15, "status": 500}))
	h := (&Maintenance{File: file, Except: []string{"/status/*"}}).Middleware(okHandler)
	do := func(uri string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", uri, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if r := do("/x", nil); r.Code != 500 || r.Header().Get("Retry-After") != "60" || r.Header().Get("Refresh") != "15" {
		t.Fatalf("down: %d %v", r.Code, r.Header())
	}
	for _, u := range []string{"/healthz", "/api/ping", "/api/ping/deep", "/status/a/b"} {
		if r := do(u, nil); r.Code != 200 {
			t.Errorf("%s should be excluded, got %d", u, r.Code)
		}
	}
	if r := do("/api", nil); r.Code == 200 {
		t.Error("/api must not match api/ping*")
	}
	if r := do("/x", map[string]string{"Accept": "application/json"}); r.Code != 500 || !strings.Contains(r.Body.String(), "Service Unavailable") || r.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("json: %d %s", r.Code, r.Body)
	}

	// redirect + template, as written by the real driver
	f2 := laravelDown(t, downPayload(map[string]any{"redirect": "/maintenance", "template": "<h1>Back soon</h1>", "secret": nil}))
	h2 := (&Maintenance{File: f2}).Middleware(okHandler)
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 302 || rec.Header().Get("Location") != "/maintenance" {
		t.Fatalf("redirect: %d %v", rec.Code, rec.Header())
	}
	rec = httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest("GET", "/maintenance", nil))
	if rec.Code != 503 || rec.Body.String() != "<h1>Back soon</h1>" {
		t.Fatalf("template: %d %q", rec.Code, rec.Body)
	}
}

func TestMaintenanceLifecycleAndCacheDriver(t *testing.T) {
	flush(t)
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "down")
	m := &Maintenance{File: file, Cache: NewCache(testRDB, rlPrefix)}
	if down, _ := m.Active(ctx); down {
		t.Fatal("down at start")
	}
	// up: passes
	rec := httptest.NewRecorder()
	m.Middleware(okHandler).ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	// cache driver, written by Laravel's CacheBasedMaintenanceMode
	php(t, rlCmd(map[string]any{"op": "maint_down", "driver": "cache", "payload": downPayload(map[string]any{"status": 503})}))
	d, down, err := m.Data(ctx)
	if err != nil || !down || d.Secret != "letmein" || d.Retry != "60" || d.Status != 503 || len(d.Except) != 2 || d.Except[1] != "api/ping*" {
		t.Fatalf("cache data %+v down=%v err=%v", d, down, err)
	}
	rec = httptest.NewRecorder()
	m.Middleware(okHandler).ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 503 {
		t.Fatalf("cache-driven down: %d", rec.Code)
	}
	testRDB.Del(ctx, rlPrefix+DefaultMaintenanceCacheKey) // php artisan up
	if down, _ := m.Active(ctx); down {
		t.Fatal("still down after up")
	}
	// corrupt file fails closed
	os.WriteFile(file, []byte("{not json"), 0o644)
	rec = httptest.NewRecorder()
	m.Middleware(okHandler).ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 503 {
		t.Fatalf("corrupt file must fail closed, got %d", rec.Code)
	}
}

// Exclusions cannot be reached through dot-segments, encoded slashes, the query string or the Host header.
func TestMaintenanceExclusionsCannotBeSmuggled(t *testing.T) {
	file := laravelDown(t, downPayload(nil))
	h := (&Maintenance{File: file, Except: []string{"*/health*"}}).Middleware(okHandler)
	code := func(target, host string) int {
		req := httptest.NewRequest("GET", target, nil)
		if host != "" {
			req.Host = host
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code("/api/ping/../../admin", "") != 503 {
		t.Error("dot-segments reached an excluded prefix")
	}
	if code("/api/ping/..%2f..%2fadmin", "") != 503 || code("/api%2Fping", "") != 503 {
		t.Error("encoded slashes qualified for exclusion")
	}
	if code("/admin?next=/healthz", "") != 503 || code("/admin?x=http://a/healthz", "") != 503 {
		t.Error("query string qualified for exclusion")
	}
	if code("/admin", "evil.test/healthz") != 503 {
		t.Error("Host header qualified for exclusion")
	}
	if code("/healthz", "") != 200 || code("/api/ping", "") != 200 {
		t.Error("legitimate exclusions broke")
	}
	if code("/x/../healthz", "") != 200 {
		t.Error("canonical form of an excluded path should be excluded")
	}
}

// Rust (maintenance.rs ALWAYS) is the reference: /__laneshift/health passes while down, with no Except entry.
func TestMaintenanceHealthAlwaysPasses(t *testing.T) {
	m := &Maintenance{File: laravelDown(t, downPayload(nil))}
	h := m.Middleware(okHandler)
	for path, want := range map[string]int{"/__laneshift/health": 200, "/__laneshift/health/": 200, "/x/../__laneshift/health": 200, "/__laneshift%2Fhealth": 503, "/__laneshift/other": 503, "/search": 503} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d want %d", path, rec.Code, want)
		}
	}
}
