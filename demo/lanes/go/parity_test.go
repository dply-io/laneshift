package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func testApp(t *testing.T) *app {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE products (id integer primary key, name text, slug text, description text, price text, stock integer, featured integer, tags text, released_at datetime)`,
		`INSERT INTO products VALUES (1,'Brass <Lamp>','brass-lamp','A lamp','12.50',3,0,'["home","sale"]','2026-01-05 00:00:00')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return &app{db: db}
}

func TestOnlyLocalOrSignedInTakesTheSiteDown(t *testing.T) {
	for _, c := range []struct {
		env    string
		signed bool
		want   int
	}{{"production", false, 403}, {"", false, 403}, {"local", false, 200}, {"production", true, 200}} {
		t.Setenv("APP_ENV", c.env)
		w := httptest.NewRecorder()
		localOrSignedIn(func(*http.Request) bool { return c.signed }, func(http.ResponseWriter, *http.Request) {})(w, httptest.NewRequest("POST", "/lane/go/maintenance/down", nil))
		if w.Code != c.want {
			t.Errorf("env=%q signed=%v: got %d, want %d", c.env, c.signed, w.Code, c.want)
		}
	}
}

func TestPrivateEndpointsNeedASignInOutsideALocalStack(t *testing.T) {
	for _, c := range []struct {
		env    string
		signed bool
		want   int
	}{{"production", false, 403}, {"", false, 403}, {"local", false, 200}, {"production", true, 200}} {
		t.Setenv("APP_ENV", c.env)
		w := httptest.NewRecorder()
		privateUnless(func(*http.Request) bool { return c.signed }, func(http.ResponseWriter, *http.Request) {})(w, httptest.NewRequest("POST", "/lane/go/crypt/decrypt", nil))
		if w.Code != c.want || (c.want == 403) != strings.Contains(w.Body.String(), `"sign_in_required":true`) {
			t.Errorf("env=%q signed=%v: got %d %s", c.env, c.signed, w.Code, w.Body)
		}
	}
}

func TestSearchShapeAndLikeEscape(t *testing.T) {
	a := testApp(t)
	for _, c := range []struct {
		q    string
		want int
	}{{"lamp", 1}, {"", 1}, {"nope", 0}, {"%25", 0}, {"a_p", 0}} {
		w := httptest.NewRecorder()
		a.search(w, httptest.NewRequest("GET", "/lane/go/search?q="+c.q, nil))
		var b struct {
			Lane  string           `json:"lane"`
			Count int              `json:"count"`
			Rows  []map[string]any `json:"results"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil || w.Code != 200 || b.Lane != "go" || b.Count != c.want || len(b.Rows) != c.want {
			t.Fatalf("q=%q: %d %s", c.q, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	a.apiProducts(w, httptest.NewRequest("GET", "/api/v2/products?q=lamp", nil))
	var b map[string]any
	json.Unmarshal(w.Body.Bytes(), &b)
	if _, has := b["lane"]; has || b["count"] != float64(1) {
		t.Fatalf("shadow shape: %s", w.Body)
	}
}
