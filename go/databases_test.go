package laneshift

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// `export-config` says which database holds what; REDIS_URL only names the server.
func TestExportedDatabasesSplitSessionsCacheAndLocks(t *testing.T) {
	flush(t)
	ctx := context.Background()
	cfg, err := ParseConfig([]byte(`{"redis":{"prefix":"","default_db":1,"session_db":2,"cache_db":3,"lock_db":4},` +
		`"session":{"driver":"redis","cookie":"` + testCookie + `"},"cache":{"prefix":"laneshift-cache-"},"app":{"key":"` + testAppKey + `"}}`))
	if err != nil {
		t.Fatal(err)
	}
	on := func(db string) string { return strings.TrimSuffix(testRedisURL, "/0") + "/" + db }
	t.Cleanup(func() {
		for _, db := range []int{1, 2, 3, 4} {
			c := *testRDB.Options()
			c.DB = db
			redis.NewClient(&c).FlushDB(ctx)
		}
	})

	out := php(t, map[string]any{"op": "make_session", "driver": "redis", "redis_url": on("2"), "app_key": testAppKey,
		"cookie": testCookie, "token": testToken, "user_id": 7, "cache_prefix": "laneshift-cache-", "serialization": "json"})
	m, err := NewSessionManager(cfg, testRDB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := m.Load(reqWithCookie("GET", "/", out["cookie"].(string))); err != nil || s.UserID != "7" {
		t.Fatalf("session on database 2: %+v %v", s, err)
	}

	php(t, map[string]any{"op": "cache_put", "redis_url": on("3"), "cache_prefix": "laneshift-cache-", "key": "from-php", "value": "hi", "ttl": 60})
	cache := NewCacheFromConfig(testRDB, cfg)
	if v, _, err := cache.Get(ctx, "from-php"); err != nil || v != "hi" {
		t.Fatalf("cache on database 3: %v %v", v, err)
	}

	// locks have their own connection (lock_connection), not necessarily the cache's
	lock := cache.Lock("job", time.Minute)
	if ok, err := lock.Acquire(ctx); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if php(t, map[string]any{"op": "lock_try", "redis_url": on("4"), "cache_prefix": "laneshift-cache-", "name": "job"})["acquired"] != false {
		t.Fatal("PHP took a lock Go holds")
	}

	// a second client must not inherit the first one's push processor (go-redis then fails to register its handlers)
	other := redisFor(testRDB, cfg.Redis.CacheDB).(*redis.Client)
	if other.Options().PushNotificationProcessor == testRDB.Options().PushNotificationProcessor {
		t.Fatal("shared push notification processor")
	}

	rdb, err := cfg.NewRedis()
	if err != nil || rdb.Options().DB != 1 {
		t.Fatalf("NewRedis must use the default connection's database: %v %v", rdb, err)
	}
}
