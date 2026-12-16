package laneshift

import (
	"errors"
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
	c.Session.SanctumAuthenticateSession = []string{"app.test"}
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
		at, err := s.Authenticate(req(cookie, "https://app.test", "1|whatever"))
		if name == "stale" {
			if !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("stateful, stale: %+v %v", at, err)
			}
		} else if err != nil || at.TokenableID != "7" {
			t.Errorf("stateful, %s: %+v %v", name, at, err)
		}
	}
	// accepted for the cookie, but not in the list Sanctum's check was exported with
	if at, err := s.Authenticate(req(stale, "https://other.test", "")); err != nil || at.TokenableID != "7" {
		t.Errorf("not stateful for the check: %+v %v", at, err)
	}
	// the api group (CookieNeedsCSRF) is where statefulApi() runs it: 401, even on a route without auth
	api := m.Middleware(m.CookieNeedsCSRF(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	for _, tc := range []struct {
		cookie, origin string
		want           int
	}{{stale, "https://app.test", 401}, {stale, "", 200}, {current, "https://app.test", 200}, {none, "https://app.test", 200}} {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req(tc.cookie, tc.origin, ""))
		if w.Code != tc.want {
			t.Errorf("api %q: %d, want %d", tc.origin, w.Code, tc.want)
		}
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
