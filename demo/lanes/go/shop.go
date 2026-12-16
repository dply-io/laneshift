// The Go lane's one page of the mixed-lane shop: GET /shop, the catalog. The path -> lane table is
// demo/config/shop-flow.json, the same file the proxy routes and the PHP and Rust strips are built from.
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
	"laneshift-demo-go/models"
)

//go:embed templates/*.html
var tplFS embed.FS

// flowStep is one row of shop-flow.json.
type flowStep struct {
	ID, Chip, Rule, Lane string
	Methods              []string
}

// Label is "GET /shop", "POST /cart/*", "GET|POST /checkout".
func (s flowStep) Label() string { return strings.Join(s.Methods, "|") + " " + s.Rule }

func loadFlow() ([]flowStep, error) {
	_, here, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../config/shop-flow.json"))
	if err != nil {
		return nil, err
	}
	var all []flowStep
	return all, json.Unmarshal(b, &all)
}

type productView struct {
	models.Product
	TagList []string
}

type pageData struct {
	Title, CSRF, Email, CartLabel string
	Now                           flowStep
	Chips                         []flowStep
	Tag, Q                        string
	Page, Last                    int
	PrevHref, NextHref            string
	Products                      []productView
}

type shop struct {
	*app
	flow    []flowStep
	catalog *template.Template
	session func(*http.Request) *laneshift.Session // nil when the visitor has no session yet
}

// canon builds the query string like the PHP Lane::query: fixed order tag, q, page; empty values and page 1 dropped,
// PHP urlencode (space = +, ~ = %7E).
func canon(tag, q string, page int) string {
	var out []string
	enc := func(v string) string { return strings.ReplaceAll(url.QueryEscape(v), "~", "%7E") }
	if tag != "" {
		out = append(out, "tag="+enc(tag))
	}
	if q != "" {
		out = append(out, "q="+enc(q))
	}
	if page > 1 {
		out = append(out, "page="+strconv.Itoa(page))
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + strings.Join(out, "&")
}

func newShop(a *app) (*shop, error) {
	flow, err := loadFlow()
	if err != nil {
		return nil, err
	}
	layout, err := sharedLayout()
	if err != nil {
		return nil, err
	}
	t, err := template.New("layout").Funcs(template.FuncMap{"canon": canon}).Parse(layout)
	if err != nil {
		return nil, err
	}
	if t, err = t.ParseFS(tplFS, "templates/shop_index.html"); err != nil {
		return nil, err
	}
	return &shop{app: a, flow: flow, catalog: t,
		session: func(r *http.Request) *laneshift.Session { return a.h.Ctx(r).Session() }}, nil
}

// sharedLayout is layout.html with the one shared header (site/public/shared/header.html) put where <!--lsh--> is.
// ponytail: read from the source tree at startup; embed a copy if this lane is ever shipped without the repo.
func sharedLayout() (string, error) {
	_, here, _, _ := runtime.Caller(0)
	header, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../../site/public/shared/header.html"))
	if err != nil {
		return "", err
	}
	layout, err := tplFS.ReadFile("templates/layout.html")
	if err != nil {
		return "", err
	}
	head, rest, _ := strings.Cut(string(header), "<!--acct-->")
	_, tail, _ := strings.Cut(rest, "<!--/acct-->")
	return strings.Replace(string(layout), "<!--lsh-->", head+`{{template "account" .}}`+tail, 1), nil
}

// entities makes html/template's escapes byte-identical to Blade's e(): " -> &quot;, ' -> &#039;, and + is not escaped.
var entities = strings.NewReplacer("&#34;", "&quot;", "&#39;", "&#039;", "&#43;", "+")

func (s *shop) routes(mux *http.ServeMux) { mux.HandleFunc("GET /shop", s.index) }

const perPage = 12

func likeEscape(v string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v)
}

func view(p models.Product) productView {
	var tags []string
	_ = json.Unmarshal(p.Tags, &tags)
	if f, err := strconv.ParseFloat(string(p.Price), 64); err == nil {
		p.Price = models.Decimal2(strconv.FormatFloat(f, 'f', 2, 64)) // "12.50", always two decimals
	}
	return productView{Product: p, TagList: tags}
}

func (s *shop) index(w http.ResponseWriter, req *http.Request) {
	start := time.Now()
	tag, q := req.URL.Query().Get("tag"), req.URL.Query().Get("q")
	var conds []string
	var args []any
	if tag != "" {
		// Laravel: where tags like '%"<tag>"%' (LIKE wildcards in the tag are not escaped there either)
		conds, args = append(conds, "tags LIKE ?"), append(args, `%"`+tag+`"%`)
	}
	if q != "" {
		like := "%" + likeEscape(q) + "%"
		conds, args = append(conds, `(name LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\')`), append(args, like, like)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ") + " "
	}
	var total int
	if err := s.db.QueryRowContext(req.Context(), `SELECT COUNT(*) FROM products `+where, args...).Scan(&total); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	page, _ := strconv.Atoi(req.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	last := max(1, (total+perPage-1)/perPage)
	ps, err := s.products(req.Context(), where+"ORDER BY name LIMIT ? OFFSET ?", append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d := &pageData{Title: "Shop", Tag: tag, Q: q, Page: page, Last: last,
		PrevHref: "/shop" + canon(tag, q, page-1), NextHref: "/shop" + canon(tag, q, page+1)}
	for _, p := range ps {
		d.Products = append(d.Products, view(p))
	}
	s.fill(req, d, "catalog")

	var buf bytes.Buffer
	if err := s.catalog.ExecuteTemplate(&buf, "layout", d); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=UTF-8")
	h.Set("X-Served-By", "go")
	h.Set("Cache-Control", "no-store")
	h.Set("Server-Timing", fmt.Sprintf("render;dur=%.2f", float64(time.Since(start).Microseconds())/1000))
	io.WriteString(w, entities.Replace(buf.String()))
}

// fill adds what the layout needs from the shared Laravel session: CSRF token, the logged-in user, the cart count.
func (s *shop) fill(req *http.Request, d *pageData, id string) {
	for _, st := range s.flow {
		if st.ID == id {
			d.Now = st
		}
		if st.Chip != "" {
			d.Chips = append(d.Chips, st)
		}
	}
	var n int64
	if sess := s.session(req); sess != nil {
		d.CSRF = sess.CSRFToken
		if id, ok := sess.UserIDInt(); ok {
			var email string
			if s.db.QueryRowContext(req.Context(), `SELECT email FROM users WHERE id = ?`, id).Scan(&email) == nil {
				d.Email = email
			}
		}
		for _, l := range cartOf(sess) {
			n += l.qty
		}
	}
	d.CartLabel = "Cart"
	if n > 0 {
		d.CartLabel += fmt.Sprintf(" (%d)", n)
	}
}

type cartEntry struct{ id, qty int64 }

// cartOf decodes the session cart; PHP serializes {id: qty} as a list when ids are sequential, so keys may be ints or strings.
func cartOf(s *laneshift.Session) []cartEntry {
	c, ok := s.Get("cart")
	if !ok {
		return nil
	}
	arr, ok := c.(*laneshift.Array)
	if !ok {
		return nil
	}
	var out []cartEntry
	for i, k := range arr.Keys {
		id, _ := toInt(k)
		q, _ := toInt(arr.Values[i])
		out = append(out, cartEntry{id, q})
	}
	return out
}

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	}
	return 0, false
}
