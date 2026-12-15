package laneshift

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// config as export-config writes it for an app with a client prefix, through the constructors a lane uses
func exported(t *testing.T, redisPrefix, cachePrefix string) *Config {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"app":     map[string]any{"key": testAppKey},
		"redis":   map[string]any{"url": testRedisURL, "prefix": redisPrefix},
		"cache":   map[string]any{"prefix": cachePrefix},
		"session": map[string]any{"driver": "redis", "cookie": testCookie},
	})
	c, err := ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestExportedEmptyPrefixStaysEmpty(t *testing.T) {
	t.Setenv("REDIS_PREFIX", "env-")
	t.Setenv("CACHE_PREFIX", "env-")
	c := exported(t, "", "")
	if c.Redis.Prefix != "" || c.Cache.Prefix != "" {
		t.Fatalf("redis %q cache %q", c.Redis.Prefix, c.Cache.Prefix)
	}
}

func TestNonEmptyRedisPrefixSessionsCacheAndLocksMatchLaravel(t *testing.T) {
	flush(t)
	ctx := context.Background()
	php := func(cmd map[string]any) map[string]any {
		cmd["redis_url"], cmd["redis_prefix"], cmd["cache_prefix"], cmd["app_key"] = testRedisURL, "shop-database-", "shop-cache-", testAppKey
		return php(t, cmd)
	}
	out := php(map[string]any{"op": "make_session", "driver": "redis", "cookie": testCookie, "token": testToken, "user_id": 7, "serialization": "php"})

	c := exported(t, "shop-database-", "shop-cache-")
	m, err := NewSessionManager(c, testRDB, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string)))
	if err != nil || s.UserID != "7" {
		t.Fatalf("visitor reads as guest: %+v %v", s, err)
	}

	cache := NewCacheFromConfig(testRDB, c)
	php(map[string]any{"op": "cache_put", "key": "from-php", "value": "hi", "ttl": 60})
	if v, ok, err := cache.Get(ctx, "from-php"); err != nil || !ok || v != "hi" {
		t.Fatalf("cache: %v %v %v", v, ok, err)
	}
	lock := cache.Lock("job", 30*time.Second)
	if ok, err := lock.Acquire(ctx); err != nil || !ok {
		t.Fatal("acquire", err)
	}
	if php(map[string]any{"op": "lock_try", "name": "job"})["acquired"] != false {
		t.Fatal("PHP does not see the lane's lock")
	}
	if got := NewResponseCacheFromConfig(testRDB, c).TagKey("t"); got != "shop-database-shop-cache-laneshift:rctag:t" {
		t.Fatal(got)
	}
}

func TestJSONSessionValidationErrors(t *testing.T) {
	for _, serialization := range []string{"json", "php"} {
		flush(t)
		out := php(t, map[string]any{"op": "make_session", "driver": "redis", "redis_url": testRedisURL, "cache_prefix": "laneshift-cache-",
			"app_key": testAppKey, "cookie": testCookie, "token": testToken, "serialization": serialization,
			"errors": map[string]any{"email": []string{"Taken."}}})
		ctx := context.Background()
		m := sessionManager(t, "redis", "")
		m.Cfg.Serialization = serialization
		id := out["session_id"].(string)
		st, err := ReadSessionStateByID(ctx, m, id)
		want := ErrorBags{"default": {"email": {"Taken."}}}
		if err != nil || !reflect.DeepEqual(st.Errors, want) {
			t.Fatalf("%s: read %#v %v", serialization, st.Errors, err)
		}
		if err := WriteFlash(ctx, m, id, SessionFlash{Errors: ErrorBags{"login": {"password": {"Wrong."}}}}); err != nil {
			t.Fatalf("%s: write %v", serialization, err)
		}
		got := php(t, map[string]any{"op": "read_errors", "redis_url": testRedisURL, "cache_prefix": "laneshift-cache-",
			"cookie": testCookie, "session_id": id, "serialization": serialization})
		bags, _ := json.Marshal(got["bags"])
		if string(bags) != `{"login":{"format":":message","messages":{"password":["Wrong."]}}}` {
			t.Fatalf("%s: PHP read %s", serialization, bags)
		}
	}
}

func TestPasswordHashVectorFromLaravel(t *testing.T) {
	raw, err := os.ReadFile("../tests/Fixtures/password_hash.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Key  string `json:"app_key"`
		Hash string `json:"password"`
		MAC  string `json:"password_hash_web"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if !passwordMatches(v.Key, v.Hash, v.MAC) || !passwordMatches(v.Key, v.Hash, v.Hash) {
		t.Fatal("Laravel's own value is refused")
	}
	for _, bad := range []string{"", v.MAC[1:], v.Hash + "x"} {
		if passwordMatches(v.Key, v.Hash, bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
	if passwordMatches("base64:other", v.Hash, v.MAC) {
		t.Fatal("accepted under another key")
	}
}

func TestPasswordChangeEndsLaneSessions(t *testing.T) {
	flush(t)
	db, _ := testSQLite(t)
	for _, q := range []string{"CREATE TABLE users (id INTEGER PRIMARY KEY, password TEXT)", "INSERT INTO users VALUES (7, '$2y$old'), (8, NULL)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	session := func(user int, password any) string {
		cmd := map[string]any{"op": "make_session", "driver": "redis", "redis_url": testRedisURL, "cache_prefix": "shop-cache-",
			"app_key": testAppKey, "cookie": testCookie, "token": testToken, "user_id": user, "serialization": "php"}
		if password != nil {
			cmd["password"] = password
		}
		return php(t, cmd)["cookie"].(string)
	}
	current, stale, none := session(7, "$2y$old"), session(7, "$2y$older"), session(7, nil)
	gone, passwordless := session(9, "$2y$old"), session(8, nil)

	c := exported(t, "", "shop-cache-")
	c.Session.AuthenticateSession = true
	c.Session.Users = &UserTable{Table: "users", ID: "id", Password: "password"}
	manager := func() *SessionManager {
		m, err := NewSessionManager(c, testRDB, db)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	user := func(cookie string) string {
		s, err := manager().Load(reqWithCookie("GET", "/", cookie))
		if err != nil {
			t.Fatal(err)
		}
		return s.UserID
	}
	for name, tc := range map[string]struct{ cookie, want string }{
		"current": {current, "7"}, "stale hash": {stale, ""}, "no hash": {none, ""},
		"deleted user": {gone, ""}, "no password, as Laravel": {passwordless, "8"},
	} {
		if got := user(tc.cookie); got != tc.want {
			t.Errorf("%s: user %q, want %q", name, got, tc.want)
		}
	}
	// "log out other devices" rehashes the password: the next read is a guest, and the session is left alone
	if _, err := db.Exec("UPDATE users SET password = '$2y$new' WHERE id = 7"); err != nil {
		t.Fatal(err)
	}
	s, err := manager().Load(reqWithCookie("GET", "/", current))
	if err != nil || s.Authenticated() || s.CSRFToken != testToken {
		t.Fatalf("%+v %v", s, err)
	}

	c.Session.Users = nil // a user provider the export cannot describe
	if got := user(current); got != "" {
		t.Errorf("unknown provider authenticated %q", got)
	}
	c.Session.Users = &UserTable{Table: "users", ID: "id", Password: "password"}
	db = nil
	if _, err := manager().Load(reqWithCookie("GET", "/", current)); err == nil || errors.Is(err, ErrNoSession) {
		t.Errorf("no database to check against must be an error: %v", err)
	}
}

// A PHP-format session holding an object the lane does not know must come back
// byte for byte (private/protected markers included) after a flash write.
func TestPHPSessionKeepsOtherObjects(t *testing.T) {
	obj := "O:8:\"App\\Cart\":2:{s:8:\"\x00*\x00items\";a:0:{}s:12:\"\x00App\\Cart\x00id\";i:5;}"
	in := "a:2:{s:6:\"_flash\";a:2:{s:3:\"old\";a:0:{}s:3:\"new\";a:0:{}}s:4:\"cart\";" + obj + "}"
	m := &SessionManager{}
	a, isJSON, err := m.parseSession([]byte(in))
	if err != nil || isJSON {
		t.Fatal(err, isJSON)
	}
	if err := applyFlash(a, SessionFlash{Errors: ErrorBags{"default": {"e": {"x"}}}}, false); err != nil {
		t.Fatal(err)
	}
	out, err := encodeSession(a, false, false)
	if err != nil || !strings.Contains(string(out), obj) {
		t.Fatalf("object changed: %q %v", out, err)
	}
}
