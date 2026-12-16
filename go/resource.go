package laneshift

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Feature 27: JsonResource wrapping and Laravel's paginator JSON, byte-compatible with what
// Illuminate\Http\Resources\Json\{JsonResource,ResourceCollection,PaginatedResourceResponse}
// produce (ARCHITECTURE §27). Field order matches Laravel's.

// Param is one extra query-string pair carried on every pagination URL (Paginator::appends).
// A slice keeps Laravel's array order.
type Param struct{ Key, Value string }

// QueryParams turns a request's raw query into []Param in request order, dropping `drop`
// (typically "page" or "cursor"): Laravel's `withQueryString()`.
func QueryParams(rawQuery string, drop ...string) []Param {
	var out []Param
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k, v = queryUnescape(k), queryUnescape(v)
		if containsStr(drop, k) {
			continue
		}
		out = append(out, Param{k, v})
	}
	return out
}

func queryUnescape(s string) string {
	if u, err := url.QueryUnescape(s); err == nil {
		return u
	}
	return s
}

// Wrapped is `{"data": ...}`, the JsonResource envelope.
type Wrapped[T any] struct {
	Data T `json:"data"`
}

// ResourceMake is JsonResource::make(item): {"data": item}.
func ResourceMake[T any](item T) Wrapped[T] { return Wrapped[T]{Data: item} }

// ResourceCollection is JsonResource::collection(items): {"data": [...]} (never null).
func ResourceCollection[T any](items []T) Wrapped[[]T] {
	if items == nil {
		items = []T{}
	}
	return Wrapped[[]T]{Data: items}
}

// Additional adds top-level keys next to data (JsonResource::additional); keys sort after data.
func (w Wrapped[T]) Additional(extra map[string]any) map[string]any {
	out := map[string]any{"data": w.Data}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// Link is one entry of meta.links (LengthAwarePaginator::linkCollection).
type Link struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Page   *int    `json:"page"`
	Active bool    `json:"active"`
}

// MarshalJSON drops `page` from the "..." gap entries, which Laravel builds without it.
func (l Link) MarshalJSON() ([]byte, error) {
	type plain Link
	if l.Label == "..." && l.URL == nil && l.Page == nil {
		return json.Marshal(struct {
			URL    *string `json:"url"`
			Label  string  `json:"label"`
			Active bool    `json:"active"`
		}{nil, l.Label, l.Active})
	}
	return json.Marshal(plain(l))
}

// PageLinks is the top-level `links` object of a paginated resource.
type PageLinks struct {
	First *string `json:"first"`
	Last  *string `json:"last"`
	Prev  *string `json:"prev"`
	Next  *string `json:"next"`
}

// LengthMeta is meta of a LengthAwarePaginator resource.
type LengthMeta struct {
	CurrentPage int    `json:"current_page"`
	From        *int   `json:"from"`
	LastPage    int    `json:"last_page"`
	Links       []Link `json:"links"`
	Path        string `json:"path"`
	PerPage     int    `json:"per_page"`
	To          *int   `json:"to"`
	Total       int    `json:"total"`
}

// LengthPage is Resource::collection(Model::paginate()) as JSON.
type LengthPage[T any] struct {
	Data  []T        `json:"data"`
	Links PageLinks  `json:"links"`
	Meta  LengthMeta `json:"meta"`
}

// SimpleMeta is meta of a simplePaginate resource.
type SimpleMeta struct {
	CurrentPage    int    `json:"current_page"`
	CurrentPageURL string `json:"current_page_url"`
	From           *int   `json:"from"`
	Path           string `json:"path"`
	PerPage        int    `json:"per_page"`
	To             *int   `json:"to"`
}

// SimplePage is Resource::collection(Model::simplePaginate()) as JSON.
type SimplePage[T any] struct {
	Data  []T        `json:"data"`
	Links PageLinks  `json:"links"`
	Meta  SimpleMeta `json:"meta"`
}

// CursorMeta is meta of a cursorPaginate resource.
type CursorMeta struct {
	Path       string  `json:"path"`
	PerPage    int     `json:"per_page"`
	NextCursor *string `json:"next_cursor"`
	PrevCursor *string `json:"prev_cursor"`
}

// CursorPage is Resource::collection(Model::cursorPaginate()) as JSON.
type CursorPage[T any] struct {
	Data  []T        `json:"data"`
	Links PageLinks  `json:"links"`
	Meta  CursorMeta `json:"meta"`
}

type pager struct {
	path  string
	query []Param
	name  string
}

func newPager(path string, query []Param, name string) pager {
	if path != "/" {
		path = strings.TrimRight(path, "/")
	}
	kept := make([]Param, 0, len(query))
	for _, q := range query {
		if q.Key != name { // appends() never carries the page/cursor key itself
			kept = append(kept, q)
		}
	}
	return pager{path, kept, name}
}

// url is AbstractPaginator::url: query pairs first (an existing key keeps its place), then the
// page/cursor pair, rawurlencoded like Arr::query.
func (p pager) url(value string) string {
	params := make([]Param, 0, len(p.query)+1)
	replaced := false
	for _, q := range p.query {
		if q.Key == p.name {
			params = append(params, Param{p.name, value})
			replaced = true
		} else {
			params = append(params, q)
		}
	}
	if !replaced {
		params = append(params, Param{p.name, value})
	}
	var b strings.Builder
	b.WriteString(p.path)
	if strings.Contains(p.path, "?") {
		b.WriteByte('&')
	} else {
		b.WriteByte('?')
	}
	for i, q := range params {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(phpRawURLEncode(q.Key))
		b.WriteByte('=')
		b.WriteString(phpRawURLEncode(q.Value))
	}
	return b.String()
}

func (p pager) page(n int) string {
	if n <= 0 {
		n = 1
	}
	return p.url(strconv.Itoa(n))
}

func sp(s string) *string { return &s }
func ip(i int) *int       { return &i }

func fromTo(count, page, perPage int) (*int, *int) {
	if count == 0 {
		return nil, nil
	}
	from := (page-1)*perPage + 1
	return ip(from), ip(from + count - 1)
}

func fixPage(page int) int {
	if page < 1 {
		return 1
	}
	return page
}

// Paginate is Model::paginate(): items is the current page's slice, total the full count.
// Mirrors `Resource::collection($paginator)`: data, links{first,last,prev,next} and
// meta{current_page,from,last_page,links,path,per_page,to,total}. perPage <= 0 is treated as 15.
func Paginate[T any](items []T, total, perPage, page int, path string, query []Param) LengthPage[T] {
	if perPage <= 0 {
		perPage = 15
	}
	page = fixPage(page)
	if items == nil {
		items = []T{}
	}
	pg := newPager(path, query, "page")
	last := (total + perPage - 1) / perPage
	if last < 1 {
		last = 1
	}
	from, to := fromTo(len(items), page, perPage)
	links := PageLinks{First: sp(pg.page(1)), Last: sp(pg.page(last))}
	if page > 1 {
		links.Prev = sp(pg.page(page - 1))
	}
	if page < last {
		links.Next = sp(pg.page(page + 1))
	}
	return LengthPage[T]{
		Data:  items,
		Links: links,
		Meta: LengthMeta{
			CurrentPage: page, From: from, LastPage: last, Links: lengthLinks(pg, page, last),
			Path: pg.path, PerPage: perPage, To: to, Total: total,
		},
	}
}

const onEachSide = 3

// lengthLinks is LengthAwarePaginator::linkCollection with UrlWindow.
func lengthLinks(pg pager, page, last int) []Link {
	var out []Link
	prev := Link{Label: "&laquo; Previous"}
	if page > 1 {
		prev.URL, prev.Page = sp(pg.page(page-1)), ip(page-1)
	}
	out = append(out, prev)
	addRange := func(a, b int) {
		for n := a; n <= b; n++ {
			out = append(out, Link{URL: sp(pg.page(n)), Label: strconv.Itoa(n), Page: ip(n), Active: n == page})
		}
	}
	dots := func() { out = append(out, Link{Label: "..."}) }
	if last < onEachSide*2+8 { // small: every page
		addRange(1, last)
	} else {
		window := onEachSide + 4
		switch {
		case last <= 1:
		case page <= window:
			addRange(1, window+onEachSide)
			dots()
			addRange(last-1, last)
		case page > last-window:
			addRange(1, 2)
			dots()
			addRange(last-(window+(onEachSide-1)), last)
		default:
			addRange(1, 2)
			dots()
			addRange(page-onEachSide, page+onEachSide)
			dots()
			addRange(last-1, last)
		}
	}
	next := Link{Label: "Next &raquo;"}
	if page < last {
		next.URL, next.Page = sp(pg.page(page+1)), ip(page+1)
	}
	return append(out, next)
}

// SimplePaginate is Model::simplePaginate(): pass up to perPage+1 rows; the extra row only
// signals that a next page exists and is dropped.
func SimplePaginate[T any](items []T, perPage, page int, path string, query []Param) SimplePage[T] {
	if perPage <= 0 {
		perPage = 15
	}
	page = fixPage(page)
	hasMore := len(items) > perPage
	if hasMore {
		items = items[:perPage]
	}
	if items == nil {
		items = []T{}
	}
	pg := newPager(path, query, "page")
	from, to := fromTo(len(items), page, perPage)
	links := PageLinks{First: sp(pg.page(1))}
	if page > 1 {
		links.Prev = sp(pg.page(page - 1))
	}
	if hasMore {
		links.Next = sp(pg.page(page + 1))
	}
	return SimplePage[T]{
		Data:  items,
		Links: links,
		Meta: SimpleMeta{
			CurrentPage: page, CurrentPageURL: pg.page(page), From: from,
			Path: pg.path, PerPage: perPage, To: to,
		},
	}
}

// Cursor is Illuminate\Pagination\Cursor: the sort-column values of a boundary row and the
// direction to read from there.
type Cursor struct {
	Params       map[string]any
	PointsToNext bool
	keys         []string
}

// Parameter is Cursor::parameter.
func (c *Cursor) Parameter(name string) (any, bool) { v, ok := c.Params[name]; return v, ok }

// Encode is Cursor::encode: url-safe base64 of JSON {"col":value,...,"_pointsToNextItems":bool}.
func (c *Cursor) Encode() string {
	var b bytes.Buffer
	b.WriteByte('{')
	keys := c.keys
	if keys == nil {
		for k := range c.Params {
			keys = append(keys, k)
		}
		sortStrings(keys)
	}
	for _, k := range keys {
		kj, _ := json.Marshal(k)
		vj, _ := marshalNoEscape(c.Params[k])
		b.Write(kj)
		b.WriteByte(':')
		b.Write(vj)
		b.WriteByte(',')
	}
	if c.PointsToNext {
		b.WriteString(`"_pointsToNextItems":true}`)
	} else {
		b.WriteString(`"_pointsToNextItems":false}`)
	}
	s := base64.StdEncoding.EncodeToString([]byte(phpEscapeJSON(b.String())))
	return strings.NewReplacer("+", "-", "/", "_", "=", "").Replace(s)
}

// phpEscapeJSON applies json_encode's default escapes ("/" and non-ASCII) to JSON text; both only occur inside strings.
func phpEscapeJSON(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == '/':
			b.WriteString(`\/`)
		case c < 0x80:
			b.WriteRune(c)
		default:
			for _, u := range utf16.Encode([]rune{c}) {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		}
	}
	return b.String()
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func marshalNoEscape(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// DecodeCursor is Cursor::fromEncoded; it returns nil for anything that is not a cursor.
func DecodeCursor(s string) *Cursor {
	raw := phpBase64(strings.NewReplacer("-", "+", "_", "/").Replace(s))
	if !json.Valid(raw) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil {
		return nil
	}
	v, ok := m["_pointsToNextItems"]
	if !ok {
		return nil
	}
	pn := phpToBool(v) // Laravel only tests its truthiness
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		pn = f != 0
	case []any:
		pn = len(x) > 0
	case map[string]any:
		pn = len(x) > 0
	}
	delete(m, "_pointsToNextItems")
	return &Cursor{Params: m, PointsToNext: pn}
}

// CursorPaginate is Model::cursorPaginate(): pass up to perPage+1 rows (maps) in reading order,
// the incoming cursor (nil on the first page) and the ordered sort columns. When the cursor
// points backwards the rows are reversed, like Laravel.
func CursorPaginate(items []map[string]any, perPage int, path string, query []Param, cursor *Cursor, params []string) CursorPage[map[string]any] {
	if perPage <= 0 {
		perPage = 15
	}
	hasMore := len(items) > perPage
	if hasMore {
		items = items[:perPage]
	}
	out := make([]map[string]any, len(items))
	copy(out, items)
	if cursor != nil && !cursor.PointsToNext {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	pg := newPager(path, query, "cursor")
	cursorFor := func(item map[string]any, next bool) *string {
		c := &Cursor{Params: map[string]any{}, PointsToNext: next, keys: params}
		for _, p := range params {
			if p == "" {
				continue
			}
			c.Params[p] = item[p]
		}
		s := c.Encode()
		return &s
	}
	var next, prev *string
	if len(out) > 0 {
		if !((cursor == nil && !hasMore) || (cursor != nil && cursor.PointsToNext && !hasMore)) {
			next = cursorFor(out[len(out)-1], true)
		}
		if !(cursor == nil || (!cursor.PointsToNext && !hasMore)) {
			prev = cursorFor(out[0], false)
		}
	}
	links := PageLinks{}
	if next != nil {
		links.Next = sp(pg.url(*next))
	}
	if prev != nil {
		links.Prev = sp(pg.url(*prev))
	}
	return CursorPage[map[string]any]{
		Data:  out,
		Links: links,
		Meta:  CursorMeta{Path: pg.path, PerPage: perPage, NextCursor: next, PrevCursor: prev},
	}
}

// WriteJSON answers with v as JSON (status 200) without HTML-escaping, like Laravel's response.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	b, err := marshalNoEscape(v)
	if err != nil {
		http.Error(w, `{"message":"Server Error"}`, 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b)
}
