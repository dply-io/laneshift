package helpers_test

// Regression tests for the helper middleware at the trust boundary.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laneshift "github.com/dply-io/laneshift/go"
)

// Api() does not check CSRF, so a session cookie alone logs nobody in on an unsafe method (Rust `web_api`).
func TestApiGroupCookieNeedsCsrf(t *testing.T) {
	flush(t)
	files := t.TempDir()
	t.Setenv("LANESHIFT_SESSION_FILES", files)
	app := boot(t, nil)
	app.Raw().Sessions.Cfg.Driver, app.Raw().Sessions.Cfg.Files = "file", files

	id := strings.Repeat("a", 40)
	data := &laneshift.Array{}
	data.Set("_token", csrfToken)
	data.Set("login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d", 7)
	body, err := laneshift.PHPSerialize(data)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(files, id), body, 0o600))
	v, err := app.Raw().Sessions.Enc.EncryptCookie(cookie, id)
	must(t, err)

	h := app.Api()(app.Auth()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, _ := app.Ctx(r).UserID()
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "user %d %s", uid, b)
	})))
	do := func(method, form string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/email", strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "https://other.example.test")
		for i := 0; i < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		r.AddCookie(&http.Cookie{Name: cookie, Value: url.QueryEscape(v)})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("POST", "email=other@example.test"); w.Code != 401 {
		t.Fatal("POST without a token:", w.Code, w.Body.String())
	}
	if w := do("GET", ""); w.Code != 200 {
		t.Fatal("GET:", w.Code)
	}
	if w := do("POST", "a=1", "X-CSRF-TOKEN", csrfToken); w.Body.String() != "user 7 a=1" {
		t.Fatal("header token:", w.Code, w.Body.String())
	}
	if w := do("POST", "_token="+csrfToken); w.Body.String() != "user 7 _token="+csrfToken {
		t.Fatal("body token, body still readable:", w.Code, w.Body.String())
	}
	if w := do("POST", "a=1"); w.Code != 401 {
		t.Fatal("the refusal must not have changed the stored session, nor the success:", w.Code)
	}
}

// Behind a proxy that is not on loopback (laneshift:compose) LANESHIFT_TRUSTED_PROXIES keeps guests apart.
func TestTrustedProxiesSeparateGuests(t *testing.T) {
	flush(t)
	for _, trusted := range []string{"172.16.0.0/12, 127.0.0.1", "*"} {
		t.Run(trusted, func(t *testing.T) { guestsKeptApart(t, trusted) })
	}
	t.Setenv("LANESHIFT_TRUSTED_PROXIES", "not-an-address")
	if _, err := laneshift.LoadConfig(writeConfig(t)); err == nil {
		t.Fatal("a bad LANESHIFT_TRUSTED_PROXIES must fail the boot")
	}
}

func guestsKeptApart(t *testing.T, trusted string) {
	flush(t)
	t.Setenv("LANESHIFT_TRUSTED_PROXIES", trusted)
	t.Cleanup(func() { must(t, laneshift.SetTrustedProxies("127.0.0.0/8", "::1/128")) })
	app := boot(t, nil)
	h := app.Web()(app.Throttle("login-api", 3)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	do := func(visitor string) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "172.18.0.5:40000" // the proxy container
		r.Header.Set("X-Forwarded-For", visitor)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 3; i++ {
		do("198.51.100.1")
	}
	code := do("203.0.113.50")
	t.Log("second visitor:", code)
	if code != 200 {
		t.Fatal("visitors share a bucket:", code)
	}
}

// The helper boot hands its database to the session manager, so a deleted user is refused by Auth().
func TestHelpersRefuseDeletedUser(t *testing.T) {
	flush(t)
	files := t.TempDir()
	t.Setenv("LANESHIFT_SESSION_FILES", files)
	db := openSQLite(t, filepath.Join(t.TempDir(), "u.sqlite"))
	_, err := db.Exec(`CREATE TABLE users (id integer primary key)`)
	must(t, err)
	app := boot(t, db)
	s := app.Raw().Sessions
	s.Cfg.Driver, s.Cfg.Files = "file", files
	s.Cfg.Users = &laneshift.UserTable{Table: "users", ID: "id", Password: "password"}

	id := strings.Repeat("b", 40)
	data := &laneshift.Array{}
	data.Set("login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d", 7)
	body, err := laneshift.PHPSerialize(data)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(files, id), body, 0o600))
	v, err := s.Enc.EncryptCookie(cookie, id)
	must(t, err)
	code := func() int {
		r := httptest.NewRequest("GET", "/me", nil)
		r.AddCookie(&http.Cookie{Name: cookie, Value: url.QueryEscape(v)})
		w := httptest.NewRecorder()
		app.Web()(app.Auth()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))).ServeHTTP(w, r)
		return w.Code
	}
	if c := code(); c != 401 {
		t.Fatal("deleted user:", c)
	}
	_, err = db.Exec(`INSERT INTO users VALUES (7)`)
	must(t, err)
	if c := code(); c != 200 {
		t.Fatal("existing user:", c)
	}
}
