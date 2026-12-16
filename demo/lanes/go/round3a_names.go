package main

// The two Go-only names the docs widgets still call (/signed/make, /resources); the demo pages use the names every lane shares.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

func (r *round3a) legacyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /lane/go/signed/make", r.private(r.signedMake))
	mux.Handle("GET /lane/go/signed/dl/{id}", r.signed.Middleware()(http.HandlerFunc(r.signedDl)))
	mux.HandleFunc("GET /lane/go/resources", r.resources)
}

func (r *round3a) signedMake(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	id := q.Get("id")
	if id == "" {
		id = "7"
	}
	base := RequestBase(req)
	raw := base + "/lane/go/signed/dl/" + url.PathEscape(id)
	var expires time.Time
	if ttl, _ := strconv.Atoi(q.Get("ttl")); ttl != 0 {
		expires = time.Now().Add(time.Duration(ttl) * time.Second)
	}
	out := map[string]any{"lane": "go", "target": "go", "url": r.signed.Make(raw, expires), "temporary": !expires.IsZero()}
	if !expires.IsZero() {
		out["expires"] = expires.Unix()
	}
	reply(w, 200, out)
}

func (r *round3a) signedDl(w http.ResponseWriter, req *http.Request) {
	reply(w, 200, map[string]any{"lane": "go", "ok": true, "id": req.PathValue("id"), "message": "signature valid"})
}

func (r *round3a) countProducts(ctx context.Context) (int, error) {
	var n int
	return n, r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM products`).Scan(&n)
}

type productRow struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Slug  string `json:"slug"`
	Price string `json:"price"`
	Stock int64  `json:"stock"`
}

func (r *round3a) rows(ctx context.Context, where string, args ...any) ([]productRow, error) {
	ps, err := r.app.products(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]productRow, len(ps))
	for i, p := range ps {
		out[i] = productRow{p.ID, p.Name, p.Slug, string(p.Price), p.Stock}
	}
	return out, nil
}

// resources paginates the product table three ways (kind=length|simple|cursor) the way
// Resource::collection(Product::paginate()) / simplePaginate / cursorPaginate answer in Laravel.
func (r *round3a) resources(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	perPage, _ := strconv.Atoi(q.Get("per_page"))
	if perPage < 1 || perPage > 50 {
		perPage = 5
	}
	page, _ := strconv.Atoi(q.Get("page"))
	path := RequestBase(req) + "/lane/go/resources"
	ctx := req.Context()
	fail := func(err error) { reply(w, 500, map[string]any{"lane": "go", "error": err.Error()}) }
	kind := q.Get("kind")
	extra := laneshift.QueryParams(req.URL.RawQuery, "page", "cursor")
	switch kind {
	case "simple":
		page = max(page, 1)
		rows, err := r.rows(ctx, `ORDER BY id LIMIT ? OFFSET ?`, perPage+1, (page-1)*perPage)
		if err != nil {
			fail(err)
			return
		}
		reply(w, 200, withLane(laneshift.SimplePaginate(rows, perPage, page, path, extra)))
	case "cursor":
		cur := laneshift.DecodeCursor(q.Get("cursor"))
		where, args := `ORDER BY id LIMIT ?`, []any{perPage + 1}
		if cur != nil {
			id, _ := cur.Parameter("id")
			if cur.PointsToNext {
				where, args = `WHERE id > ? ORDER BY id LIMIT ?`, []any{fmt.Sprint(id), perPage + 1}
			} else {
				where, args = `WHERE id < ? ORDER BY id DESC LIMIT ?`, []any{fmt.Sprint(id), perPage + 1}
			}
		}
		rs, err := r.rows(ctx, where, args...)
		if err != nil {
			fail(err)
			return
		}
		maps := make([]map[string]any, len(rs))
		for i, p := range rs {
			maps[i] = map[string]any{"id": p.ID, "name": p.Name, "slug": p.Slug, "price": p.Price, "stock": p.Stock}
		}
		reply(w, 200, withLane(laneshift.CursorPaginate(maps, perPage, path, extra, cur, []string{"id"})))
	default:
		page = max(page, 1)
		total, err := r.countProducts(ctx)
		if err != nil {
			fail(err)
			return
		}
		rows, err := r.rows(ctx, `ORDER BY id LIMIT ? OFFSET ?`, perPage, (page-1)*perPage)
		if err != nil {
			fail(err)
			return
		}
		reply(w, 200, withLane(laneshift.Paginate(rows, total, perPage, page, path, extra)))
	}
}

// withLane adds "lane":"go" after the Laravel-shaped keys (it sorts last, so the standard keys keep their order).
func withLane(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return append(b[:len(b)-1], []byte(`,"lane":"go"}`)...)
}
