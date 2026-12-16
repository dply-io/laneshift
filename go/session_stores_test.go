package laneshift

// The file and cookie session stores (and session.encrypt) against real Laravel.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type storeCase struct {
	m    *SessionManager
	args map[string]any
	id   string
	r    *http.Request
}

// newStoreCase lets a PHP request write a session with flash data through Laravel's own handler for driver.
func newStoreCase(t *testing.T, driver, serialization string, encrypt bool, cipher string) storeCase {
	t.Helper()
	dir := t.TempDir()
	cfg := &Config{Cipher: cipher}
	cfg.App.Key = testAppKey
	cfg.Cache.Prefix = "laneshift-cache-"
	cfg.Session = SessionConfig{Driver: driver, Cookie: testCookie, Encrypt: encrypt, Files: dir, Lifetime: 120, Path: "/", SameSite: "lax"}
	m, err := NewSessionManager(cfg, testRDB, nil)
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"op": "store_write", "driver": driver, "name": testCookie, "key": testAppKey, "cipher": cipher,
		"dir": dir, "encrypt": encrypt, "serialization": serialization, "redis_url": testRedisURL,
		"cache_prefix": "laneshift-cache-", "token": testToken, "user": 7, "flashed": true}
	out := php(t, args)
	r := httptest.NewRequest("GET", "/", nil)
	for k, v := range out["cookies"].(map[string]any) {
		r.AddCookie(&http.Cookie{Name: k, Value: v.(string)})
	}
	return storeCase{m: m, args: args, id: out["session_id"].(string), r: r}
}

func TestStoresReadAgeAndWriteLikeLaravel(t *testing.T) {
	ctx := context.Background()
	in := SessionFlash{Errors: ErrorBags{"default": {"name": {"Required."}}}, Old: map[string]any{"name": "x"}, Flash: map[string]any{"toast": "hi"}}
	for _, driver := range []string{"file", "cookie", "redis"} {
		for _, v := range []struct {
			serialization string
			encrypt       bool
			cipher        string
		}{{"php", false, "AES-256-CBC"}, {"json", false, "AES-256-CBC"}, {"php", true, "AES-256-CBC"}, {"json", true, "AES-256-GCM"}} {
			t.Run(driver+"-"+v.serialization+"-"+v.cipher+map[bool]string{true: "-encrypted"}[v.encrypt], func(t *testing.T) {
				flush(t)
				c := newStoreCase(t, driver, v.serialization, v.encrypt, v.cipher)
				s, err := c.m.Load(c.r)
				if err != nil {
					t.Fatal(err)
				}
				if s.UserID != "7" || s.CSRFToken != testToken {
					t.Fatalf("bad session %+v", s)
				}
				if v, _ := s.Get("status"); v != "saved" {
					t.Fatalf("status = %v", v)
				}

				// the lane's request: age the flash data, then flash its own for the next one
				st, err := ReadSessionState(ctx, c.m, c.r)
				if err != nil {
					t.Fatal(err)
				}
				resp := newResp(302, htmlCT, "")
				resp.PreviousURL = "http://app.test/from-lane"
				if err := st.WriteFlash(ctx, c.m, resp, in); err != nil {
					t.Fatal(err)
				}
				if err := st.Commit(ctx, c.m, resp); err != nil {
					t.Fatal(err)
				}

				set := resp.Headers.Values("Set-Cookie")
				if len(set) != map[bool]int{true: 1}[driver == "cookie"] {
					t.Fatalf("Set-Cookie: %v", set)
				}
				c.args["op"], c.args["id"] = "store_read", c.id
				if len(set) == 1 {
					c.args["set_cookie"] = set[0]
				}
				got := php(t, c.args)
				if got["token"] != testToken || got["status"] != nil || got["previous"] != "http://app.test/from-lane" {
					t.Fatalf("token/status: %v", got)
				}
				if e := got["errors"].(map[string]any)["name"].([]any); e[0] != "Required." {
					t.Fatalf("errors: %v", got["errors"])
				}
				if got["old"].(map[string]any)["name"] != "x" || got["flash"].(map[string]any)["toast"] != "hi" {
					t.Fatalf("old/flash: %v", got)
				}
				if driver == "cookie" {
					a := got["cookie"].(map[string]any)
					if a["name"] != c.id || a["path"] != "/" || a["http_only"] != true || a["secure"] != false || a["same_site"] != "lax" {
						t.Fatalf("cookie attributes: %v", a)
					}
				}
			})
		}
	}
}

func TestStoresExpiredMissingAndForgedAreGuests(t *testing.T) {
	ctx := context.Background()
	c := newStoreCase(t, "file", "php", false, "AES-256-CBC")
	path := filepath.Join(c.m.Cfg.Files, c.id)
	old := time.Now().Add(-121 * time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.Load(c.r); err != ErrNoSession {
		t.Fatalf("expired: %v", err)
	}
	os.Remove(path)
	if _, err := c.m.Load(c.r); err != ErrNoSession {
		t.Fatalf("logged out: %v", err)
	}
	if err := WriteFlash(ctx, c.m, c.id, SessionFlash{Flash: map[string]any{"a": 1}}); err == nil {
		t.Fatal("a destroyed session must not be recreated")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file came back")
	}
	if _, err := c.m.LoadByID(ctx, "../../etc/passwd"); err != ErrNoSession {
		t.Fatalf("path: %v", err)
	}
	os.RemoveAll(c.m.Cfg.Files)
	if _, err := c.m.Load(c.r); err == nil || !strings.Contains(err.Error(), "filesystem") {
		t.Fatalf("a directory the lane cannot see must be an error: %v", err)
	}

	c = newStoreCase(t, "cookie", "php", false, "AES-256-CBC")
	id, _ := c.r.Cookie(testCookie)
	r := reqWithCookie("GET", "/", id.Value)
	if _, err := c.m.Load(r); err != ErrNoSession {
		t.Fatalf("no data cookie: %v", err)
	}
	r.AddCookie(&http.Cookie{Name: c.id, Value: "garbage"})
	if _, err := c.m.Load(r); err != ErrNoSession {
		t.Fatalf("forged: %v", err)
	}
}

func TestLotterySweepsOnlyExpiredSessionFiles(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-121 * time.Minute)
	expired, live, other := filepath.Join(dir, strings.Repeat("a", 40)), filepath.Join(dir, strings.Repeat("b", 40)), filepath.Join(dir, ".gitignore")
	for _, p := range []string{expired, live, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	os.Chtimes(expired, old, old)
	os.Chtimes(other, old, old)
	m := &SessionManager{Cfg: SessionConfig{Driver: "file", Files: dir, Lottery: []int{1, 1}}}
	m.sweep()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(expired); os.IsNotExist(err) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for p, want := range map[string]bool{expired: false, live: true, other: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s exists = %v", filepath.Base(p), err == nil)
		}
	}
}
