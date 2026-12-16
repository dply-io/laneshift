package laneshift

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Request-path benchmarks: go test -run xxx -bench 'Perf' -benchmem -cpu 1 -count 10

func BenchmarkPerfCacheGet(b *testing.B) {
	c := NewCache(testRDB, "perf_")
	ctx := context.Background()
	if err := c.Put(ctx, "page", strings.Repeat("x", 64<<10), time.Hour); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok, err := c.Get(ctx, "page"); !ok || err != nil {
			b.Fatal(ok, err)
		}
	}
}

func BenchmarkPerfSerialize(b *testing.B) {
	v := map[string]any{"_token": strings.Repeat("t", 40), "_flash": map[string]any{"old": []any{}, "new": []any{}},
		"login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d": int64(42), "cart": []any{int64(1), int64(2), int64(3), 9.5, true, nil}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := PHPSerialize(v); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerfThrottle(b *testing.B) {
	l := NewRateLimiter(NewCache(testRDB, "perf_"))
	h := l.Throttle("api", func(*http.Request) []Limit { return []Limit{PerMinute(1 << 40).By("k")} })(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
}
