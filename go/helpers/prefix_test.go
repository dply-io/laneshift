package helpers_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dply-io/laneshift/go/helpers"
)

// An app with a Redis prefix, booted from the exported config: sessions and cache keys are Laravel's.
func TestExportedRedisPrefixReachesSessionsAndCache(t *testing.T) {
	flush(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{"redis":{"prefix":"shop-database-"},"cache":{"prefix":"`+prefix+`"},`+
		`"session":{"driver":"redis","cookie":"`+cookie+`"},"app":{"key":"`+appKey+`"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LANESHIFT_CONFIG", cfg)
	t.Setenv("REDIS_URL", redisURL)
	t.Setenv("DB_URL", "")
	t.Setenv("DATABASE_URL", "")
	app, err := helpers.Boot(helpers.WithLogs(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close(context.Background()); app.Raw().Redis.Close() })

	out := php(t, map[string]any{"op": "make_session", "driver": "redis", "redis_prefix": "shop-database-", "cookie": cookie, "token": csrfToken, "user_id": 42, "serialization": "php"})
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: cookie, Value: out["cookie"].(string)})
	if s, err := app.Raw().Sessions.Load(r); err != nil || s.UserID != "42" {
		t.Fatalf("visitor reads as guest: %+v %v", s, err)
	}
	php(t, map[string]any{"op": "cache_put", "redis_prefix": "shop-database-", "key": "from-php", "value": "hi", "ttl": 60})
	if v, ok, err := helpers.Get[string](app.Cache(), "from-php"); err != nil || !ok || v != "hi" {
		t.Fatalf("cache: %q %v %v", v, ok, err)
	}
}
