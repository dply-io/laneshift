package laneshift

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func csrfPost(body string, hdr ...string) *http.Request {
	r := httptest.NewRequest("POST", "/x", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	return r
}

// PreventRequestForgery: `input('_token') ?: header('X-CSRF-TOKEN')`, so a wrong body token beats a right header.
func TestVerifyCSRFBodyTokenComesFirst(t *testing.T) {
	s := &Session{CSRFToken: "tok"}
	json := csrfPost(`{"_token":"no"}`, "X-CSRF-TOKEN", "tok")
	json.Header.Set("Content-Type", "application/json")
	query := csrfPost("a=1", "X-CSRF-TOKEN", "tok")
	query.URL.RawQuery = "_token=no"
	for name, r := range map[string]*http.Request{"form": csrfPost("_token=no", "X-CSRF-TOKEN", "tok"), "json": json, "query": query} {
		if VerifyCSRF(nil, r, s) {
			t.Errorf("%s: wrong _token with a right header passed", name)
		}
	}
	// the body wins over the query, and an empty or "0" value falls back to the header, as PHP's ?: does
	both := csrfPost("_token=tok")
	both.URL.RawQuery = "_token=no"
	for name, r := range map[string]*http.Request{"body over query": both, "empty": csrfPost("_token=", "X-CSRF-TOKEN", "tok"), "zero": csrfPost("_token=0", "X-CSRF-TOKEN", "tok")} {
		if !VerifyCSRF(nil, r, s) {
			t.Errorf("%s: refused", name)
		}
	}
}

// Laravel 13 PreventRequestForgery::hasValidOrigin, only when the export says the app runs it.
func TestVerifyCSRFOriginCheck(t *testing.T) {
	s := &Session{CSRFToken: "tok"}
	req := func(site string, token bool) *http.Request {
		r := csrfPost("a=1")
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		if token {
			r.Header.Set("X-CSRF-TOKEN", "tok")
		}
		return r
	}
	for _, c := range []struct {
		cfg   *OriginCheck
		site  string
		token bool
		want  bool
	}{
		{nil, "same-origin", false, false}, // Laravel 12, or an export that predates this
		{&OriginCheck{}, "same-origin", false, true},
		{&OriginCheck{}, "same-site", false, false},
		{&OriginCheck{}, "cross-site", false, false},
		{&OriginCheck{}, "Same-Origin", false, false},
		{&OriginCheck{}, "", false, false},
		{&OriginCheck{}, "cross-site", true, true},
		{&OriginCheck{AllowSameSite: true}, "same-site", false, true},
		{&OriginCheck{OriginOnly: true}, "cross-site", true, false},
		{&OriginCheck{OriginOnly: true}, "", true, false},
		{&OriginCheck{OriginOnly: true}, "same-origin", false, true},
	} {
		m := &SessionManager{Cfg: SessionConfig{OriginCheck: c.cfg}}
		if got := m.VerifyCSRF(req(c.site, c.token), s); got != c.want {
			t.Errorf("%+v site=%q token=%v: %v", c.cfg, c.site, c.token, got)
		}
	}
}

// Request::bearerToken(): strripos, then cut at the first comma.
func TestBearerTokenLikeLaravel(t *testing.T) {
	for in, want := range map[string]string{
		"Bearer 1|abc": "1|abc", "bearer 1|abc": "1|abc", "BEARER 1|abc": "1|abc",
		"Bearer 1|abc, Basic x": "1|abc", "Bearer 1|abc,": "1|abc", "Token x": "",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", in)
		if got := BearerToken(r); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

// An expires_at that cannot be read must not mean "never expires".
func TestSanctumUnreadableExpiryIsExpired(t *testing.T) {
	db, _ := testSQLite(t)
	for _, q := range []string{
		`CREATE TABLE users (id integer primary key)`, `INSERT INTO users VALUES (1)`,
		`CREATE TABLE personal_access_tokens (id integer primary key, tokenable_type text, tokenable_id integer, name text, token text, abilities text, last_used_at text, expires_at text, created_at text, updated_at text)`,
		`INSERT INTO personal_access_tokens VALUES (1, 'App\Models\User', 1, 'ok', '` + sha256Hex("a") + `', '["*"]', NULL, NULL, '2026-01-01 00:00:00', NULL)`,
		`INSERT INTO personal_access_tokens VALUES (2, 'App\Models\User', 1, 'odd', '` + sha256Hex("b") + `', '["*"]', NULL, '01/02/2020 soon', '2026-01-01 00:00:00', NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := NewSanctum(db)
	if _, err := s.Authenticate(bearer("1|a")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bearer("2|b")); err != ErrUnauthenticated {
		t.Fatal("unreadable expiry accepted:", err)
	}
}

// Laravel's guard looks the user up: a deleted (or soft-deleted) user's session is a guest.
func TestSessionOfDeletedUserIsGuest(t *testing.T) {
	db, _ := testSQLite(t)
	for _, q := range []string{`CREATE TABLE users (id integer primary key, deleted_at text)`, `INSERT INTO users VALUES (1, NULL), (2, '2026-01-01 00:00:00')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	m := sessionManager(t, "file", "")
	m.Cfg.Files, m.DB = t.TempDir(), db
	m.Cfg.Users = &UserTable{Table: "users", ID: "id", Password: "password", DeletedAt: "deleted_at"}
	for user, want := range map[int]string{1: "1", 2: "", 3: ""} {
		data := &Array{}
		data.Set("login_web_"+sessionGuardHash, user)
		body, err := PHPSerialize(data)
		if err != nil {
			t.Fatal(err)
		}
		id := strings.Repeat(string(rune('a'+user)), 40)
		if err := os.WriteFile(filepath.Join(m.Cfg.Files, id), body, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := m.LoadByID(context.Background(), id)
		if err != nil || s.UserID != want {
			t.Errorf("user %d: got %q %v", user, s.UserID, err)
		}
	}
}
