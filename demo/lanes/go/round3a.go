package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
)

// round3a serves the demos of features 24-27 under the SAME contract as the Rust and PHP lanes
// (/lane/<lane>/signed/link, crypt/encrypt, hash/make, validate, products/page, search), so one page can
// call any lane and compare. Every reply carries X-Served-By: go and `"lane":"go"` (the proxy adds
// X-Laneshift-Lane itself, which is what the pages read).
type round3a struct {
	*app
	signed *laneshift.Signed
	crypt  *laneshift.Crypt
	enc    *laneshift.Encrypter // the real APP_KEY: only for the lane_note cookie, as EncryptCookies does
	hash   *laneshift.Hash
}

func newRound3a(a *app, cfg *laneshift.Config) (*round3a, error) {
	s, err := laneshift.NewSignedFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	// The open demo endpoints never touch APP_KEY itself: an encrypt/decrypt endpoint keyed with it
	// would let anyone forge or read Laravel's encrypted cookies and sessions. PHP and Rust derive the same key.
	c, err := laneshift.NewCrypt(demoCryptKey(cfg.App.Key))
	if err != nil {
		return nil, err
	}
	e, err := laneshift.NewEncrypter(cfg.App.Key, cfg.App.PreviousKeys...)
	if err != nil {
		return nil, err
	}
	h := laneshift.NewHash()
	if v, err := strconv.Atoi(envOrDefault("BCRYPT_ROUNDS", "12")); err == nil && v >= 4 && v <= 14 {
		h.Cost = v
	}
	return &round3a{app: a, signed: s, crypt: c, enc: e, hash: h}, nil
}

func envOrDefault(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}

// demoCryptKey is HMAC-SHA256(APP_KEY, "laneshift-demo-crypt"), in APP_KEY's base64: form.
func demoCryptKey(appKey string) string {
	raw := strings.TrimPrefix(appKey, "base64:")
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && strings.HasPrefix(appKey, "base64:") {
		raw = string(b)
	}
	m := hmac.New(sha256.New, []byte(raw))
	m.Write([]byte("laneshift-demo-crypt"))
	return "base64:" + base64.StdEncoding.EncodeToString(m.Sum(nil))
}

func (r *round3a) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /lane/go/signed/link", r.private(r.signedLink))
	mux.HandleFunc("GET /lane/go/signed/download/{id}", r.signedDownload)
	mux.HandleFunc("POST /lane/go/signed/verify", r.signedVerify)
	mux.HandleFunc("POST /lane/go/crypt/encrypt", r.private(r.cryptEncrypt))
	mux.HandleFunc("POST /lane/go/crypt/decrypt", r.private(r.cryptDecrypt))
	mux.HandleFunc("POST /lane/go/crypt/cookie", r.private(r.cookieSet))
	mux.HandleFunc("GET /lane/go/crypt/cookie", r.cookieGet)
	mux.HandleFunc("POST /lane/go/hash/make", r.hashMake)
	mux.HandleFunc("POST /lane/go/hash/check", r.hashCheck)
	mux.HandleFunc("POST /lane/go/validate", r.validate)
	mux.HandleFunc("GET /lane/go/products/page", r.productsPage)
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("X-Served-By", "go")
	laneshift.WriteJSON(w, status, v)
}

func readJSON(r *http.Request, v any) bool {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(v) == nil
}

// RequestBase is scheme://host of the request as the browser sent it (proxy headers honoured).
func RequestBase(r *http.Request) string {
	u := laneshift.RequestURL(r)
	if i := strings.Index(u, "://"); i >= 0 {
		if j := strings.IndexByte(u[i+3:], '/'); j >= 0 {
			return u[:i+3+j]
		}
	}
	return u
}

// ---- 24 signed URLs ------------------------------------------------------------------------

// rawurlencode, as PHP's UrlGenerator does for the query values it signs.
func rawEnc(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)+256, 16)[1:]))
		}
	}
	return b.String()
}

func (r *round3a) signedLink(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	ttl, err := strconv.Atoi(q.Get("ttl"))
	if err != nil {
		ttl = 60
	}
	ttl = min(max(ttl, 1), 3600)
	name := q.Get("name")
	if !q.Has("name") {
		name = "report.txt"
	}
	exp := time.Now().Add(time.Duration(ttl) * time.Second)
	u := r.signed.Make(RequestBase(req)+"/lane/go/signed/download/42?name="+rawEnc(name), exp)
	reply(w, 200, map[string]any{"lane": "go", "url": u, "expires_at": exp.Unix(), "signed_by": "laneshift.Signed.Make (same HMAC as temporarySignedRoute)"})
}

func (r *round3a) signedDownload(w http.ResponseWriter, req *http.Request) {
	switch err := r.signed.VerifyRequest(req, nil); err {
	case nil:
		reply(w, 200, map[string]any{"lane": "go", "file": req.URL.Query().Get("name"), "id": req.PathValue("id"),
			"content": "Report #" + req.PathValue("id") + ", served by go after Signed.Verify passed.\n"})
	case laneshift.SignedExpired:
		reply(w, 403, map[string]any{"message": "Invalid signature"}) // Laravel's `signed` middleware: 403 for both
	default:
		reply(w, 403, map[string]any{"message": "Invalid signature"})
	}
}

func (r *round3a) signedVerify(w http.ResponseWriter, req *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	readJSON(req, &in)
	valid, reason := true, "ok"
	switch r.signed.Verify(in.URL, nil) {
	case nil:
	case laneshift.SignedExpired:
		valid, reason = false, "expired"
	default:
		valid, reason = false, "invalid signature"
	}
	reply(w, 200, map[string]any{"lane": "go", "valid": valid, "reason": reason})
}

// ---- 25 Crypt and Hash ---------------------------------------------------------------------

func (r *round3a) cryptEncrypt(w http.ResponseWriter, req *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	readJSON(req, &in)
	p, err := r.crypt.EncryptString(in.Text)
	if err != nil {
		reply(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	reply(w, 200, map[string]any{"lane": "go", "payload": p})
}

func (r *round3a) cryptDecrypt(w http.ResponseWriter, req *http.Request) {
	var in struct {
		Payload string `json:"payload"`
	}
	readJSON(req, &in)
	v, err := r.crypt.DecryptString(in.Payload)
	if err != nil {
		reply(w, 422, map[string]any{"lane": "go", "error": "The payload is invalid."})
		return
	}
	reply(w, 200, map[string]any{"lane": "go", "text": v})
}

const noteCookie = "lane_note"

// cookieSet sets lane_note exactly as Laravel's EncryptCookies would (HMAC name prefix + encrypted payload).
func (r *round3a) cookieSet(w http.ResponseWriter, req *http.Request) {
	var in struct {
		Value string `json:"value"`
	}
	readJSON(req, &in)
	p, err := r.enc.EncryptCookie(noteCookie, in.Value)
	if err != nil {
		reply(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	w.Header().Add("Set-Cookie", noteCookie+"="+rawEnc(p)+"; Max-Age=600; Path=/; HttpOnly; SameSite=Lax")
	reply(w, 200, map[string]any{"lane": "go", "set": in.Value, "cookie_value": p})
}

// cookieGet reads and validates lane_note (null when the MAC, key or cookie-name prefix do not check out).
func (r *round3a) cookieGet(w http.ResponseWriter, req *http.Request) {
	var value any
	c, err := req.Cookie(noteCookie)
	if err == nil {
		raw, _ := url.QueryUnescape(c.Value)
		if v, err := r.enc.DecryptCookie(noteCookie, raw); err == nil {
			value = v
		}
	}
	reply(w, 200, map[string]any{"lane": "go", "value": value, "raw": err == nil})
}

func (r *round3a) hashMake(w http.ResponseWriter, req *http.Request) {
	var in struct {
		Plain string `json:"plain"`
	}
	readJSON(req, &in)
	t := time.Now()
	h, err := r.hash.Make(in.Plain)
	if err != nil {
		reply(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	reply(w, 200, map[string]any{"lane": "go", "hash": h, "ms": float64(time.Since(t).Microseconds()) / 1000})
}

// affordable refuses work factors a stored hash would never have (bcrypt cost > 14, argon2 m > 64 MiB,
// t > 6, p > 4): the demo verifies a hash the browser sends, so one request must not pin a CPU.
func affordable(hashed string) bool {
	if strings.HasPrefix(hashed, "$argon2id$") {
		// same layout the library's parser reads ("", argon2id, [v=19], m=..,t=..,p=.., salt, digest): only the
		// parameter segment counts, and a repeated key is refused instead of letting one parser pick another's value.
		parts := strings.Split(hashed, "$")
		if len(parts) > 3 && strings.HasPrefix(parts[2], "v=") {
			parts = append(parts[:2:2], parts[3:]...)
		}
		if len(parts) != 5 {
			return false
		}
		seen := map[string]uint64{}
		for _, kv := range strings.Split(parts[2], ",") {
			k, v, _ := strings.Cut(kv, "=")
			n, err := strconv.ParseUint(v, 10, 32)
			if _, dup := seen[k]; dup || err != nil {
				return false
			}
			seen[k] = n
		}
		return seen["m"] <= 65536 && seen["t"] <= 6 && seen["p"] <= 4
	}
	if len(hashed) < 6 {
		return true
	}
	c, err := strconv.Atoi(hashed[4:6])
	return err != nil || c <= 14
}

func (r *round3a) hashCheck(w http.ResponseWriter, req *http.Request) {
	var in struct {
		Plain  string `json:"plain"`
		Hashed string `json:"hashed"`
	}
	readJSON(req, &in)
	if !affordable(in.Hashed) {
		reply(w, 422, map[string]any{"lane": "go", "error": "hash work factor too high for the demo (bcrypt cost <= 14, argon2 m <= 64 MiB)"})
		return
	}
	reply(w, 200, map[string]any{"lane": "go", "check": r.hash.Check(in.Plain, in.Hashed), "needs_rehash": r.hash.NeedsRehash(in.Hashed)})
}

// ---- 26 validation -------------------------------------------------------------------------

// Same rules, same order as Round3aController::RULES (PHP) and r3::RULES (Rust).
var demoRules = []laneshift.FieldRule{
	{Field: "name", Rules: "required|string|min:3|max:40"},
	{Field: "email", Rules: "required|email|unique:users,email"},
	{Field: "age", Rules: "required|integer|between:18,120"},
	{Field: "password", Rules: "required|string|min:8|confirmed"},
	{Field: "role", Rules: "required|in:buyer,seller"},
	{Field: "tos", Rules: "accepted"},
	{Field: "tags", Rules: "array|max:4"},
	{Field: "tags.*", Rules: "alpha_dash|max:10"},
}

// normalize is what TrimStrings + ConvertEmptyStringsToNull do to a Laravel request before validation.
func normalize(v any) any {
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			return s
		}
		return nil
	case []any:
		for i := range x {
			x[i] = normalize(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = normalize(x[k])
		}
	}
	return v
}

func (r *round3a) validate(w http.ResponseWriter, req *http.Request) {
	var in any
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1<<20))
	dec.UseNumber()
	if err := dec.Decode(&in); err != nil {
		in = map[string]any{}
	}
	v := laneshift.ValidatorMakeOrdered(normalize(in), demoRules)
	v.DB = &laneshift.SQLPresence{DB: r.db}
	out, errs := v.Validate()
	if errs != nil {
		w.Header().Set("X-Served-By", "go")
		errs.Write(w) // Laravel's 422 body
		return
	}
	// validated in the rules' order (a Go map would sort the keys), like PHP's array
	var b bytes.Buffer
	b.WriteString(`{"lane":"go","valid":true,"validated":{`)
	first := true
	for _, fr := range demoRules {
		val, ok := out[fr.Field]
		if !ok || strings.Contains(fr.Field, ".") {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		k, _ := json.Marshal(fr.Field)
		vv, _ := json.Marshal(val)
		b.Write(k)
		b.WriteByte(':')
		b.Write(vv)
	}
	b.WriteString("}}")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Served-By", "go")
	w.Write(b.Bytes())
}

// ---- 27 resources and pagination (search is in parity.go) -------------------------

// apiProduct is the products API row in the key order Laravel's toApi() and the Rust lane emit.
type apiProduct struct {
	ID       int64           `json:"id"`
	Name     string          `json:"name"`
	Slug     string          `json:"slug"`
	Price    string          `json:"price"`
	Stock    int64           `json:"stock"`
	Featured bool            `json:"featured"`
	Tags     json.RawMessage `json:"tags"`
	Released string          `json:"released"`
}

func (r *round3a) apiRows(req *http.Request, where string, args ...any) ([]apiProduct, error) {
	ps, err := r.app.products(req.Context(), where, args...)
	if err != nil {
		return nil, err
	}
	out := make([]apiProduct, len(ps))
	for i, p := range ps {
		out[i] = apiProduct{p.ID, p.Name, p.Slug, string(p.Price), p.Stock, p.Featured, json.RawMessage(p.Tags), p.ReleasedAt.Format("2006-01-02")}
	}
	return out, nil
}


// productsPage paginates the product table three ways (kind=length|simple|cursor) the way
// JsonResource::collection(Product::paginate()) / simplePaginate / cursorPaginate answer in Laravel.
func (r *round3a) productsPage(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	if q.Get("per_page") == "" {
		per = 5
	}
	per = min(max(per, 1), 50)
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	path := RequestBase(req) + "/lane/go/products/page"
	extra := laneshift.QueryParams(req.URL.RawQuery, "page", "cursor")
	fail := func(err error) { reply(w, 500, map[string]any{"lane": "go", "error": err.Error()}) }
	switch q.Get("kind") {
	case "simple":
		rows, err := r.apiRows(req, `ORDER BY id LIMIT ? OFFSET ?`, per+1, (page-1)*per)
		if err != nil {
			fail(err)
			return
		}
		reply(w, 200, laneshift.SimplePaginate(rows, per, page, path, extra))
	case "cursor":
		cur := laneshift.DecodeCursor(q.Get("cursor"))
		where, args := `ORDER BY id LIMIT ?`, []any{per + 1}
		if cur != nil {
			id, _ := cur.Parameter("id")
			if cur.PointsToNext {
				where, args = `WHERE id > ? ORDER BY id LIMIT ?`, []any{id, per + 1}
			} else {
				where, args = `WHERE id < ? ORDER BY id DESC LIMIT ?`, []any{id, per + 1}
			}
		}
		rows, err := r.apiRows(req, where, args...)
		if err != nil {
			fail(err)
			return
		}
		// CursorPaginate takes maps (it only needs the sort column); rebuild the rows in key order afterwards
		maps := make([]map[string]any, len(rows))
		for i, p := range rows {
			maps[i] = map[string]any{"id": p.ID}
		}
		pg := laneshift.CursorPaginate(maps, per, path, extra, cur, []string{"id"})
		byID := map[int64]apiProduct{}
		for _, p := range rows {
			byID[p.ID] = p
		}
		data := make([]apiProduct, len(pg.Data))
		for i, m := range pg.Data {
			data[i] = byID[m["id"].(int64)]
		}
		reply(w, 200, laneshift.CursorPage[apiProduct]{Data: data, Links: pg.Links, Meta: pg.Meta})
	default:
		var total int
		if err := r.db.QueryRowContext(req.Context(), `SELECT COUNT(*) FROM products`).Scan(&total); err != nil {
			fail(err)
			return
		}
		rows, err := r.apiRows(req, `ORDER BY id LIMIT ? OFFSET ?`, per, (page-1)*per)
		if err != nil {
			fail(err)
			return
		}
		reply(w, 200, laneshift.Paginate(rows, total, per, page, path, extra))
	}
}
