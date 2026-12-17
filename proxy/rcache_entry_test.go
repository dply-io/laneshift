package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The stored JSON is a contract: entries written before (body_b64 as a base64 string) still read, and new ones are byte-identical.
func TestCacheEntryFormat(t *testing.T) {
	for body, b64 := range map[string]string{"": "", "hi\x00?>": "aGkAPz4="} {
		stored := `{"status":200,"headers":{},"body_b64":"` + b64 + `"}`
		var e cacheEntry
		if err := json.Unmarshal([]byte(stored), &e); err != nil || string(e.Body) != body {
			t.Fatalf("read %s: %q %v", stored, e.Body, err)
		}
		if out, _ := json.Marshal(&e); string(out) != stored {
			t.Errorf("write %q: %s, want %s", body, out, stored)
		}
	}
}

func TestCacheStoresEmptyBodyAsString(t *testing.T) {
	env := cacheFixture(t, `{"ttl":30}`, func(_ *cacheEnv, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	resp, err := http.Get(env.url + "/products/empty")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	env.waitStored(t, 1)
	keys, _ := env.rdb.Do(context.Background(), "KEYS", "rc_laneshift:rcache:*")
	raw, _ := env.rdb.Do(context.Background(), "GET", keys.([]any)[0])
	if s, _ := raw.(string); !strings.Contains(s, `"body_b64":""`) {
		t.Errorf("entry = %s", s)
	}
}
