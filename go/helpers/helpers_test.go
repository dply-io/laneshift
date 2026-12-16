package helpers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
	"github.com/dply-io/laneshift/go/helpers"
)

var bg = context.Background()

type user struct {
	ID   int      `json:"id"`
	Name string   `json:"name"`
	Tags []string `json:"tags"`
}

func TestBootReadsEverythingFromEnv(t *testing.T) {
	app := boot(t, nil)
	if app.Lane() != "go" || app.Cache().Prefix() != prefix || app.Raw().Config.Session.Cookie != cookie {
		t.Fatalf("lane=%q prefix=%q cookie=%q", app.Lane(), app.Cache().Prefix(), app.Raw().Config.Session.Cookie)
	}
	if app.Raw().Sanctum != nil || app.Raw().DB != nil {
		t.Fatal("no DB_URL: no DB, no Sanctum")
	}
}

func TestCacheTypedRoundTrip(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	c := app.Cache()
	must(t, c.Put("n", 41, 60))
	must(t, c.Put("s", "hello", 60))
	must(t, c.Put("f", 1.5, 60))
	must(t, c.Put("b", true, 60))
	must(t, c.Put("u", user{7, "Ann", []string{"a", "b"}}, 60))
	must(t, c.Put("m", map[string]int{"x": 1}, 60))

	if v, ok, _ := helpers.Get[int](c, "n"); !ok || v != 41 {
		t.Fatalf("int %v %v", v, ok)
	}
	if v, ok, _ := helpers.Get[int64](c, "n"); !ok || v != 41 {
		t.Fatalf("int64 %v", v)
	}
	if v, ok, _ := helpers.Get[string](c, "s"); !ok || v != "hello" {
		t.Fatalf("string %v", v)
	}
	if v, ok, _ := helpers.Get[float64](c, "f"); !ok || v != 1.5 {
		t.Fatalf("float %v", v)
	}
	if v, ok, _ := helpers.Get[bool](c, "b"); !ok || !v {
		t.Fatalf("bool %v", v)
	}
	if v, ok, err := helpers.Get[user](c, "u"); err != nil || !ok || v.Name != "Ann" || len(v.Tags) != 2 {
		t.Fatalf("struct %+v %v %v", v, ok, err)
	}
	if v, ok, _ := helpers.Get[map[string]int](c, "m"); !ok || v["x"] != 1 {
		t.Fatalf("map %v", v)
	}
	if _, ok, err := helpers.Get[int](c, "missing"); ok || err != nil {
		t.Fatal("miss must be ok=false")
	}
	if v, _ := helpers.GetOr(c, "missing", 9); v != 9 {
		t.Fatal("default")
	}
	// wrong type is an error, not a silent zero
	if _, _, err := helpers.Get[user](c, "n"); err == nil {
		t.Fatal("int read as struct must fail")
	}
	// ttl is seconds
	if ttl := rdb.TTL(bg, prefix+"n").Val(); ttl <= 0 || ttl > 60*time.Second {
		t.Fatalf("ttl %v", ttl)
	}
	if ok, _ := c.Forget("n"); !ok {
		t.Fatal("forget")
	}
	if has, _ := c.Has("n"); has {
		t.Fatal("still there")
	}
}

func TestCacheRememberComputesOnce(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	var calls int32
	fn := func() (user, error) { atomic.AddInt32(&calls, 1); return user{1, "Bo", nil}, nil }
	for i := 0; i < 3; i++ {
		u, err := helpers.Remember(app.Cache(), "who", 30, fn)
		if err != nil || u.Name != "Bo" {
			t.Fatal(u, err)
		}
	}
	if calls != 1 {
		t.Fatalf("computed %d times", calls)
	}
	n, _ := helpers.RememberForever(app.Cache(), "forever", func() (int, error) { return 5, nil })
	if n != 5 || rdb.TTL(bg, prefix+"forever").Val() != -1 {
		t.Fatal("forever must not expire")
	}
	if v, ok, _ := helpers.Pull[int](app.Cache(), "forever"); !ok || v != 5 {
		t.Fatal("pull")
	}
	if has, _ := app.Cache().Has("forever"); has {
		t.Fatal("pull must delete")
	}
}

func TestCacheSharedWithRealLaravel(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	// Go (helpers) writes, real Illuminate reads.
	must(t, app.Cache().Put("from-go-int", 7, 60))
	must(t, app.Cache().Put("from-go-str", "héllo", 60))
	must(t, app.Cache().Put("from-go-struct", user{3, "Cy", []string{"t"}}, 60))
	if got := php(t, map[string]any{"op": "cache_get", "key": "from-go-int"})["value"]; got != "7" { // Laravel hands numeric cache values back as strings
		t.Fatalf("php read %v", got)
	}
	if got := php(t, map[string]any{"op": "cache_get", "key": "from-go-str"})["value"]; got != "héllo" {
		t.Fatalf("php read %v", got)
	}
	raw := php(t, map[string]any{"op": "cache_get", "key": "from-go-struct"})["value"].(string)
	var u user
	if err := json.Unmarshal([]byte(raw), &u); err != nil || u.Name != "Cy" {
		t.Fatalf("php sees %q", raw)
	}
	// PHP writes, helpers read typed.
	php(t, map[string]any{"op": "cache_put", "key": "from-php", "value": "ciao", "ttl": 60})
	php(t, map[string]any{"op": "cache_put", "key": "from-php-n", "value": 12, "ttl": 60})
	if v, ok, _ := helpers.Get[string](app.Cache(), "from-php"); !ok || v != "ciao" {
		t.Fatalf("go read %q", v)
	}
	if v, ok, _ := helpers.Get[int](app.Cache(), "from-php-n"); !ok || v != 12 {
		t.Fatalf("go read %v", v)
	}
}

func TestLockGetReleasesAndBlocks(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	ran := false
	v, ok, err := helpers.LockGet(app, "job", 10, func() (int, error) {
		ran = true
		// While we hold it, a second try-lock must fail, and so must PHP.
		if l, _ := helpers.TryLock(app, "job", 10); l != nil {
			t.Error("lock taken twice")
		}
		if php(t, map[string]any{"op": "lock_try", "name": "job"})["acquired"] != false {
			t.Error("PHP took a lock Go holds")
		}
		return 7, nil
	})
	if !ok || err != nil || !ran || v != 7 {
		t.Fatal(v, ok, err, ran)
	}
	if rdb.Exists(bg, prefix+"job").Val() != 0 {
		t.Fatal("closure form must release")
	}
	// A failing closure still releases, and the error comes back.
	_, ok, err = helpers.LockGet(app, "job", 10, func() (int, error) { return 0, context.Canceled })
	if !ok || err != context.Canceled || rdb.Exists(bg, prefix+"job").Val() != 0 {
		t.Fatal("release on error", ok, err)
	}
	// A panicking closure releases too.
	func() {
		defer func() { recover() }()
		helpers.LockGet(app, "job", 10, func() (int, error) { panic("boom") })
	}()
	if rdb.Exists(bg, prefix+"job").Val() != 0 {
		t.Fatal("release on panic")
	}
	// Busy: fn is not run.
	l, _ := helpers.TryLock(app, "busy", 10)
	if l == nil {
		t.Fatal("try lock")
	}
	ran = false
	if _, ok, _ := helpers.LockGet(app, "busy", 10, func() (int, error) { ran = true; return 0, nil }); ok || ran {
		t.Fatal("must not run while held")
	}
	// Block waits for release.
	go func() { time.Sleep(300 * time.Millisecond); l.Release(bg) }()
	start := time.Now()
	_, ok, _ = helpers.LockBlock(app, "busy", 10, 3, func() (int, error) { ran = true; return 0, nil })
	if !ok || !ran || time.Since(start) < 250*time.Millisecond {
		t.Fatal("block", ok, ran, time.Since(start))
	}
	// Block gives up.
	l2, _ := helpers.TryLock(app, "held", 10)
	defer l2.Release(bg)
	_, ok, _ = helpers.LockBlock(app, "held", 10, 0, func() (int, error) { t.Error("ran"); return 0, nil })
	if ok {
		t.Fatal("block must time out")
	}
	// A request Ctx is a Locker too and keeps the request's lifetime.
	c := app.Ctx(httptest.NewRequest("GET", "/", nil))
	if _, ok, _ := helpers.LockGet(c, "viactx", 10, func() (int, error) { return 0, nil }); !ok {
		t.Fatal("ctx locker")
	}
}

func TestSessionAuthCSRFAndWeb(t *testing.T) {
	flush(t)
	app := boot(t, nil, helpers.WithMaintenanceExcept("/*"))
	out := php(t, map[string]any{"op": "make_session", "driver": "redis", "cookie": cookie, "token": csrfToken,
		"user_id": 42, "serialization": "php"})

	mux := http.NewServeMux()
	mux.HandleFunc("/me", func(w http.ResponseWriter, r *http.Request) {
		c := app.Ctx(r)
		id, ok := c.UserID()
		json.NewEncoder(w).Encode(map[string]any{"check": c.Check(), "id": id, "idok": ok, "csrf": c.CSRFToken(), "rid": c.RequestID()})
		c.Log().Info("seen", "who", c.UserIDStr())
	})
	mux.HandleFunc("POST /post", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("posted")) })
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hook")) })
	h := app.Web(helpers.Except("/hook"))(mux)

	do := func(method, path string, mod func(*http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		if mod != nil {
			mod(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	login := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookie, Value: out["cookie"].(string)}) }

	w := do("GET", "/me", login)
	var me map[string]any
	json.Unmarshal(w.Body.Bytes(), &me)
	if me["check"] != true || me["id"] != float64(42) || me["csrf"] != csrfToken {
		t.Fatalf("me %v", me)
	}
	if me["rid"] == "" || w.Header().Get("X-Laneshift-Request-Id") != me["rid"] {
		t.Fatalf("request id not shared: %v / %q", me["rid"], w.Header().Get("X-Laneshift-Request-Id"))
	}
	w = do("GET", "/me", nil)
	json.Unmarshal(w.Body.Bytes(), &me)
	if me["check"] != false {
		t.Fatalf("guest: %v", me)
	}
	// CSRF: 419 without a token, 200 with the real one, exempt path passes, GET never checked.
	if w := do("POST", "/post", login); w.Code != 419 {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := do("POST", "/post", func(r *http.Request) { login(r); r.Header.Set("X-CSRF-TOKEN", csrfToken) }); w.Code != 200 {
		t.Fatalf("with token: %d", w.Code)
	}
	if w := do("POST", "/post", func(r *http.Request) { login(r); r.Header.Set("X-XSRF-TOKEN", out["xsrf"].(string)) }); w.Code != 200 {
		t.Fatalf("with xsrf cookie token: %d", w.Code)
	}
	if w := do("POST", "/hook", nil); w.Code != 200 {
		t.Fatalf("exempt: %d", w.Code)
	}
	// Ctx.VerifyCSRF without middleware matches the raw call.
	r := httptest.NewRequest("POST", "/", nil)
	login(r)
	r.Header.Set("X-CSRF-TOKEN", csrfToken)
	if !app.Ctx(r).CSRFOK() {
		t.Fatal("VerifyCSRF")
	}
	// Lazy session load without Web().
	if id, ok := app.Ctx(r).UserID(); !ok || id != 42 {
		t.Fatal("lazy load", id, ok)
	}
}

func TestAuthMiddleware(t *testing.T) {
	flush(t)
	app := boot(t, nil, helpers.WithMaintenanceExcept("/*"))
	out := php(t, map[string]any{"op": "make_session", "driver": "redis", "cookie": cookie, "token": csrfToken, "user_id": 5, "serialization": "php"})
	h := helpers.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("in")) }), app.Web(), app.Auth())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: cookie, Value: out["cookie"].(string)})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "in" {
		t.Fatal(w.Code)
	}
}

func TestMaintenanceInWeb(t *testing.T) {
	flush(t)
	dir := t.TempDir()
	down := filepath.Join(dir, "down")
	app := boot(t, nil, helpers.WithDownFile(down), helpers.WithMaintenanceExcept("/ok"))
	h := app.Web()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("up")) }))
	get := func(p string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w.Code
	}
	if get("/x") != 200 {
		t.Fatal("up")
	}
	writeFile(t, down, `{"retry":60,"status":503}`)
	if get("/x") != 503 || get("/ok") != 200 || get("/__laneshift/health") != 200 {
		t.Fatal("down/except", get("/x"), get("/ok"))
	}
}

func TestThrottleSharesLaravelCounter(t *testing.T) {
	flush(t)
	app := boot(t, nil, helpers.WithMaintenanceExcept("/*"))
	h := helpers.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), app.Web(), app.Throttle("api", 3))
	codes := []int{}
	var last *httptest.ResponseRecorder
	for i := 0; i < 5; i++ {
		last = httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "203.0.113.9:1234"
		h.ServeHTTP(last, r)
		codes = append(codes, last.Code)
	}
	if codes[0] != 200 || codes[2] != 200 || codes[3] != 429 || codes[4] != 429 {
		t.Fatalf("codes %v", codes)
	}
	if last.Header().Get("Retry-After") == "" || last.Header().Get("X-RateLimit-Limit") != "3" {
		t.Fatal("headers", last.Header())
	}
	// The counter lives at the key Laravel's `throttle:api` uses: md5("api" + ip).
	key := laneshift.NamedKey("api", "203.0.113.9")
	if n, _ := app.Raw().Limiter.Attempts(bg, key); n != 3 {
		t.Fatalf("attempts %d", n)
	}
	st := php(t, map[string]any{"op": "rl_state", "key": key})
	b, _ := json.Marshal(st)
	if !strings.Contains(string(b), "3") {
		t.Fatalf("PHP does not see the counter: %s", b)
	}
}

func TestFlags(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	php(t, map[string]any{"op": "feature_set", "name": "beta", "flag": map[string]any{
		"enabled": true, "percentage": 0, "users": []string{"7", "u-1"}, "lanes": []string{"go"}}})
	f := app.Flag("beta")
	if !f.OnFor(7) || !f.OnFor("u-1") || !f.OnFor(int64(7)) {
		t.Fatal("listed users are on")
	}
	if f.OnFor(8) || f.On() {
		t.Fatal("others off at 0%")
	}
	if app.Flag("missing").OnFor(7) {
		t.Fatal("missing = off")
	}
	// helper-set flags are readable by the raw API and by PHP
	must(t, app.Flag("gradual").Set(laneshift.Flag{Enabled: true, Percentage: 50}))
	ref := app.Raw().Features.Enabled(bg, "gradual", laneshift.Who{UserID: "123", Lane: "go"})
	if got := app.Flag("gradual").OnFor("123"); got != ref {
		t.Fatal("helper and raw disagree")
	}
	b := php(t, map[string]any{"op": "feature_bucket", "name": "gradual", "users": []string{"123"}})["buckets"].([]any)[0]
	if (b.(float64) < 50) != ref {
		t.Fatal("bucket disagrees with PHP crc32")
	}
	// Require middleware: 404 when off, passes when on
	h := app.Flag("beta").Require()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 404 {
		t.Fatal("guest at 0% must 404")
	}
}

type receipt struct {
	Order int    `json:"order"`
	Email string `json:"email"`
}

func TestQueuePushAndTypedHandlers(t *testing.T) {
	flush(t)
	app := boot(t, nil)
	var got receipt
	helpers.On(app.Queue(), "send_receipt", func(ctx context.Context, r receipt) error { got = r; return nil })
	id, err := app.Queue().Push("lanes", "send_receipt", receipt{9, "a@b.c"}).Do()
	if err != nil || id == "" {
		t.Fatal(id, err)
	}
	// The payload is a Laravel job a real PHP worker can decode.
	raw := rdb.LIndex(bg, app.Raw().Config.Redis.Prefix+"queues:lanes", 0).Val()
	info := php(t, map[string]any{"op": "queue_inspect", "raw": raw})
	if info["lane"] != "go" || info["handler"] != "send_receipt" || info["class"] != `Laneshift\Bridge\RunLaneJob` {
		t.Fatalf("php decodes %v", info)
	}
	ran, err := app.Queue().WorkOnce("lanes")
	if err != nil || !ran || got.Order != 9 || got.Email != "a@b.c" {
		t.Fatal(ran, err, got)
	}
	// PHP dispatches to the go lane, helpers consume it.
	php(t, map[string]any{"op": "queue_push", "redis_prefix": app.Raw().Config.Redis.Prefix, "queue": "lanes", "lane": "go", "handler": "send_receipt", "payload": map[string]any{"order": 11, "email": "x@y.z"}})
	if ran, _ := app.Queue().WorkOnce("lanes"); !ran || got.Order != 11 {
		t.Fatalf("php job: %+v", got)
	}
	// Delay is seconds.
	if _, err := app.Queue().Push("lanes", "send_receipt", receipt{}).Delay(60).Do(); err != nil {
		t.Fatal(err)
	}
	if n := rdb.ZCard(bg, app.Raw().Config.Redis.Prefix+"queues:lanes:delayed").Val(); n != 1 {
		t.Fatalf("delayed %d", n)
	}
}

func TestQueueUnknownHandlerFails(t *testing.T) {
	flush(t)
	db := openSQLite(t, filepath.Join(t.TempDir(), "q.sqlite"))
	db.Exec(`CREATE TABLE failed_jobs (id integer primary key autoincrement, uuid varchar not null unique, connection text not null, queue text not null, payload text not null, exception text not null, failed_at datetime not null default current_timestamp)`)
	app := boot(t, db)
	app.Queue().Push("lanes", "nobody_home", map[string]any{}).Do()
	if ran, err := app.Queue().WorkOnce("lanes"); !ran || err != nil {
		t.Fatal(ran, err)
	}
	var exc string
	if err := db.QueryRow(`SELECT exception FROM failed_jobs`).Scan(&exc); err != nil || !strings.Contains(exc, "nobody_home") {
		t.Fatalf("failed_jobs row: %q %v", exc, err)
	}
}

func TestSanctumAbilities(t *testing.T) {
	flush(t)
	path := filepath.Join(t.TempDir(), "s.sqlite")
	php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": "0|nothing"})
	db := openSQLite(t, path)
	db.Exec(`INSERT INTO users (name, created_at, updated_at) VALUES ('Ann', datetime('now'), datetime('now'))`)
	app := boot(t, db, helpers.WithMaintenanceExcept("/*"))
	tok := php(t, map[string]any{"op": "sanctum_issue", "sqlite": path, "name": "cli", "abilities": []string{"read"}})["token"].(string)
	app.Raw().Sanctum.TokenableType = "SanctumUser"

	mux := http.NewServeMux()
	mux.Handle("/read", app.Sanctum("read")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := app.Ctx(r)
		json.NewEncoder(w).Encode(map[string]any{"read": c.Can("read"), "write": c.Can("write"), "name": c.Token().Name})
	})))
	mux.Handle("/write", app.Sanctum("write")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})))
	h := app.Api()(mux)
	call := func(p, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", p, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("/read", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call("/read", tok)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"read":true`) || !strings.Contains(w.Body.String(), `"write":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("/write", tok); w.Code != 403 {
		t.Fatal(w.Code)
	}
	// Ctx.Token() on a route without the middleware authenticates lazily.
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	if c := app.Ctx(r); !c.Can("read") || c.Can("write") {
		t.Fatal("lazy token")
	}
}

func TestSanctumWithoutDBIsAnExplicitError(t *testing.T) {
	app := boot(t, nil)
	w := httptest.NewRecorder()
	app.Sanctum("x")(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "DB_URL") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestLogCarriesRequestID(t *testing.T) {
	var logs strings.Builder
	app := boot(t, nil, helpers.WithLogs(&logs), helpers.WithMaintenanceExcept("/*"))
	h := app.Web()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { app.Ctx(r).Log().Info("hello", "k", "v") }))
	r := httptest.NewRequest("GET", "/x", nil)
	r.Header.Set("X-Laneshift-Request-Id", "11111111-2222-4333-8444-555555555555")
	h.ServeHTTP(httptest.NewRecorder(), r)
	var line map[string]any
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		json.Unmarshal([]byte(l), &line)
		if line["msg"] == "hello" {
			break
		}
	}
	if line["msg"] != "hello" || line["request_id"] != "11111111-2222-4333-8444-555555555555" || line["lane"] != "go" || line["k"] != "v" {
		t.Fatalf("log line %v", line)
	}
}

func TestDBURLNeedsLinkedDriver(t *testing.T) {
	t.Setenv("DB_URL", "mysql://u:p@h/db")
	t.Setenv("LANESHIFT_CONFIG", writeConfig(t))
	t.Setenv("APP_KEY", appKey)
	t.Setenv("REDIS_URL", redisURL)
	if _, err := helpers.Boot(); err == nil || !strings.Contains(err.Error(), "driver") {
		t.Fatalf("want a clear driver error, got %v", err)
	}
	t.Setenv("DB_URL", "sqlite://"+filepath.Join(t.TempDir(), "x.sqlite"))
	app, err := helpers.Boot(helpers.WithLogs(&strings.Builder{}))
	if err != nil || app.Raw().DB == nil || app.Raw().Sanctum == nil {
		t.Fatal(err)
	}
}

var _ = url.Values{}

func TestAppTimezoneReachesSanctum(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sqlite")
	php(t, map[string]any{"op": "sanctum_find", "sqlite": path, "token": "0|nothing"})
	cfg := *boot(t, nil).Raw().Config
	cfg.App.Timezone = "Asia/Tokyo"
	app, err := helpers.New(&cfg, rdb, openSQLite(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if loc := app.Raw().Sanctum.Location; loc == nil || loc.String() != "Asia/Tokyo" {
		t.Fatalf("location %v", loc)
	}
}
