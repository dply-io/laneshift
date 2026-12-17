package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Hot-path benchmarks. The Redis ones start a private redis-server (skipped without one on PATH).
//
//	go test -run xxx -bench . -benchmem -cpu 1 -count 10

const benchRoutes = `{"path":"/search*","lane":"go"},{"path":"/export/*","lane":"go","methods":["GET","POST"]},` +
	`{"path":"/limited/*","lane":"go","rate_limit":{"max":1000000000,"window":60}},` +
	`{"path":"/products*","lane":"go","cache":{"ttl":600}}`

func benchProxy(b *testing.B, redis string) *Proxy {
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":"`+strings.Repeat("x", 4000)+`"}`)
	}))
	b.Cleanup(lane.Close)
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"go":{"url":%q}},"routes":[%s]}`, lane.URL, benchRoutes)), lane.URL)
	if err != nil {
		b.Fatal(err)
	}
	p := NewProxy(cfg)
	p.logf = func(string, ...any) {}
	p.RedisURL = redis
	return p
}

type discard struct{ h http.Header }

func (d discard) Header() http.Header         { return d.h }
func (d discard) Write(p []byte) (int, error) { return len(p), nil }
func (d discard) WriteHeader(int)             {}

func serve(b *testing.B, p *Proxy, path string) {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("User-Agent", "bench")
	r.Header.Set("Accept", "application/json")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.ServeHTTP(discard{http.Header{}}, r)
	}
}

func BenchmarkMatchPinned(b *testing.B) {
	p := benchProxy(b, "")
	cfg := p.cfg.Load()
	for _, path := range []string{"/search", "/api/v1/customers/1234/invoices"} {
		b.Run(strings.Trim(path, "/")[:3], func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				cfg.MatchPinned(http.MethodGet, path)
			}
		})
	}
}

func BenchmarkForward(b *testing.B) { serve(b, benchProxy(b, ""), "/search?q=lamp&page=2") }

func BenchmarkCacheHit(b *testing.B) {
	p := benchProxy(b, startRedis(b))
	for _, size := range []int{4 << 10, 256 << 10} {
		b.Run(fmt.Sprintf("%dk", size>>10), func(b *testing.B) {
			path := fmt.Sprintf("/products/%d", size)
			r := httptest.NewRequest(http.MethodGet, path, nil)
			lm := p.limiter(p.cfg.Load())
			e := &cacheEntry{Status: 200, Headers: http.Header{"Content-Type": {"application/json"}}, Body: []byte(strings.Repeat("x", size))}
			if err := lm.cacheStore(context.Background(), cacheKey(lm.Prefix, "go", r, nil), e, 600, nil); err != nil {
				b.Fatal(err)
			}
			w := discard{http.Header{}}
			p.ServeHTTP(w, r)
			if w.h.Get(cacheStateHdr) != "HIT" {
				b.Fatal("not a hit: " + w.h.Get(cacheStateHdr))
			}
			serve(b, p, path)
		})
	}
}

func BenchmarkRateLimited(b *testing.B) { serve(b, benchProxy(b, startRedis(b)), "/limited/a") }
