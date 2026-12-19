package main

// Fallback lane (ARCHITECTURE.md §29): which lane serves requests no route matches.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"sort"
	"sync"
	"time"
)

const (
	fallbackKey         = "laneshift:fallback" // Redis string <cache_prefix>laneshift:fallback = a lane name
	fallbackPoll        = time.Second          // override is re-read at most this often
	fallbackStartupWait = 5 * time.Second
)

var errFailover = errors.New("fallback lane answered 5xx")

type fallbackState struct {
	mu        sync.Mutex // guards the fields below
	at        time.Time
	override  string
	failovers int64
	served    map[string]int64
	refresh   sync.Mutex // TryLock: one goroutine reads Redis, the rest use the cached value
}

// override returns the cached live override, refreshing it when stale. A Redis error keeps the last good value.
func (p *Proxy) override(cfg *Config) string {
	s := &p.fb
	s.mu.Lock()
	fresh, v := time.Since(s.at) < fallbackPoll, s.override
	s.mu.Unlock()
	if fresh || !s.refresh.TryLock() {
		return v
	}
	defer s.refresh.Unlock()
	lim := p.limiter(cfg)
	if lim == nil {
		return v
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	r, err := lim.rdb.Do(ctx, "GET", lim.Prefix+fallbackKey)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.at = time.Now()
	if err != nil {
		return s.override
	}
	s.override, _ = r.(string)
	return s.override
}

// effectiveFallback is the visitor's cookie (when fallback_cookie is set; r may be nil), else the live override when it names
// a configured lane, else fallback_lane.
func (p *Proxy) effectiveFallback(cfg *Config, r *http.Request) (lane, source string) {
	if r != nil && cfg.FallbackCookie != "" {
		if c, err := r.Cookie(cfg.FallbackCookie); err == nil {
			if _, ok := cfg.Lanes[c.Value]; ok {
				return c.Value, "cookie"
			}
		}
	}
	if o := p.override(cfg); o != "" {
		if _, ok := cfg.Lanes[o]; ok {
			return o, "redis"
		}
	}
	return cfg.FallbackLane, "config"
}

// fallbackLane resolves (and counts) the lane for a request no route matched.
func (p *Proxy) fallbackLane(cfg *Config, r *http.Request) string {
	lane, _ := p.effectiveFallback(cfg, r)
	p.fb.mu.Lock()
	if p.fb.served == nil {
		p.fb.served = map[string]int64{}
	}
	p.fb.served[lane]++
	p.fb.mu.Unlock()
	return lane
}

// failover retries a failed fallback-lane GET/HEAD once on PHP. It reports false when it did not (client gone).
func (p *Proxy) failover(w http.ResponseWriter, r *http.Request, cfg *Config, from, reqID string, tc traceContext, ent *AccessEntry, cause error) bool {
	if r.Context().Err() != nil {
		return false
	}
	p.logf("fallback lane %s failed (%v); retrying %s %s on php", from, cause, r.Method, r.URL.Path)
	p.fb.mu.Lock()
	p.fb.failovers++
	if p.fb.served == nil { // a forced lane on a matched route never went through fallbackLane
		p.fb.served = map[string]int64{}
	}
	if p.fb.served[from] > 0 {
		p.fb.served[from]--
	}
	p.fb.served["php"]++
	p.fb.mu.Unlock()
	ent.Lane, ent.Failover, ent.Error = "php", from, "failover from "+from+": "+cause.Error()
	w.Header().Set("X-Laneshift-Lane", "php")
	w.Header().Set("X-Laneshift-Failover", from)
	target := cfg.Lanes["php"]
	(&httputil.ReverseProxy{
		Transport:  p.transport,
		BufferPool: copyBuffers,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			setForwarded(pr)
			pr.Out.Header.Set("X-Laneshift-Lane", "php")
			pr.Out.Header.Set("X-Laneshift-Request-Id", reqID)
			pr.Out.Header.Set("Traceparent", tc.Header())
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			ent.Error += "; php: " + err.Error()
			http.Error(w, "laneshift: lane php unavailable", http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
	return true
}

// fallbackStatus answers GET /__laneshift/fallback.
func (p *Proxy) fallbackStatus(cfg *Config, w http.ResponseWriter, r *http.Request) {
	lane, source := p.effectiveFallback(cfg, r)
	p.fb.mu.Lock()
	served := map[string]int64{}
	for k, v := range p.fb.served {
		served[k] = v
	}
	n := p.fb.failovers
	p.fb.mu.Unlock()
	lanes := make([]string, 0, len(cfg.Lanes))
	for name := range cfg.Lanes {
		lanes = append(lanes, name)
	}
	sort.Strings(lanes)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"lane": lane, "source": source, "configured": cfg.FallbackLane, "cookie": cfg.FallbackCookie, "origin": "php", "lanes": lanes,
		"failover": cfg.FallbackFailover, "failovers": n, "served": served})
}

// checkFallbackHealth asks a lane's /__laneshift/health, retrying until wait has passed.
func (p *Proxy) checkFallbackHealth(cfg *Config, lane string, wait time.Duration) error {
	u := cfg.Lanes[lane]
	if u == nil {
		return fmt.Errorf("fallback lane %q is not configured", lane)
	}
	deadline := time.Now().Add(wait)
	client := &http.Client{Timeout: 2 * time.Second}
	for {
		err := func() error {
			resp, err := client.Get(u.String() + "/__laneshift/health")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			var b struct {
				OK bool `json:"ok"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&b)
			if resp.StatusCode != 200 || !b.OK {
				return fmt.Errorf("health answered HTTP %d ok=%v", resp.StatusCode, b.OK)
			}
			return nil
		}()
		if err == nil || time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("fallback lane %q (%s) is unreachable: %w (use --force to start anyway)", lane, u, err)
			}
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// checkFallback gates startup (wait=fallbackStartupWait) and reloads (wait=0): PHP is never checked, --force skips it.
func (p *Proxy) checkFallback(cfg *Config, wait time.Duration) error {
	lane, _ := p.effectiveFallback(cfg, nil)
	if p.Force || lane == "php" {
		return nil
	}
	return p.checkFallbackHealth(cfg, lane, wait)
}
