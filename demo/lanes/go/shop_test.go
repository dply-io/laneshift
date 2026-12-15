package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	laneshift "github.com/dply-io/laneshift/go"
)

func testShop(t *testing.T) *shop {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE users (id integer primary key, email text)`,
		`CREATE TABLE products (id integer primary key, name text, slug text, description text, price text, stock integer, featured integer, tags text, released_at datetime)`,
		`INSERT INTO products VALUES (1,'Brass <Lamp>','brass-lamp','A lamp','12.50',3,0,'["home","sale"]','2026-01-05 00:00:00')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s, err := newShop(&app{db: db})
	if err != nil {
		t.Fatal(err)
	}
	s.session = func(*http.Request) *laneshift.Session { return nil }
	return s
}

func get(s *shop, path string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.routes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestCatalogRendersWithStrip(t *testing.T) {
	s := testShop(t)
	w := get(s, "/shop")
	body := w.Body.String()
	if w.Code != 200 || w.Header().Get("X-Served-By") != "go" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	for _, want := range []string{
		`<a href="/shop/brass-lamp"><strong>Brass &lt;Lamp&gt;</strong></a>`,
		`<aside class="shop-strip" data-lane="go"`,
		`This page: <span class="badge go">go</span> · <code>GET /shop</code>`,
		`<li class="chip go" aria-current="step"><span>catalog</span> <code>GET /shop</code> → <b>go</b></li>`,
		`<li class="chip rust"><span>cart</span> <code>GET /cart</code> → <b>rust</b></li>`,
		`<li class="chip php"><span>add to cart</span> <code>POST /cart/*</code> → <b>php</b></li>`,
		`href="/shop/routes"`,
		`<a class="lsh-btn logout" href="/cart">Cart</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(body, "aria-current") != 1 {
		t.Error("exactly one chip is current")
	}
	if strings.Contains(body, `action="/cart/add"`) {
		t.Error("the catalog has no write forms: adding to the cart is PHP's (CSRF)")
	}
}

func TestCatalogFilters(t *testing.T) {
	s := testShop(t)
	for path, want := range map[string]bool{"/shop?q=zzz": false, "/shop?q=%25": false, "/shop?tag=nope": false, "/shop?tag=home": true, "/shop?q=la": true} {
		if got := strings.Contains(get(s, path).Body.String(), "brass-lamp"); got != want {
			t.Errorf("%s: shows product = %v", path, got)
		}
	}
	if b := get(s, `/shop?q=it's+"x"`).Body.String(); !strings.Contains(b, `value="it&#039;s &quot;x&quot;"`) {
		t.Error("query not escaped like Blade")
	}
}
