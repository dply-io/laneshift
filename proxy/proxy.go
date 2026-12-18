package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	mrand "math/rand"
	"net"
	"net/http"
	"net/http/httputil"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxShadows = 64

type Proxy struct {
	cfg      atomic.Pointer[Config]
	reporter *Reporter
	logf     func(string, ...any)
	wg       sync.WaitGroup // in-flight shadow replays (for tests / graceful drain)
	shadows  chan struct{}  // one slot per replay in flight
	// Rand returns a float in [0,1); replaceable in tests.
	Rand func() float64

	// Optional pieces, set before serving.
	AccessLog    *AccessLog
	RedisURL     string  // overrides rate_limit.redis in the config
	CachePrefix  *string // overrides rate_limit.prefix and the exported cache.prefix
	RedisPrefix  *string // overrides the exported redis.prefix
	ConsoleToken string  // overrides console.token in the config
	ConsoleLocal bool    // without a token, let local requests into the console (laneshift:dev)
	DownFile     string  // storage/framework/down: while it exists the response cache is left alone

	metrics  *Metrics
	canaries sync.Map // route key -> *canaryTracker

	fb    fallbackState // fallback lane override, counters (fallback.go)
	Force bool          // --force: do not refuse an unreachable fallback lane

	timeouts  Timeouts
	transport *http.Transport
	ctx       context.Context // cancelled on shutdown: closes upgraded tunnels

	lmu      sync.Mutex
	lim      *Limiter
	limKey   string
	limError error
}

func NewProxy(cfg *Config) *Proxy {
	p := &Proxy{shadows: make(chan struct{}, maxShadows), metrics: NewMetrics(), reporter: &Reporter{}, logf: log.Printf, Rand: mrand.Float64, ctx: context.Background()}
	p.cfg.Store(cfg)
	p.SetTimeouts(DefaultTimeouts())
	return p
}

func (p *Proxy) SetConfig(c *Config) { p.cfg.Store(c) }

// SetTimeouts must be called before the proxy serves traffic.
func (p *Proxy) SetTimeouts(t Timeouts) { p.timeouts = t; p.transport = newTransport(t) }

// SetBaseContext ties upgraded tunnels to ctx (cancel = close them, for shutdown).
func (p *Proxy) SetBaseContext(ctx context.Context) { p.ctx = ctx }
func (p *Proxy) baseCtx() context.Context           { return p.ctx }

func newRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// limiter returns the shared Redis limiter, or nil when no Redis is configured.
func (p *Proxy) limiter(cfg *Config) *Limiter {
	// REDIS_URL names the server, so the exported cache database applies to it; rate_limit.redis is used as written.
	url, db := p.RedisURL, cfg.CacheDB
	if url == "" {
		url, db = cfg.RateLimitRedis, nil
	}
	if url == "" {
		return nil
	}
	redisPrefix, prefix := cfg.RedisPrefix, cfg.CachePrefix
	if p.RedisPrefix != nil {
		redisPrefix = *p.RedisPrefix
	}
	switch {
	case p.CachePrefix != nil:
		prefix = *p.CachePrefix
	case cfg.RateLimitPrefix != nil:
		prefix = *cfg.RateLimitPrefix
	}
	prefix = redisPrefix + prefix
	key := url + "\x00" + prefix
	if db != nil {
		key += "\x00" + strconv.Itoa(*db)
	}
	p.lmu.Lock()
	defer p.lmu.Unlock()
	if p.limKey == key {
		return p.lim
	}
	p.limKey, p.lim = key, nil
	rdb, err := ParseRedisURL(url)
	if err != nil {
		p.logf("rate limit disabled: %v", err)
		return nil
	}
	if db != nil {
		rdb.db = *db
	}
	p.lim = NewLimiter(rdb, prefix)
	return p.lim
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// net/http drops the Content-Length of a chunked request before we see it, so a front that framed by that
	// length can't be told apart: close after every chunked request (RFC 9112 6.1).
	// ponytail: honest chunked uploads lose keep-alive too.
	if len(r.TransferEncoding) > 0 {
		w.Header().Set("Connection", "close")
	}
	if r.Method == http.MethodConnect { // no tunnels
		w.Header().Set("Allow", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
		http.Error(w, "laneshift: method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if code := oversized(r); code != 0 {
		http.Error(w, "laneshift: "+strings.ToLower(http.StatusText(code)), code)
		return
	}
	cfg := p.cfg.Load()
	if r.URL.Path == "/__laneshift/health" && r.Header.Get("X-Laneshift-Lane") == "" {
		p.health(cfg, w, r)
		return
	}
	if isConsolePath(r.URL.Path) && r.Header.Get("X-Laneshift-Lane") == "" {
		p.serveConsole(cfg, w, r)
		return
	}
	start := time.Now()
	laneName, route, matched := "php", Route{}, false
	if rt, ok := cfg.MatchPinned(r.Method, r.URL.Path); ok {
		laneName, route, matched = rt.Lane, rt, true
	} else {
		laneName = p.fallbackLane(cfg, r)
		route.Limit, route.Also = rt.Limit, rt.Also // a dirty path can dodge the route but not its limit
	}
	forced := forcedLane(cfg, r) // §31: dev/test only, replaces routing, canary, cache and shadow
	if route.Guarded {
		forced = "" // pins win over the forced lane too (§30); the header is already stripped
	}
	if forced != "" {
		laneName, route, matched = forced, Route{}, false
	}
	var canary bool
	var ct *canaryTracker
	if matched && route.Canary != nil {
		laneName, canary, ct = p.pickCanary(cfg, route, r)
	}
	reqID := r.Header.Get("X-Laneshift-Request-Id")
	if !validRequestID(reqID) {
		reqID = newRequestID()
	}
	tc := newTrace(r.Header)

	rec := &recorder{ResponseWriter: w}
	w = rec
	ent := AccessEntry{RequestID: reqID, TraceID: tc.TraceID, SpanID: tc.SpanID, ParentSpan: tc.Parent,
		Method: r.Method, Path: r.URL.Path, Query: redactQuery(r.URL.RawQuery), Lane: laneName, Route: route.Pattern,
		Remote: clientIP(r), UserAgent: r.UserAgent(), Kind: "http"}
	done, proxied := func(int, time.Duration, bool) {}, false
	failedStatus := 0 // status the lane answered before a failover to PHP (0: it did not answer)
	defer func() {    // deferred so aborted streams (ErrAbortHandler panics) are logged too
		ent.TS = nowStamp(start)
		if ent.Status == 0 {
			ent.Status = rec.status
		}
		if matched {
			p.metrics.hit(route.Key, canary, route.Canary != nil)
		}
		laneStatus := ent.Status
		if ent.Failover != "" { // PHP answered, but the lane that failed owns the error: its 5xx (or 502 when it was unreachable)
			if laneStatus = failedStatus; laneStatus < 500 {
				laneStatus = http.StatusBadGateway
			}
		}
		done(laneStatus, time.Since(start), ent.Kind == "http")
		// a client abort is not the lane's error; a stream the client closed after a good status still counts
		if ct != nil && proxied && (r.Context().Err() == nil || ent.Status < 500) {
			if why := ct.record(canary, ent.Status, route.Canary.Rollback); why != "" {
				p.rolledBack(cfg, route, why)
			}
		}
		ent.Bytes += rec.bytes
		ent.DurationMS = float64(time.Since(start).Microseconds()) / 1000
		p.AccessLog.Write(ent)
	}()

	w.Header().Set("X-Laneshift-Request-Id", reqID)
	w.Header().Set("X-Laneshift-Trace-Id", tc.TraceID)
	w.Header().Set("X-Laneshift-Lane", laneName)
	if forced != "" {
		w.Header().Set("X-Laneshift-Forced", forced)
	}
	if route.Pinned != "" {
		w.Header().Set("X-Laneshift-Pinned", route.Pinned)
	}
	if ct != nil {
		if canary {
			w.Header().Set("X-Laneshift-Canary", "canary")
		} else {
			w.Header().Set("X-Laneshift-Canary", "stable")
		}
	}

	if lim := route.Limit; lim != nil || (matched && cfg.RateLimitDefault != nil) {
		if lim == nil {
			lim = cfg.RateLimitDefault
		}
		if l := p.limiter(cfg); l != nil {
			for _, lim := range []*RateLimit{lim, route.Also} {
				if lim == nil {
					continue
				}
				ctx, cancel := context.WithTimeout(r.Context(), 750*time.Millisecond)
				d, err := l.Hit(ctx, lim, ent.Remote)
				cancel()
				switch {
				case err != nil: // fail open: a Redis outage must not take the site down
					p.logf("rate limit: %v (allowing request)", err)
					ent.Error = "rate limit unavailable: " + err.Error()
				case !d.Allowed:
					d.setHeaders(w.Header())
					w.Header().Set("X-Served-By", "proxy")
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprintf(w, `{"message":"Too Many Attempts.","lane":"proxy","retry_after":%d}`+"\n", d.RetryAfter)
					ent.RateLimited = true
					return
				default:
					d.setHeaders(w.Header())
				}
			}
		}
	}

	var cc *cacheCall
	if matched && route.Cache != nil && !p.down(r.Context(), cfg) {
		var hit *cacheEntry
		cc, hit = p.cacheLookup(cfg, route, r, laneName)
		if hit != nil {
			p.metrics.cache(route.Key, "HIT")
			hit.serve(w, r, "HIT")
			return
		}
	}
	done, proxied = p.metrics.begin(laneName), true

	target := cfg.Lanes[laneName]
	rewrite := func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		if cc != nil && cc.eligible {
			pr.Out.Header.Del("Accept-Encoding") // entries are stored identity-encoded
		}
		pr.Out.Host = pr.In.Host // original request unchanged
		setForwarded(pr)
		pr.Out.Header.Set("X-Laneshift-Lane", laneName)
		pr.Out.Header.Set("X-Laneshift-Request-Id", reqID)
		pr.Out.Header.Set("Traceparent", tc.Header())
	}

	if isUpgrade(r) {
		ent.Kind = "websocket"
		res := p.tunnel(w, r, target, func(pr *httputil.ProxyRequest) {
			setForwarded(pr)
			pr.Out.Header.Set("X-Laneshift-Lane", laneName)
			pr.Out.Header.Set("X-Laneshift-Request-Id", reqID)
			pr.Out.Header.Set("Traceparent", tc.Header())
		})
		ent.Status, ent.Bytes = res.status, res.bytesToClient
		if res.err != nil {
			ent.Error = res.err.Error()
			if res.status >= 500 {
				p.logf("lane %s upgrade: %v", laneName, res.err)
			}
		}
		return
	}

	sse := wantsSSE(r)
	failable := !matched && cfg.FallbackFailover == "php" && laneName != "php" && (r.Method == http.MethodGet || r.Method == http.MethodHead)
	rp := &httputil.ReverseProxy{
		Rewrite:    rewrite,
		Transport:  p.transport,
		BufferPool: copyBuffers,
		ModifyResponse: func(resp *http.Response) error {
			if failable && resp.StatusCode >= 500 {
				failedStatus = resp.StatusCode
				return errFailover
			}
			// the proxy already set these on the client response; a lane that echoes them would make a second value
			for _, h := range []string{"X-Laneshift-Request-Id", "X-Laneshift-Trace-Id", "X-Laneshift-Lane"} {
				resp.Header.Del(h)
			}
			tags := parseTags(resp.Header) // never reaches the client
			if cc != nil {
				p.cacheOnResponse(cc, route.Key, resp, tags)
			}
			// after the cache, which must still see that the lane set a cookie and not store the response
			dropSessionCookies(cfg, laneName, resp.Header)
			if isEventStream(resp.Header) {
				sse, ent.Kind = true, "sse"
				resp.Header.Set("X-Accel-Buffering", "no") // nginx/Caddy in front must not buffer the stream
				if p.timeouts.StreamIdle > 0 {
					resp.Body = newIdleBody(resp.Body, p.timeouts.StreamIdle)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if failable && p.failover(w, r, cfg, laneName, reqID, tc, &ent, err) {
				return
			}
			p.logf("lane %s: %v", laneName, err)
			ent.Error = err.Error()
			if cc != nil && cc.stale != nil {
				p.metrics.cache(route.Key, "STALE")
				cc.stale.serve(w, r, "STALE")
				return
			}
			code := http.StatusBadGateway
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				code = http.StatusGatewayTimeout
			}
			http.Error(w, "laneshift: lane "+laneName+" unavailable", code)
		},
	}
	if sse {
		rp.FlushInterval = -1 // flush every write; never hold an event back
	}

	baseline := ""
	if matched && route.Shadow {
		baseline = shadowBaseline(cfg, route, canary)
	}
	shadow := baseline != "" && baseline != laneName && !sse &&
		(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		cfg.ShadowReport != "" && p.Rand() < cfg.ShadowSample
	if !shadow {
		rp.ServeHTTP(w, r)
		return
	}
	ent.Shadow = true
	hdr := r.Header.Clone()
	hdr.Set("Traceparent", traceContext{TraceID: tc.TraceID, SpanID: randHex(8), Flags: tc.Flags}.Header()) // same trace, own span
	cw := &capture{ResponseWriter: w}
	rp.ServeHTTP(cw, r)
	if r.Context().Err() != nil {
		return // client gone: the primary answer is incomplete, comparing it would report a diff
	}
	select {
	case p.shadows <- struct{}{}:
	default:
		ent.Shadow = false
		return // the baseline lane is behind: skip rather than pile up goroutines
	}
	dur := time.Since(start)
	if cw.status == 0 {
		cw.status = http.StatusOK
	}
	// r.URL / Host stay readable after the handler returns; the shadow only needs those.
	rc := r.Clone(context.Background())
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() { <-p.shadows }()
		p.runShadow(cfg, route, laneName, baseline, rc, reqID, hdr, cw, dur, func(diff bool) {
			p.metrics.shadow(route.Key, diff)
			if ct != nil {
				if why := ct.recordShadow(canary, diff, route.Canary.Rollback); why != "" {
					p.rolledBack(cfg, route, why)
				}
			}
		})
	}()
}

// maxHead is the largest request line plus headers sent on. PHP's built-in server takes 80 KB and drops the
// connection above that, which would read as a failed lane (502).
const maxHead = 64 << 10

// oversized is 414 or 431 for a request head no lane should get, else 0.
func oversized(r *http.Request) int {
	n := len(r.RequestURI)
	if n > maxHead {
		return http.StatusRequestURITooLong
	}
	n += len(r.Host)
	for k, vs := range r.Header {
		for _, v := range vs {
			n += len(k) + len(v) + 4
		}
	}
	if n > maxHead {
		return http.StatusRequestHeaderFieldsTooLarge
	}
	return 0
}

// dropSessionCookies keeps a lane that only reads PHP's sessions from replacing the browser's session: one such
// cookie would log the user out of PHP. Other cookies pass.
func dropSessionCookies(cfg *Config, lane string, h http.Header) {
	if !cfg.ReadOnlySession[lane] {
		return
	}
	kept := slices.DeleteFunc(h.Values("Set-Cookie"), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		name = strings.TrimSpace(name)
		return name == cfg.SessionCookie || name == "XSRF-TOKEN"
	})
	h.Del("Set-Cookie")
	for _, v := range kept {
		h.Add("Set-Cookie", v)
	}
}

type laneHealth struct {
	OK     bool `json:"ok"`
	Status int  `json:"status,omitempty"`
}

func (p *Proxy) health(cfg *Config, w http.ResponseWriter, r *http.Request) {
	client := &http.Client{Timeout: 2 * time.Second}
	res := map[string]laneHealth{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, u := range cfg.Lanes {
		wg.Add(1)
		go func(name string, base string) {
			defer wg.Done()
			h := laneHealth{}
			req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, base+"/__laneshift/health", nil)
			req.Header.Set("X-Laneshift-Lane", name)
			// Laravel Rust and Go answer 400 to a host they do not trust, which the lane's own address is
			if req.Host = cfg.PublicHost; req.Host == "" {
				req.Host = r.Host
			}
			resp, err := client.Do(req)
			if err != nil {
				p.logf("health: lane %s: %v", name, err)
			} else {
				h.Status = resp.StatusCode
				var body struct {
					OK   bool   `json:"ok"`
					Lane string `json:"lane"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&body)
				resp.Body.Close()
				h.OK = resp.StatusCode == 200 && body.OK
			}
			mu.Lock()
			res[name] = h
			mu.Unlock()
		}(name, u.String())
	}
	wg.Wait()
	all := true
	for _, h := range res {
		all = all && h.OK
	}
	w.Header().Set("Content-Type", "application/json")
	if !all {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": all, "lane": "proxy", "lanes": res})
}
