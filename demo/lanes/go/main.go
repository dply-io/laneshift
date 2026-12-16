// Go lane of the laneshift demo shop. Serves /export/* and /lane/go/* behind the proxy.
package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	laneshift "github.com/dply-io/laneshift/go"
	"github.com/dply-io/laneshift/go/helpers"
	"laneshift-demo-go/models"
)

// Most handlers below use the helper layer (go/helpers): `c := a.h.Ctx(r)` and one-line cache / queue /
// session / flag calls. Two routes are deliberately left in RAW mode so the two styles can be read side
// by side: GET /lane/go/cache/remember and POST /lane/go/lock. Same behaviour, same Redis keys.
type app struct {
	db *sql.DB
	h  *helpers.App
	// events broadcasts through the lane's Reverb/Pusher sender (set once the media routes exist; the receipt step uses it)
	events func(ctx context.Context, channel, event string, data any) error
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Served-By", "go")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (a *app) products(ctx context.Context, where string, args ...any) ([]models.Product, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id,name,slug,description,price,stock,featured,tags,released_at FROM products `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Product
	for rows.Next() {
		var p models.Product
		var tags string
		var price any
		if err := rows.Scan(&p.ID, &p.Name, &p.Slug, &p.Description, &price, &p.Stock, &p.Featured, &tags, &p.ReleasedAt); err != nil {
			return nil, err
		}
		switch v := price.(type) {
		case string:
			p.Price = v
		case float64:
			p.Price = strconv.FormatFloat(v, 'f', 2, 64)
		case int64:
			p.Price = strconv.FormatInt(v, 10) + ".00"
		}
		p.Tags = json.RawMessage(tags)
		out = append(out, p)
	}
	return out, rows.Err()
}

func main() {
	db, err := sql.Open("sqlite", "file:"+os.Getenv("DEMO_DB")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	must(err)
	logs := &logRing{}
	// One boot from LANESHIFT_CONFIG + env replaces LoadConfig/NewRedis/NewSessionManager/NewCache/NewQueue/
	// NewRateLimiter/NewFeatures/Maintenance/NewTracingFromConfig/NewSanctum.
	h, err := helpers.Boot(
		helpers.WithLane("go"),
		helpers.WithDB(db),
		helpers.WithLogs(io.MultiWriter(os.Stdout, logs)),
		helpers.WithDownFile(downFile()),
		helpers.WithMaintenanceExcept("/lane/go/maintenance*", "/lane/go/logs", "/__laneshift/*"),
	)
	must(err)
	a := &app{db: db, h: h}

	mux := http.NewServeMux()
	laneshift.MountHealth(mux, "go")
	mux.HandleFunc("GET /lane/go/session", a.session)
	mux.HandleFunc("POST /lane/go/csrf", a.csrf)
	mux.HandleFunc("GET /lane/go/cache", a.private(a.cacheGet))
	mux.HandleFunc("POST /lane/go/cache", a.private(a.cachePut))
	mux.HandleFunc("GET /lane/go/cache/remember", a.cacheRemember) // RAW mode
	mux.HandleFunc("POST /lane/go/lock", a.lock)                   // RAW mode
	mux.HandleFunc("POST /lane/go/queue", a.queuePush)
	mux.HandleFunc("GET /lane/go/products", a.productsHandler)
	mux.HandleFunc("GET /lane/go/ping", a.ping)
	mux.HandleFunc("GET /lane/go/info", a.info)
	mux.HandleFunc("GET /lane/go/sse", a.sse)
	mux.HandleFunc("GET /lane/go/ws", a.ws)
	mux.HandleFunc("GET /export/products.csv", a.exportCSV)
	mux.HandleFunc("GET /export/products.json", a.exportJSON)
	mux.HandleFunc("GET /lane/go/export/products.csv", a.exportCSV)
	mux.HandleFunc("GET /lane/go/export/products.json", a.exportJSON)
	registerContracts(mux) // billing.invoice.* from the contracts (ARCHITECTURE §31B)

	port := os.Getenv("PORT")
	if port == "" {
		port = "7002"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	raw := h.Raw()
	r2, err := newRound2(a, logs)
	must(err)
	r2.routes(mux)
	r2.sanctumRoutes(mux)
	r3, err := newRound3(a, raw.Config, laneshift.NewResponseCacheFromConfig(raw.Redis, raw.Config), r2.demoPost, port)
	must(err)
	r3.routes(mux)
	media := newMedia(r3, port)
	media.routes(mux)
	if media.bc != nil {
		a.events = func(ctx context.Context, channel, event string, data any) error {
			return media.bc.Event(ctx, []string{channel}, event, data, "")
		}
	}
	// Queue handlers are registered once everything they use exists; "go" is this lane's queue.
	h.Queue().Handle("record_event", a.runJob)
	h.Queue().Handle("fulfil_order", a.fulfilOrder)
	h.Queue().Handle("send_receipt", a.sendReceipt) // pipeline.go: step 3 of the order pipeline
	go func() {
		if err := h.Queue().Work("go"); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("queue worker stopped: %v", err)
		}
	}()
	(&parity{r2, laneshift.NewResponseCacheFromConfig(raw.Redis, raw.Config)}).routes(mux) // parity.go: search, api/v2, rcache, info, flags
	newInertiaDemo(a).routes(mux)
	sh, err := newShop(a) // shop.go: GET /shop, the Go lane's page of the mixed-lane shop
	must(err)
	sh.routes(mux)
	a.proxyDemoRoutes(mux)
	r3a, err := newRound3a(a, raw.Config)
	must(err)
	r3a.routes(mux)
	r3a.shadowRoutes(mux)
	r3a.legacyRoutes(mux)
	mux.HandleFunc("POST /lane/go/widgets/inertia", widgetInertia) // widgets.go
	mux.HandleFunc("/demo/widgets/probe", widgetProbe)
	// Api() = request id + trace, maintenance mode, session. (Web() adds CSRF; this lane's POST routes
	// are guarded by the X-Laneshift-Demo header instead, and /lane/go/csrf checks the token itself.)
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: h.Api()(mux)}
	go func() {
		<-ctx.Done()
		srv.Close()
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		h.Close(sctx)
	}()
	log.Printf("go lane listening on %s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func (a *app) session(w http.ResponseWriter, r *http.Request) {
	c := a.h.Ctx(r)
	out := map[string]any{"lane": "go", "session_id": nil, "user_id": nil, "authenticated": c.Check(), "csrf_token": nil, "cart": map[string]any{}}
	if s := c.Session(); s != nil {
		out["session_id"], out["csrf_token"] = s.ID, c.CSRFToken()
		if id, ok := c.UserID(); ok {
			out["user_id"] = id
		}
		if cart, ok := s.Get("cart"); ok {
			if arr, ok := cart.(*laneshift.Array); ok {
				out["cart"] = arr.Map()
			} else if m, ok := cart.(map[string]any); ok {
				out["cart"] = m
			}
		}
	}
	writeJSON(w, 200, out)
}

func (a *app) csrf(w http.ResponseWriter, r *http.Request) {
	if !a.h.Ctx(r).CSRFOK() {
		writeJSON(w, 419, map[string]any{"lane": "go", "csrf": "invalid", "message": "CSRF token mismatch."})
		return
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "csrf": "valid"})
}

func (a *app) cacheGet(w http.ResponseWriter, r *http.Request) {
	key := "demo:" + orDefault(r.URL.Query().Get("key"), "greeting")
	v, ok, err := a.h.Ctx(r).Cache().Get(key)
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "key": key, "found": ok, "value": v})
}

func (a *app) cachePut(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key, Value string }
	json.NewDecoder(r.Body).Decode(&in)
	key := "demo:" + orDefault(in.Key, "greeting")
	if err := a.h.Ctx(r).Cache().Put(key, in.Value, 300); err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "key": key, "stored": true})
}

// cacheRemember is in RAW mode on purpose: the explicit laneshift API, no helpers.
// The helper version is `helpers.Remember(c.Cache(), "demo:remember", 20, func() (string, error) {...})`.
func (a *app) cacheRemember(w http.ResponseWriter, r *http.Request) {
	cache := a.h.Raw().Cache // raw: *laneshift.Cache
	computed := false
	v, err := cache.Remember(r.Context(), "demo:remember", 20*time.Second, func() (any, error) {
		computed = true
		time.Sleep(400 * time.Millisecond)
		b, _ := json.Marshal(map[string]any{"computed_by": "go", "at": time.Now().Format(time.RFC3339)})
		return string(b), nil
	})
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	var val any
	if s, ok := v.(string); ok {
		json.Unmarshal([]byte(s), &val)
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "hit": !computed, "value": val, "ttl_s": 20})
}

// lock is in RAW mode on purpose: Lock/Acquire/Release by hand, with the request context and a
// time.Duration. The helper version is one call:
// `_, ok, err := helpers.LockGet(c, "demo-lock", 10, func() (struct{}, error) { time.Sleep(...); return struct{}{}, nil })`.
func (a *app) lock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HoldMS int `json:"hold_ms"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	if in.HoldMS > 8000 {
		in.HoldMS = 8000
	}
	l := a.h.Raw().Cache.Lock("demo-lock", 10*time.Second) // raw
	ok, err := l.Acquire(r.Context())
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	if !ok {
		writeJSON(w, 200, map[string]any{"lane": "go", "acquired": false})
		return
	}
	time.Sleep(time.Duration(in.HoldMS) * time.Millisecond)
	l.Release(r.Context())
	writeJSON(w, 200, map[string]any{"lane": "go", "acquired": true, "held_ms": in.HoldMS})
}

func (a *app) queuePush(w http.ResponseWriter, r *http.Request) {
	var in struct{ Target, Note string }
	json.NewDecoder(r.Body).Decode(&in)
	switch in.Target {
	case "php", "rust", "go":
	default:
		writeJSON(w, 422, map[string]any{"lane": "go", "error": "unknown lane"})
		return
	}
	queue := in.Target
	if queue == "php" {
		queue = "default" // Laravel's own worker
	}
	data := map[string]any{"origin": "go", "kind": "ping", "note": in.Note}
	id, err := a.h.Ctx(r).Queue().Push(queue, "record_event", data).To(in.Target).Do()
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "pushed": true, "target": in.Target, "queue": queue, "job": id})
}

// runJob executes a job addressed to the go lane and records it where the queue page reads.
func (a *app) runJob(ctx context.Context, j *laneshift.Job) error {
	var p map[string]any
	if err := j.Decode(&p); err != nil {
		return err
	}
	payload, _ := json.Marshal(p)
	kind, _ := p["kind"].(string)
	origin, _ := p["origin"].(string)
	_, err := a.db.ExecContext(ctx, `INSERT INTO lane_events (origin, ran_in, kind, payload, created_at) VALUES (?,?,?,?,?)`,
		orDefault(origin, "unknown"), "go", orDefault(kind, j.Handler), string(payload), time.Now().UTC().Format("2006-01-02 15:04:05"))
	return err
}

// fulfilOrder does the same work as the PHP and Rust handlers: add the order's lines up again and mark it fulfilled.
func (a *app) fulfilOrder(ctx context.Context, j *laneshift.Job) error {
	var p struct {
		OrderID int64 `json:"order_id"`
	}
	if err := j.Decode(&p); err != nil {
		return err
	}
	now := func() float64 { return float64(time.Now().UnixMicro()) / 1000 }
	if _, err := a.db.ExecContext(ctx, `UPDATE orders SET picked_at_ms = ?, worker = ? WHERE id = ?`, now(), "go pid "+strconv.Itoa(os.Getpid()), p.OrderID); err != nil {
		return err
	}
	var items string
	var total int64
	if err := a.db.QueryRowContext(ctx, `SELECT items, total_cents FROM orders WHERE id = ?`, p.OrderID).Scan(&items, &total); err != nil {
		return err
	}
	var lines []struct{ Qty, Cents int64 }
	if err := json.Unmarshal([]byte(items), &lines); err != nil {
		return err
	}
	var sum int64
	for _, l := range lines {
		sum += l.Qty * l.Cents
	}
	result, _ := json.Marshal(map[string]any{"order_id": p.OrderID, "lines_added_up": len(lines), "total_matches": sum == total, "status": "fulfilled"})
	if _, err := a.db.ExecContext(ctx, `UPDATE orders SET finished_at_ms = ?, result = ? WHERE id = ?`, now(), string(result), p.OrderID); err != nil {
		return err
	}
	return a.runJob(ctx, j) // the lane_events row the queue page lists
}

func (a *app) productsHandler(w http.ResponseWriter, r *http.Request) {
	t := time.Now()
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n < 1 || n > 50 {
		n = 5
	}
	ps, err := a.products(r.Context(), "ORDER BY id LIMIT ?", n)
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(ps))
	for _, p := range ps {
		out = append(out, map[string]any{"id": p.ID, "name": p.Name, "slug": p.Slug, "price": p.Price, "stock": p.Stock, "featured": p.Featured, "tags": p.Tags, "released": p.ReleasedAt.Format("2006-01-02")})
	}
	writeJSON(w, 200, map[string]any{"lane": "go", "source": "generated models.Product (lanes/go/models/models.go)", "ms": float64(time.Since(t).Microseconds()) / 1000, "products": out})
}

func (a *app) exportJSON(w http.ResponseWriter, r *http.Request) {
	ps, err := a.products(r.Context(), "ORDER BY id")
	if err != nil {
		writeJSON(w, 500, map[string]any{"lane": "go", "error": err.Error()})
		return
	}
	w.Header().Set("Content-Disposition", `inline; filename="products.json"`)
	writeJSON(w, 200, map[string]any{"lane": "go", "count": len(ps), "products": ps})
}

func (a *app) exportCSV(w http.ResponseWriter, r *http.Request) {
	ps, err := a.products(r.Context(), "ORDER BY id")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="products.csv"`)
	w.Header().Set("X-Served-By", "go")
	c := csv.NewWriter(w)
	c.Write([]string{"id", "name", "slug", "price", "stock", "featured", "tags", "released"})
	for _, p := range ps {
		c.Write([]string{strconv.FormatInt(p.ID, 10), p.Name, p.Slug, p.Price, strconv.FormatInt(p.Stock, 10), strconv.FormatBool(p.Featured), joinTags(p.Tags), p.ReleasedAt.Format("2006-01-02")})
	}
	c.Flush()
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// joinTags turns the JSON tag list into "a|b" for a CSV cell.
func joinTags(raw json.RawMessage) string {
	var t []string
	if json.Unmarshal(raw, &t) != nil {
		return ""
	}
	return strings.Join(t, "|")
}
