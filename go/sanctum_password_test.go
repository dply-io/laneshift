package laneshift

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Sanctum's `authenticate_session` runs inside EnsureFrontendRequestsAreStateful: only for requests from a
// stateful Referer/Origin, only when the session holds a password_hash_web, and never for the web routes.
func TestSanctumPasswordCheckOnlyForStatefulRequests(t *testing.T) {
	flush(t)
	db, _ := testSQLite(t)
	for _, q := range []string{"CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT)", "INSERT INTO users VALUES (7, '$2y$new')"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	session := func(password any) string {
		cmd := map[string]any{"op": "make_session", "driver": "redis", "redis_url": testRedisURL, "cache_prefix": "shop-cache-",
			"app_key": testAppKey, "cookie": testCookie, "token": testToken, "user_id": 7, "serialization": "php"}
		if password != nil {
			cmd["password"] = password
		}
		return php(t, cmd)["cookie"].(string)
	}
	current, stale, none := session("$2y$new"), session("$2y$old"), session(nil)

	c := exported(t, "", "shop-cache-")
	c.Session.Users = &UserTable{Table: "users", ID: "id", Password: "password"}
	c.Session.SanctumStateful, c.Session.SanctumAuthenticateSession = []string{"app.test"}, true
	m, err := NewSessionManager(c, testRDB, db)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSanctum(db)
	s.Sessions, s.StatefulDomains = m, []string{"app.test", "other.test"}

	req := func(cookie, origin, bearer string) *http.Request {
		r := reqWithCookie("GET", "/api/me", cookie)
		if origin != "" {
			r.Header.Set("Referer", origin+"/page")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		return r
	}
	for name, cookie := range map[string]string{"current": current, "stale": stale, "no hash": none} {
		// web routes: PHP has no password check here
		if sess, err := m.Load(req(cookie, "", "")); err != nil || sess.UserID != "7" {
			t.Errorf("web, %s: %+v %v", name, sess, err)
		}
		// API: PHP starts no session for a request that is not stateful, so the cookie is nobody. other.test is in
		// the lane's own StatefulDomains but not in the exported list.
		for _, from := range []string{"", "https://elsewhere.test", "https://other.test"} {
			if at, err := s.Authenticate(req(cookie, from, "")); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("not stateful %q, %s: %+v %v", from, name, at, err)
			}
		}
		at, err := s.Authenticate(req(cookie, "https://app.test", "1|whatever"))
		if name == "stale" {
			if !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("stateful, stale: %+v %v", at, err)
			}
		} else if err != nil || at.TokenableID != "7" {
			t.Errorf("stateful, %s: %+v %v", name, at, err)
		}
	}
	// the api group (CookieNeedsCSRF) is where statefulApi() runs it
	api := m.Middleware(m.CookieNeedsCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "user="+FromContext(r.Context()).UserID)
	})))
	apiGet := func(cookie, origin string) (int, string) {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req(cookie, origin, ""))
		return w.Code, w.Body.String()
	}
	for _, tc := range []struct {
		cookie, origin string
		code           int
		user           string
	}{{stale, "https://app.test", 401, ""}, {stale, "", 200, "user="}, {current, "", 200, "user="}, {current, "https://elsewhere.test", 200, "user="},
		{current, "https://app.test", 200, "user=7"}, {none, "https://app.test", 200, "user=7"}} {
		if code, body := apiGet(tc.cookie, tc.origin); code != tc.code || code == 200 && body != tc.user {
			t.Errorf("api %q: %d %q, want %d %q", tc.origin, code, body, tc.code, tc.user)
		}
	}
	// the check off changes only the check: the list still decides whether the cookie counts
	m.Cfg.SanctumAuthenticateSession = false
	for _, tc := range []struct{ origin, user string }{{"", "user="}, {"https://elsewhere.test", "user="}, {"https://app.test", "user=7"}} {
		if code, body := apiGet(stale, tc.origin); code != 200 || body != tc.user {
			t.Errorf("check off, api %q: %d %q", tc.origin, code, body)
		}
	}
	if at, err := s.Authenticate(req(stale, "https://other.test", "")); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("check off, not stateful: %+v %v", at, err)
	}
	// no stateful domain, or no statefulApi() at all: PHP starts a session for nobody
	m.Cfg.SanctumStateful = []string{}
	if code, body := apiGet(current, "https://app.test"); code != 200 || body != "user=" {
		t.Errorf("empty list: %d %q", code, body)
	}
}

// Str::is over `pattern/*`, as EnsureFrontendRequestsAreStateful::fromFrontend.
func TestFromStatefulFrontend(t *testing.T) {
	list := []string{"app.test", "localhost:3000", "*.shop.test", "__SANCTUM_CURRENT_REQUEST_HOST__"}
	for header, want := range map[string]bool{
		"https://app.test": true, "http://app.test/x": true, "https://app.test:8443/": false, "https://evil.test/app.test/": false,
		"http://localhost:3000": true, "http://localhost": false, "https://a.shop.test/x": true, "https://self.test/x": true, "": false,
	} {
		r := httptest.NewRequest("GET", "http://self.test/api", nil)
		r.Header.Set("Origin", header)
		if got := fromStatefulFrontend(list, r); got != want {
			t.Errorf("%q: %v, want %v", header, got, want)
		}
	}
}
