package laneshift

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testCookie = "laneshift_session"
	testToken  = "tok_AbCdEf1234567890AbCdEf1234567890AbCd"
)

func sessionManager(t *testing.T, driver string, sqlitePath string) *SessionManager {
	t.Helper()
	cfg := &Config{}
	cfg.App.Key = testAppKey
	cfg.Session = SessionConfig{Driver: driver, Cookie: testCookie, Table: "sessions", Serialization: "php", Guard: "web"}
	cfg.Cache.Prefix = "laneshift-cache-"
	enc, err := NewEncrypter(testAppKey)
	if err != nil {
		t.Fatal(err)
	}
	m := &SessionManager{Enc: enc, Cfg: cfg.Session, Redis: testRDB, Prefix: cfg.Cache.Prefix}
	return m
}

func makeSession(t *testing.T, driver, sqlitePath, serialization string, user any) map[string]any {
	return php(t, map[string]any{
		"op": "make_session", "driver": driver, "redis_url": testRedisURL, "sqlite": sqlitePath,
		"app_key": testAppKey, "cookie": testCookie, "token": testToken, "user_id": user,
		"cache_prefix": "laneshift-cache-", "serialization": serialization,
	})
}

func reqWithCookie(method, target, cookie string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.AddCookie(&http.Cookie{Name: testCookie, Value: cookie})
	return r
}

func TestSessionFromRealLaravelRedis(t *testing.T) {
	flush(t)
	out := makeSession(t, "redis", "", "php", 42)
	m := sessionManager(t, "redis", "")
	s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != out["session_id"] || s.CSRFToken != testToken || s.UserID != "42" || !s.Authenticated() {
		t.Fatalf("bad session %+v", s)
	}
	if n, ok := s.UserIDInt(); !ok || n != 42 {
		t.Fatal("user id int")
	}
	v, ok := s.Get("flash_demo")
	if !ok {
		t.Fatal("missing flash_demo")
	}
	if b, _ := v.(*Array).Get("b"); b.(*Array).Len() != 4 {
		t.Fatalf("nested array lost: %#v", v)
	}
}

func TestSessionFromRealLaravelDatabase(t *testing.T) {
	db, path := testSQLite(t)
	// PHP writes through its own sqlite connection; close ours' lock by using WAL-less simple file.
	out := makeSession(t, "database", path, "php", "u-7f3a")
	m := sessionManager(t, "database", path)
	m.DB = db
	s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	if s.UserID != "u-7f3a" || s.CSRFToken != testToken {
		t.Fatalf("bad session %+v", s)
	}
}

func TestSessionGuestAndJSONSerialization(t *testing.T) {
	flush(t)
	out := makeSession(t, "redis", "", "php", nil)
	m := sessionManager(t, "redis", "")
	s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil || s.Authenticated() || s.CSRFToken != testToken {
		t.Fatalf("guest session: %+v %v", s, err)
	}
	// JSON-serialized sessions (Laravel 11+ option)
	flush(t)
	m.Cfg.Serialization = "json"
	out = makeSession(t, "redis", "", "json", 5)
	s, err = m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil || s.UserID != "5" {
		t.Fatalf("json session: %+v %v", s, err)
	}
}

func TestSessionRejections(t *testing.T) {
	flush(t)
	m := sessionManager(t, "redis", "")
	out := makeSession(t, "redis", "", "php", 1)
	cookie := out["cookie"].(string)

	if _, err := m.Load(httptest.NewRequest("GET", "/", nil)); err != ErrNoSession {
		t.Errorf("no cookie: %v", err)
	}
	if _, err := m.Load(reqWithCookie("GET", "/", "garbage")); err != ErrNoSession {
		t.Errorf("garbage cookie: %v", err)
	}
	// Valid cookie but session expired/missing in store.
	testRDB.FlushAll(context.Background())
	if _, err := m.Load(reqWithCookie("GET", "/", cookie)); err != ErrNoSession {
		t.Errorf("missing store entry: %v", err)
	}
	// Cookie encrypted for a different cookie name must fail the HMAC prefix.
	other := php(t, map[string]any{"op": "encrypt_cookie", "app_key": testAppKey, "cipher": "AES-256-CBC", "name": "evil", "value": out["session_id"]})
	if _, err := m.Load(reqWithCookie("GET", "/", other["cookie"].(string))); err != ErrNoSession {
		t.Errorf("wrong-name cookie: %v", err)
	}
}

func TestEncryptedCookiesCipherMatrix(t *testing.T) {
	m := sessionManager(t, "redis", "")
	for _, cipher := range []string{"AES-256-CBC", "AES-256-GCM"} {
		out := php(t, map[string]any{"op": "encrypt_cookie", "app_key": testAppKey, "cipher": cipher, "name": testCookie, "value": "sid123"})
		v, _ := url.QueryUnescape(out["cookie"].(string))
		got, err := m.Enc.DecryptCookie(testCookie, v)
		if err != nil || got != "sid123" {
			t.Errorf("%s: %q %v", cipher, got, err)
		}
	}
}

func TestGoEncryptedValueDecryptsInLaravel(t *testing.T) {
	enc, _ := NewEncrypter(testAppKey)
	p, _ := enc.Encrypt([]byte("hello from go"))
	out := php(t, map[string]any{"op": "decrypt", "app_key": testAppKey, "payload": url.QueryEscape(p)})
	if out["plain"] != "hello from go" {
		t.Fatalf("%v", out)
	}
}

func TestCSRFAgainstRealSession(t *testing.T) {
	flush(t)
	out := makeSession(t, "redis", "", "php", 9)
	m := sessionManager(t, "redis", "")
	s, err := m.Load(reqWithCookie("POST", "/", out["cookie"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	post := func(h map[string]string, body, ctype string) *http.Request {
		r := httptest.NewRequest("POST", "/x", strings.NewReader(body))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	xsrf, _ := url.QueryUnescape(out["xsrf"].(string))
	form := "application/x-www-form-urlencoded"
	cases := []struct {
		name string
		r    *http.Request
		want bool
	}{
		{"X-CSRF-TOKEN", post(map[string]string{"X-CSRF-TOKEN": testToken}, "", ""), true},
		{"bad header", post(map[string]string{"X-CSRF-TOKEN": "nope"}, "", ""), false},
		{"X-XSRF-TOKEN encrypted cookie", post(map[string]string{"X-XSRF-TOKEN": out["xsrf"].(string)}, "", ""), true},
		{"X-XSRF-TOKEN decoded", post(map[string]string{"X-XSRF-TOKEN": xsrf}, "", ""), true},
		{"X-XSRF-TOKEN plain token rejected", post(map[string]string{"X-XSRF-TOKEN": testToken}, "", ""), false},
		{"form _token", post(nil, "a=1&_token="+testToken, form), true},
		{"json _token", post(nil, `{"_token":"`+testToken+`"}`, "application/json"), true},
		{"json wrong", post(nil, `{"_token":"x"}`, "application/json"), false},
		{"none", post(nil, "a=1", form), false},
	}
	for _, c := range cases {
		if got := m.VerifyCSRF(c.r, s); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	// body must remain readable after token sniffing
	r := post(nil, "a=1&_token="+testToken, form)
	m.VerifyCSRF(r, s)
	r.ParseForm()
	if r.PostFormValue("a") != "1" {
		t.Error("body consumed by VerifyCSRF")
	}
	if m.VerifyCSRF(post(map[string]string{"X-CSRF-TOKEN": testToken}, "", ""), nil) {
		t.Error("nil session must fail")
	}
	if VerifyCSRF(m.Enc, post(map[string]string{"X-CSRF-TOKEN": testToken}, "", ""), s) != true {
		t.Error("package-level VerifyCSRF")
	}
}

func TestMiddlewareChain(t *testing.T) {
	flush(t)
	out := makeSession(t, "redis", "", "php", 77)
	m := sessionManager(t, "redis", "")
	h := m.Middleware(m.CSRFMiddleware(RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("user=" + FromContext(r.Context()).UserID))
	}))))
	do := func(method, cookie, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: testCookie, Value: cookie})
		}
		if tok != "" {
			r.Header.Set("X-CSRF-TOKEN", tok)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	c := out["cookie"].(string)
	if w := do("GET", c, ""); w.Code != 200 || w.Body.String() != "user=77" {
		t.Errorf("GET: %d %s", w.Code, w.Body)
	}
	if w := do("POST", c, ""); w.Code != 419 {
		t.Errorf("POST no token: %d", w.Code)
	}
	if w := do("POST", c, testToken); w.Code != 200 {
		t.Errorf("POST token: %d", w.Code)
	}
	if w := do("GET", "", ""); w.Code != 401 {
		t.Errorf("guest: %d", w.Code)
	}
}

// ---------------- cache + locks ----------------

func TestCacheSharedWithLaravel(t *testing.T) {
	flush(t)
	ctx := context.Background()
	c := NewCache(testRDB, "laneshift-cache-")
	base := map[string]any{"redis_url": testRedisURL, "cache_prefix": "laneshift-cache-"}
	with := func(m map[string]any) map[string]any {
		for k, v := range base {
			m[k] = v
		}
		return m
	}

	// Laravel -> Go
	php(t, with(map[string]any{"op": "cache_put", "key": "greeting", "value": "héllo", "ttl": 300}))
	php(t, with(map[string]any{"op": "cache_put", "key": "count", "value": 41, "ttl": 300}))
	php(t, with(map[string]any{"op": "cache_put", "key": "arr", "value": map[string]any{"k": []any{1, 2}}, "ttl": 300}))
	if v, ok, err := c.Get(ctx, "greeting"); err != nil || !ok || v != "héllo" {
		t.Fatalf("greeting: %v %v %v", v, ok, err)
	}
	if v, _, _ := c.Get(ctx, "count"); v != int64(41) {
		t.Fatalf("count: %#v", v)
	}
	if v, _, _ := c.Get(ctx, "arr"); v.(*Array).Map()["k"].(*Array).Len() != 2 {
		t.Fatalf("arr: %#v", v)
	}
	// Go -> Laravel
	if err := c.Put(ctx, "from_go", "bonjour", time.Minute); err != nil {
		t.Fatal(err)
	}
	c.Put(ctx, "n_from_go", 99, time.Minute)
	c.Forever(ctx, "list_from_go", []any{"a", int64(2)})
	if got := php(t, with(map[string]any{"op": "cache_get", "key": "from_go"}))["value"]; got != "bonjour" {
		t.Fatalf("laravel read: %v", got)
	}
	if got := php(t, with(map[string]any{"op": "cache_get", "key": "n_from_go"}))["value"]; fmt.Sprint(got) != "99" { // predis hands numerics back as strings
		t.Fatalf("laravel int read: %#v", got)
	}
	if got := php(t, with(map[string]any{"op": "cache_get", "key": "list_from_go"}))["value"]; !strings.Contains(toJSON(got), `"a"`) {
		t.Fatalf("laravel list read: %#v", got)
	}
	// TTL / forever semantics
	if ttl, _ := testRDB.TTL(ctx, "laneshift-cache-from_go").Result(); ttl <= 0 || ttl > time.Minute {
		t.Errorf("ttl %v", ttl)
	}
	if ttl, _ := testRDB.TTL(ctx, "laneshift-cache-list_from_go").Result(); ttl != -1 {
		t.Errorf("forever ttl %v", ttl)
	}
	if ok, _ := c.Forget(ctx, "from_go"); !ok {
		t.Error("forget existing")
	}
	if ok, _ := c.Forget(ctx, "from_go"); ok {
		t.Error("forget missing")
	}
	if _, ok, _ := c.Get(ctx, "from_go"); ok {
		t.Error("still there")
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestCacheRemember(t *testing.T) {
	flush(t)
	ctx := context.Background()
	c := NewCache(testRDB, "p-")
	var calls atomic.Int32
	fn := func() (any, error) { calls.Add(1); return "computed", nil }
	for i := 0; i < 3; i++ {
		v, err := c.Remember(ctx, "k", time.Minute, fn)
		if err != nil || v != "computed" {
			t.Fatal(v, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fn ran %d times", calls.Load())
	}
	if n, _ := c.Increment(ctx, "ctr", 2); n != 2 {
		t.Fatal(n)
	}
	if v, _, _ := c.Get(ctx, "ctr"); v != int64(2) {
		t.Fatalf("%#v", v)
	}
}

func TestLocksInteropWithLaravel(t *testing.T) {
	flush(t)
	ctx := context.Background()
	c := NewCache(testRDB, "laneshift-cache-")
	base := map[string]any{"redis_url": testRedisURL, "cache_prefix": "laneshift-cache-"}
	with := func(m map[string]any) map[string]any {
		for k, v := range base {
			m[k] = v
		}
		return m
	}
	// Go holds -> PHP cannot take it
	l := c.Lock("report", 30*time.Second)
	if ok, err := l.Acquire(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if php(t, with(map[string]any{"op": "lock_try", "name": "report"}))["acquired"] != false {
		t.Fatal("PHP stole Go's lock")
	}
	if ok, _ := c.Lock("report", 30*time.Second).Acquire(ctx); ok {
		t.Fatal("second Go acquire succeeded")
	}
	// non-owner release must not free it
	if ok, _ := c.Lock("report", time.Second).Release(ctx); ok {
		t.Fatal("non-owner released")
	}
	if ok, _ := l.Release(ctx); !ok {
		t.Fatal("owner release failed")
	}
	if php(t, with(map[string]any{"op": "lock_try", "name": "report"}))["acquired"] != true {
		t.Fatal("PHP could not take freed lock")
	}
	// PHP holds -> Go cannot; Go can release it with the restored owner
	h := php(t, with(map[string]any{"op": "lock_hold", "name": "nightly"}))
	if h["acquired"] != true {
		t.Fatal("php hold")
	}
	if ok, _ := c.Lock("nightly", time.Minute).Acquire(ctx); ok {
		t.Fatal("Go stole PHP's lock")
	}
	restored := c.Lock("nightly", time.Minute, h["owner"].(string))
	if ok, _ := restored.Release(ctx); !ok {
		t.Fatal("restored-owner release failed")
	}
	if ok, _ := c.Lock("nightly", time.Minute).Acquire(ctx); !ok {
		t.Fatal("lock free after restored release")
	}
}

func TestLockExpiryRefreshBlockAndWithLock(t *testing.T) {
	flush(t)
	ctx := context.Background()
	c := NewCache(testRDB, "x-")
	l := c.Lock("short", 1*time.Second)
	l.Acquire(ctx)
	if ok, _ := l.Refresh(ctx, 5*time.Second); !ok {
		t.Fatal("refresh")
	}
	if ttl, _ := testRDB.TTL(ctx, "x-short").Result(); ttl < 4*time.Second {
		t.Fatalf("refresh ttl %v", ttl)
	}
	l.ForceRelease(ctx)

	hold := c.Lock("blk", 700*time.Millisecond)
	hold.Acquire(ctx)
	start := time.Now()
	ok, err := c.Lock("blk", time.Second).Block(ctx, 3*time.Second)
	if !ok || err != nil || time.Since(start) < 400*time.Millisecond {
		t.Fatalf("block: %v %v %v", ok, err, time.Since(start))
	}
	ran := false
	acq, err := c.WithLock(ctx, "wl", time.Minute, func() error { ran = true; return nil })
	if !acq || !ran || err != nil {
		t.Fatal(acq, ran, err)
	}
	if n, _ := testRDB.Exists(ctx, "x-wl").Result(); n != 0 {
		t.Fatal("WithLock leaked lock")
	}
	c.Lock("busy", time.Minute).Acquire(ctx)
	if acq, _ := c.WithLock(ctx, "busy", time.Minute, func() error { t.Fatal("ran while busy"); return nil }); acq {
		t.Fatal("acquired busy lock")
	}
}

func TestDatabaseSessionExpiryAndExactGuardKey(t *testing.T) {
	db, path := testSQLite(t)
	out := makeSession(t, "database", path, "php", 3)
	m := sessionManager(t, "database", path)
	m.DB = db
	req := reqWithCookie("GET", "/", out["cookie"].(string))
	if _, err := m.Load(req); err != nil {
		t.Fatal(err)
	}
	m.Now = func() time.Time { return time.Now().Add(121 * time.Minute) }
	if _, err := m.Load(req); err != ErrNoSession {
		t.Fatalf("expired session accepted: %v", err)
	}
	m.Cfg.Lifetime = 300
	if _, err := m.Load(req); err != nil {
		t.Fatalf("custom lifetime: %v", err)
	}
	// A look-alike key must not authenticate.
	a := &Array{}
	a.Set("login_web_deadbeef", int64(1))
	a.Set("_token", "t")
	b, _ := PHPSerialize(a)
	db.Exec("update sessions set payload = ?", base64.StdEncoding.EncodeToString(b))
	m.Now = nil
	s, err := m.Load(req)
	if err != nil || s.Authenticated() {
		t.Fatalf("forged guard key authenticated: %+v %v", s, err)
	}
}

func TestValidateUserHook(t *testing.T) {
	flush(t)
	out := makeSession(t, "redis", "", "php", 8)
	m := sessionManager(t, "redis", "")
	m.ValidateUser = func(*Session) bool { return false }
	s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil || s.Authenticated() {
		t.Fatalf("%+v %v", s, err)
	}
}
