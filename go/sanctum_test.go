package laneshift

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sanctumDB creates the real Sanctum + users schema through Laravel's schema builder
// (the first PHP call does it) and opens the same sqlite file from Go.
func sanctumDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sanctum.sqlite")
	// Bootstraps the schema as a side effect.
	php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": "0|nothing"})
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db, path
}

func issue(t *testing.T, path string, extra map[string]any) string {
	t.Helper()
	cmd := map[string]any{"op": "sanctum_issue", "sqlite": path, "name": "cli"}
	for k, v := range extra {
		cmd[k] = v
	}
	return php(t, cmd)["token"].(string)
}

func bearer(tok string) *http.Request {
	r := httptest.NewRequest("GET", "/api/me", nil)
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	return r
}

func TestSanctumAuthenticatesTokenIssuedByLaravel(t *testing.T) {
	db, path := sanctumDB(t)
	tok := issue(t, path, map[string]any{"abilities": []string{"read", "export:csv"}})
	s := sanctumFor(db)

	at, err := s.Authenticate(bearer(tok))
	if err != nil {
		t.Fatal(err)
	}
	if at.Name != "cli" || at.TokenableID != "1" || !strings.HasSuffix(at.TokenableType, "SanctumUser") {
		t.Fatalf("token %+v", at)
	}
	if !at.Can("read") || !at.Can("export:csv") || at.Can("write") || at.Can("*") || !at.Cant("write") {
		t.Fatalf("abilities %v", at.Abilities)
	}
	// last_used_at was written the way Sanctum writes it: real Laravel reads it back.
	got := php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": tok, "check": []string{"read", "nope"}})
	if got["found"] != true || got["last_used_at"] == nil {
		t.Fatalf("laravel view after go auth: %v", got)
	}
	if lu, _ := time.Parse("2006-01-02 15:04:05", got["last_used_at"].(string)); time.Since(lu) > time.Minute {
		t.Fatalf("last_used_at stale: %v", got["last_used_at"])
	}
}

func TestSanctumWildcardAbilityIsDefault(t *testing.T) {
	db, path := sanctumDB(t)
	tok := issue(t, path, nil) // createToken default ['*']
	at, err := sanctumFor(db).Authenticate(bearer(tok))
	if err != nil || !at.Can("anything") {
		t.Fatalf("%+v %v", at, err)
	}
}

func TestSanctumTokenIssuedByGoIsAcceptedByLaravel(t *testing.T) {
	db, path := sanctumDB(t)
	s := NewSanctum(db)
	plain, created, err := s.CreateToken(context.Background(), `App\Models\User`, "1", "from-go", []string{"read"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Format: <id>|<40 random><8 hex crc32b>
	parts := strings.SplitN(plain, "|", 2)
	if len(parts) != 2 || len(parts[1]) != 48 {
		t.Fatalf("token shape %q", plain)
	}
	got := php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": plain, "check": []string{"read", "write"}})
	if got["found"] != true || got["name"] != "from-go" || got["tokenable_type"] != `App\Models\User` {
		t.Fatalf("laravel: %v", got)
	}
	can := got["can"].([]any)
	if can[0] != true || can[1] != false {
		t.Fatalf("can %v", can)
	}
	if got["id"].(float64) != float64(created.ID) {
		t.Fatalf("id %v vs %d", got["id"], created.ID)
	}
	// and Go accepts its own token, bare-hash lookup included
	if _, err := s.Authenticate(bearer(plain)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bearer(parts[1])); err != nil {
		t.Fatalf("token without id: %v", err)
	}
	// Revoked tokens stop working in Laravel too.
	if err := s.Revoke(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bearer(plain)); err != ErrUnauthenticated {
		t.Fatalf("revoked token: %v", err)
	}
	if php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": plain})["found"] != false {
		t.Fatal("laravel still finds a revoked token")
	}
}

func TestSanctumRejects(t *testing.T) {
	db, path := sanctumDB(t)
	good := issue(t, path, nil)
	expired := issue(t, path, map[string]any{"expires_in": -60})
	future := issue(t, path, map[string]any{"expires_in": 3600})
	s := sanctumFor(db)
	id, plain, _ := strings.Cut(good, "|")

	cases := map[string]struct {
		req *http.Request
		ok  bool
	}{
		"none":              {bearer(""), false},
		"garbage":           {bearer("garbage"), false},
		"wrong secret":      {bearer(id + "|" + plain[:len(plain)-1] + "x"), false},
		"other id":          {bearer("999|" + plain), false},
		"swapped id":        {bearer("2|" + plain), false},
		"non-digit id":      {bearer("abc|" + plain), false},
		"empty secret":      {bearer(id + "|"), false},
		"comma in header":   {bearer(good + ",x"), true}, // Laravel cuts at the comma
		"expired expiresAt": {bearer(expired), false},
		"future expiresAt":  {bearer(future), true},
		"good":              {bearer(good), true},
	}
	for name, c := range cases {
		_, err := s.Authenticate(c.req)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v want ok=%v", name, err, c.ok)
		}
	}
	// Basic auth is not a bearer token.
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Basic "+good)
	if _, err := s.Authenticate(r); err == nil {
		t.Error("basic scheme accepted")
	}
}

func TestSanctumExpirationConfig(t *testing.T) {
	db, path := sanctumDB(t)
	tok := issue(t, path, nil)
	s := sanctumFor(db)
	s.Expiration = 60 * time.Minute
	if _, err := s.Authenticate(bearer(tok)); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now().Add(61 * time.Minute) } // created_at is older than sanctum.expiration
	if _, err := s.Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("aged-out token accepted: %v", err)
	}
	// TokenableType acts as Sanctum's provider check.
	s2 := sanctumFor(db)
	s2.TokenableType = `App\Models\Admin`
	if _, err := s2.Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("wrong tokenable type accepted: %v", err)
	}
}

func TestSanctumMiddleware(t *testing.T) {
	db, path := sanctumDB(t)
	reader := issue(t, path, map[string]any{"abilities": []string{"read"}})
	s := sanctumFor(db)
	h := s.Middleware("read")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tk := TokenFromContext(r.Context())
		w.Write([]byte(tk.TokenableID))
	}))
	do := func(tok string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, bearer(tok))
		return rec
	}
	if rec := do(""); rec.Code != 401 || !strings.Contains(rec.Body.String(), "Unauthenticated.") || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("guest: %d %s", rec.Code, rec.Body)
	}
	if rec := do(reader); rec.Code != 200 || rec.Body.String() != "1" {
		t.Fatalf("reader: %d %s", rec.Code, rec.Body)
	}
	w := s.Middleware("write")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	w.ServeHTTP(rec, bearer(reader))
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "Invalid ability provided.") {
		t.Fatalf("ability: %d %s", rec.Code, rec.Body)
	}
}

// A logged-in Laravel session is accepted like Sanctum's stateful guard: from a stateful frontend only,
// and with CSRF proof on unsafe methods.
func TestSanctumSessionFallback(t *testing.T) {
	flush(t)
	db, _ := sanctumDB(t)
	out := makeSession(t, "redis", "", "php", 42)
	s := NewSanctum(db)
	s.Sessions = sessionManager(t, "redis", "")
	req := func(method, origin string, csrf bool) *http.Request {
		r := reqWithCookie(method, "/api/me", out["cookie"].(string))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if csrf {
			r.Header.Set("X-CSRF-TOKEN", testToken)
		}
		return r
	}
	// Off until stateful domains are configured, even for a valid session cookie.
	if _, err := s.Authenticate(req("GET", "https://spa.example.com", false)); err != ErrUnauthenticated {
		t.Fatalf("fallback active without StatefulDomains: %v", err)
	}
	s.StatefulDomains = []string{"spa.example.com", "localhost:3000", "*.trusted.test"}
	at, err := s.Authenticate(req("GET", "https://spa.example.com", false))
	if err != nil || !at.Transient || at.TokenableID != "42" || !at.Can("whatever") {
		t.Fatalf("%+v %v", at, err)
	}
	if _, err := s.Authenticate(req("GET", "http://localhost:3000", false)); err != nil {
		t.Fatalf("host:port pattern: %v", err)
	}
	if _, err := s.Authenticate(req("GET", "https://a.trusted.test", false)); err != nil {
		t.Fatalf("wildcard pattern: %v", err)
	}
	// Foreign or missing origin: the session cookie is ignored.
	for _, o := range []string{"https://evil.example.net", "https://spa.example.com.evil.net", ""} {
		if _, err := s.Authenticate(req("GET", o, false)); err != ErrUnauthenticated {
			t.Fatalf("origin %q accepted: %v", o, err)
		}
	}
	// Unsafe method needs CSRF proof.
	if _, err := s.Authenticate(req("POST", "https://spa.example.com", false)); err != ErrUnauthenticated {
		t.Fatalf("POST without CSRF accepted: %v", err)
	}
	if _, err := s.Authenticate(req("POST", "https://spa.example.com", true)); err != nil {
		t.Fatalf("POST with CSRF: %v", err)
	}
	// Naming the default model keeps the fallback on.
	s.TokenableType = `App\Models\User`
	if _, err := s.Authenticate(req("GET", "https://spa.example.com", false)); err != nil {
		t.Fatalf("session refused for the default model: %v", err)
	}
	// Provider check: a token-model restriction refuses sessions unless the guard's model matches.
	s.TokenableType = `App\Models\Admin`
	if _, err := s.Authenticate(req("GET", "https://spa.example.com", false)); err != ErrUnauthenticated {
		t.Fatalf("session accepted despite TokenableType: %v", err)
	}
	s.SessionTokenableType = `App\Models\Admin`
	if _, err := s.Authenticate(req("GET", "https://spa.example.com", false)); err != nil {
		t.Fatalf("matching provider refused: %v", err)
	}
	// Guests stay guests.
	if _, err := s.Authenticate(bearer("")); err != ErrUnauthenticated {
		t.Fatalf("guest accepted: %v", err)
	}
}

// Set by the Rust crate's tests: a token minted by Rust::create_token must be accepted here.
func TestSanctumAcceptsRustMintedToken(t *testing.T) {
	path, tok := os.Getenv("LANESHIFT_RUST_TOKEN_DB"), os.Getenv("LANESHIFT_RUST_TOKEN")
	if path == "" || tok == "" {
		t.Skip("run from the Rust crate's sanctum test")
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := NewSanctum(db)
	s.TokenableType = `Fixture\User`
	at, err := s.Authenticate(bearer(tok))
	if err != nil || at.Name != "from-rust" || !at.Can("read") || at.Can("write") {
		t.Fatalf("%+v %v", at, err)
	}
}

// sanctumFor accepts the fixture's model.
func sanctumFor(db *sql.DB) *Sanctum {
	s := NewSanctum(db)
	s.TokenableType = "SanctumUser"
	return s
}

func TestSanctumNeedsUserModelAndLiveRow(t *testing.T) {
	db, path := sanctumDB(t)
	tok := issue(t, path, nil)
	if _, err := NewSanctum(db).Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("default accepted another model's token: %v", err)
	}
	s := sanctumFor(db)
	for _, q := range []string{"ALTER TABLE users ADD COLUMN deleted_at datetime", "UPDATE users SET deleted_at = '2020-01-01 00:00:00'"} {
		if _, err := s.Authenticate(bearer(tok)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("soft-deleted user accepted: %v", err)
	}
	if _, err := db.Exec("DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("deleted user accepted: %v", err)
	}
}

func TestSanctumReadsExpiryInAppTimezone(t *testing.T) {
	db, path := sanctumDB(t)
	tok := issue(t, path, nil)
	tokyo := time.FixedZone("JST", 9*3600)
	// an hour ago on a Tokyo wall clock, which is in the future if read as UTC
	if _, err := db.Exec("UPDATE personal_access_tokens SET expires_at = ?", time.Now().In(tokyo).Add(-time.Hour).Format("2006-01-02 15:04:05")); err != nil {
		t.Fatal(err)
	}
	s := sanctumFor(db)
	s.Location = tokyo
	if _, err := s.Authenticate(bearer(tok)); err != ErrUnauthenticated {
		t.Fatalf("expired token accepted: %v", err)
	}
}
