package main

import (
	"context"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Canary is the route option from ARCHITECTURE.md §21. The route's own `lane` is the
// stable lane; `percent`% of traffic goes to Canary.Lane instead.
type Canary struct {
	Percent  int       `json:"percent"`
	Lane     string    `json:"lane"`
	Sticky   string    `json:"sticky"` // session (default) | ip | none | header:<Name> | cookie:<name>
	Rollback *Rollback `json:"rollback"`

	by, byName string // set by validate: "header" or "cookie", and its name
}

// httpToken is the RFC 9110 token set: what a header or cookie name may be made of.
func httpToken(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// Rollback thresholds. Rates are fractions (0.05 = 5%). A criterion that is absent is not enforced.
type Rollback struct {
	MaxErrorRate  *float64 `json:"max_error_rate"`
	MaxDiffRate   *float64 `json:"max_diff_rate"`
	MinRequests   int      `json:"min_requests"`   // default 20
	WindowSeconds int      `json:"window_seconds"` // default 60
}

func (r *Rollback) minRequests() int {
	if r == nil || r.MinRequests <= 0 {
		return 20
	}
	return r.MinRequests
}

func (r *Rollback) window() int {
	if r == nil || r.WindowSeconds <= 0 {
		return 60
	}
	if r.WindowSeconds > 3600 {
		return 3600
	}
	return r.WindowSeconds
}

func (c *Canary) validate(lanes map[string]*url.URL, stable string) error {
	if c.Percent < 0 || c.Percent > 100 {
		return fmt.Errorf("percent %d out of range 0..100", c.Percent)
	}
	if _, ok := lanes[c.Lane]; !ok {
		return fmt.Errorf("unknown lane %q", c.Lane)
	}
	if c.Lane == stable {
		return fmt.Errorf("lane %q is the route's own lane", c.Lane)
	}
	switch c.Sticky {
	case "":
		c.Sticky = "session"
	case "session", "ip", "none":
	default:
		kind, name, ok := strings.Cut(c.Sticky, ":")
		if !ok || (kind != "header" && kind != "cookie") || !httpToken(name) {
			return fmt.Errorf(`sticky %q must be "session", "ip", "none", "header:<Name>" or "cookie:<name>"`, c.Sticky)
		}
		c.by, c.byName = kind, name
	}
	if r := c.Rollback; r != nil {
		for name, v := range map[string]*float64{"max_error_rate": r.MaxErrorRate, "max_diff_rate": r.MaxDiffRate} {
			if v != nil && (*v < 0 || *v > 1) {
				return fmt.Errorf("rollback.%s %v out of range 0..1 (a fraction)", name, *v)
			}
		}
	}
	return nil
}

// canaryBucket is the §21 bucket: crc32(key) % 100 (IEEE, same as PHP's crc32()).
func canaryBucket(key string) int { return int(crc32.ChecksumIEEE([]byte(key)) % 100) }

// stickyKey returns the value that pins a client to a side, "" when there is none.
func stickyKey(r *http.Request, c *Canary) string {
	mode := c.Sticky
	switch c.by {
	case "header":
		if v := strings.TrimSpace(r.Header.Get(c.byName)); v != "" {
			return v
		}
		mode = "session" // no value on this request: behave as the default
	case "cookie":
		if ck, err := r.Cookie(c.byName); err == nil && ck.Value != "" {
			return ck.Value
		}
		mode = "session"
	}
	switch mode {
	case "session":
		if c, err := r.Cookie("laravel_session"); err == nil && c.Value != "" {
			return c.Value
		}
		// Apps with SESSION_COOKIE or an app-name prefix: the first *_session or *-session cookie.
		for _, c := range r.Cookies() {
			if isSessionCookie(c.Name) && c.Value != "" {
				return c.Value
			}
		}
		return clientIP(r) // first visit has no cookie yet: fall back to the IP
	case "ip":
		return clientIP(r)
	}
	return ""
}

type canaryBucketSecond struct {
	sec                           int64
	total, errs, shadow, shadowOK int
}

// canaryTracker is the live state of one canary route. It survives config reloads (keyed by route key).
type canaryTracker struct {
	key string

	mu         sync.Mutex
	init       bool
	cfgPercent int  // percent in the config file as last seen
	percent    int  // effective
	live       bool // percent comes from the Redis hash
	localRB    bool // rolled back by this proxy and not (yet) confirmed by Redis
	rbSeq      int  // bumped when a rollback happens and again when it is persisted; older fetches are stale
	rolledBack string
	reason     string
	updatedAt  string
	fetched    time.Time
	fetching   bool
	canaryReqs uint64
	stableReqs uint64
	win        []canaryBucketSecond
	winSecs    int
	now        func() time.Time
}

func (ct *canaryTracker) nowT() time.Time {
	if ct.now != nil {
		return ct.now()
	}
	return time.Now()
}

func (ct *canaryTracker) resetWindowLocked() { ct.win = nil }

// seen is called each request with the route's config; it adopts config edits.
func (ct *canaryTracker) seen(c *Canary) {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	ct.winSecs = c.Rollback.window()
	if ct.init && ct.cfgPercent == c.Percent {
		return
	}
	edited := ct.init
	ct.init, ct.cfgPercent = true, c.Percent
	if edited {
		ct.localRB = false // an edited config wins over a local, unpersisted rollback
	}
	if !ct.live && !ct.localRB {
		ct.percent = c.Percent
	}
}

func (ct *canaryTracker) effective() int {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return ct.percent
}

// apply installs the Redis hash (empty = no live state: the config percent applies).
func (ct *canaryTracker) apply(h map[string]string, seq int) {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if seq != ct.rbSeq {
		return // read before a rollback was decided or written: it would resurrect the old percent
	}
	ct.fetched = ct.nowT()
	if n, err := strconv.Atoi(strings.TrimSpace(h["percent"])); err == nil && n >= 0 && n <= 100 {
		if n != ct.percent {
			ct.resetWindowLocked() // a new percent starts a fresh judgement
		}
		ct.percent, ct.live, ct.localRB = n, true, false
		ct.rolledBack, ct.reason, ct.updatedAt = h["rolled_back_at"], h["reason"], h["updated_at"]
		return
	}
	ct.live = false
	if !ct.localRB { // a rollback Redis never stored (outage, flush) stays until the config changes
		ct.percent, ct.rolledBack, ct.reason = ct.cfgPercent, "", ""
	}
}

func (ct *canaryTracker) seq() int {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return ct.rbSeq
}

func (ct *canaryTracker) persisted() {
	ct.mu.Lock()
	ct.rbSeq++
	ct.mu.Unlock()
}

func (ct *canaryTracker) due(every time.Duration) bool {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if ct.fetching || ct.nowT().Sub(ct.fetched) < every {
		return false
	}
	ct.fetching = true
	return true
}

func (ct *canaryTracker) doneFetch() {
	ct.mu.Lock()
	ct.fetching = false
	if ct.fetched.IsZero() || ct.nowT().Sub(ct.fetched) >= time.Second {
		ct.fetched = ct.nowT() // failed fetch: retry after the interval, do not hammer Redis
	}
	ct.mu.Unlock()
}

func (ct *canaryTracker) bucketLocked() *canaryBucketSecond {
	sec := ct.nowT().Unix()
	if n := len(ct.win); n > 0 && ct.win[n-1].sec == sec {
		return &ct.win[n-1]
	}
	ct.win = append(ct.win, canaryBucketSecond{sec: sec})
	cut := sec - int64(ct.winSecs)
	i := 0
	for i < len(ct.win)-1 && ct.win[i].sec <= cut {
		i++
	}
	ct.win = ct.win[i:]
	return &ct.win[len(ct.win)-1]
}

func (ct *canaryTracker) sums() (total, errs, shadow, diffs int) {
	cut := ct.nowT().Unix() - int64(ct.winSecs)
	for _, b := range ct.win {
		if b.sec > cut {
			total, errs, shadow, diffs = total+b.total, errs+b.errs, shadow+b.shadow, diffs+b.shadow-b.shadowOK
		}
	}
	return
}

// judge returns a reason when a threshold is exceeded.
func (ct *canaryTracker) judgeLocked(rb *Rollback) string {
	if rb == nil || ct.percent <= 0 {
		return ""
	}
	total, errs, shadow, diffs := ct.sums()
	min := rb.minRequests()
	if rb.MaxErrorRate != nil && total >= min {
		if rate := float64(errs) / float64(total); rate > *rb.MaxErrorRate {
			return fmt.Sprintf("5xx rate %.1f%% > %.1f%% (%d of %d canary requests in %ds)", rate*100, *rb.MaxErrorRate*100, errs, total, ct.winSecs)
		}
	}
	if rb.MaxDiffRate != nil && shadow >= min {
		if rate := float64(diffs) / float64(shadow); rate > *rb.MaxDiffRate {
			return fmt.Sprintf("shadow diff rate %.1f%% > %.1f%% (%d of %d shadowed in %ds)", rate*100, *rb.MaxDiffRate*100, diffs, shadow, ct.winSecs)
		}
	}
	return ""
}

// record notes one finished request; it returns a reason if the canary must roll back now.
func (ct *canaryTracker) record(canary bool, status int, rb *Rollback) string {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if !canary {
		ct.stableReqs++
		return ""
	}
	ct.canaryReqs++
	b := ct.bucketLocked()
	b.total++
	if status >= 500 {
		b.errs++
	}
	return ct.rollbackLocked(rb)
}

func (ct *canaryTracker) recordShadow(canary, diff bool, rb *Rollback) string {
	if !canary {
		return ""
	}
	ct.mu.Lock()
	defer ct.mu.Unlock()
	b := ct.bucketLocked()
	b.shadow++
	if !diff {
		b.shadowOK++
	}
	return ct.rollbackLocked(rb)
}

func (ct *canaryTracker) rollbackLocked(rb *Rollback) string {
	reason := ct.judgeLocked(rb)
	if reason == "" {
		return ""
	}
	now := ct.nowT().UTC().Format(time.RFC3339)
	ct.percent, ct.localRB = 0, true
	ct.rbSeq++
	ct.rolledBack, ct.reason, ct.updatedAt = now, reason, now
	ct.resetWindowLocked()
	return reason
}

// canaryView is the per-route state shown in /__laneshift/stats.
type canaryView struct {
	Percent      int      `json:"percent"`
	ConfigPct    int      `json:"config_percent"`
	Lane         string   `json:"lane"`
	Stable       string   `json:"stable"`
	Sticky       string   `json:"sticky"`
	RolledBack   bool     `json:"rolled_back"`
	RolledBackAt string   `json:"rolled_back_at,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	CanaryReqs   uint64   `json:"canary_requests"`
	StableReqs   uint64   `json:"stable_requests"`
	WindowReqs   int      `json:"window_requests"`
	ErrorRate    float64  `json:"error_rate"`
	DiffRate     *float64 `json:"diff_rate"`
	MaxErrorRate *float64 `json:"max_error_rate"`
	MaxDiffRate  *float64 `json:"max_diff_rate"`
}

func (ct *canaryTracker) view(rt Route) *canaryView {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	total, errs, shadow, diffs := ct.sums()
	v := &canaryView{Percent: ct.percent, ConfigPct: ct.cfgPercent, Lane: rt.Canary.Lane, Stable: rt.Lane, Sticky: rt.Canary.Sticky,
		RolledBack: ct.rolledBack != "" && ct.percent == 0, RolledBackAt: ct.rolledBack, Reason: ct.reason,
		CanaryReqs: ct.canaryReqs, StableReqs: ct.stableReqs, WindowReqs: total}
	if total > 0 {
		v.ErrorRate = float64(errs) / float64(total)
	}
	if shadow > 0 {
		d := float64(diffs) / float64(shadow)
		v.DiffRate = &d
	}
	if rb := rt.Canary.Rollback; rb != nil {
		v.MaxErrorRate, v.MaxDiffRate = rb.MaxErrorRate, rb.MaxDiffRate
	}
	return v
}

// ---- Redis side -------------------------------------------------------------------------------

func canaryRedisKey(prefix, routeKey string) string { return prefix + "laneshift:canary:" + routeKey }

func (p *Proxy) canaryTracker(rt Route) *canaryTracker {
	if v, ok := p.canaries.Load(rt.Key); ok {
		return v.(*canaryTracker)
	}
	v, _ := p.canaries.LoadOrStore(rt.Key, &canaryTracker{key: rt.Key})
	return v.(*canaryTracker)
}

var canaryRefresh = 2 * time.Second // a var so tests can shorten it

// pickCanary chooses the lane for a canary route and refreshes the live state from Redis (at most every 2s).
func (p *Proxy) pickCanary(cfg *Config, rt Route, r *http.Request) (lane string, canary bool, ct *canaryTracker) {
	ct = p.canaryTracker(rt)
	ct.seen(rt.Canary)
	if lm := p.limiter(cfg); lm != nil && ct.due(canaryRefresh) {
		first := ct.fetchedZero()
		seq := ct.seq()
		fetch := func() {
			defer ct.doneFetch()
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			defer cancel()
			v, err := lm.rdb.Do(ctx, "HGETALL", canaryRedisKey(lm.Prefix, rt.Key))
			if err != nil {
				p.logf("canary state: %v (using last known)", err)
				return
			}
			h := map[string]string{}
			if arr, ok := v.([]any); ok {
				for i := 0; i+1 < len(arr); i += 2 {
					k, _ := arr[i].(string)
					s, _ := arr[i+1].(string)
					h[k] = s
				}
			}
			ct.apply(h, seq)
		}
		if first {
			fetch() // the very first request waits so a live 0% is honoured from the start
		} else {
			go fetch()
		}
	}
	pct := ct.effective()
	var in bool
	switch {
	case pct <= 0:
	case pct >= 100:
		in = true
	case rt.Canary.Sticky == "none":
		in = p.Rand()*100 < float64(pct)
	default:
		in = canaryBucket(stickyKey(r, rt.Canary)) < pct
	}
	if in {
		return rt.Canary.Lane, true, ct
	}
	return rt.Lane, false, ct
}

func (ct *canaryTracker) fetchedZero() bool {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	return ct.fetched.IsZero()
}

// rolledBack persists an automatic rollback (percent 0 wins over the config) and logs an event.
func (p *Proxy) rolledBack(cfg *Config, rt Route, reason string) {
	p.logf("canary %s -> %s rolled back: %s", rt.Pattern, rt.Canary.Lane, reason)
	p.metrics.event("rollback", rt.Pattern, reason)
	lm := p.limiter(cfg)
	if lm == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, err := lm.rdb.Do(ctx, "HSET", canaryRedisKey(lm.Prefix, rt.Key),
			"percent", 0, "rolled_back_at", now, "reason", reason, "updated_at", now)
		if err != nil {
			p.logf("canary rollback not persisted: %v", err)
		}
		p.canaryTracker(rt).persisted()
	}()
}
