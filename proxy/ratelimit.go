package main

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RateLimit is the per-route (or default) limit from the route map:
//
//	"rate_limit": {"max": 60, "window": 60, "name": "api"}
type RateLimit struct {
	Max    int    `json:"max"`
	Window int    `json:"window"` // seconds (Laravel's "decay")
	Name   string `json:"name"`   // optional: named limiter, key = md5(name + ip)
}

func (l *RateLimit) valid() bool { return l != nil && l.Max > 0 && l.Window > 0 }

// hitScript is Laravel's RateLimiter in one atomic step against the same keys:
//
//	tooManyAttempts: attempts(key) >= max && has(key:timer)  (else resetAttempts)
//	hit:             add(key:timer, availableAt, decay); add(key, 0, decay); increment(key)
//
// Values are raw integers, exactly what Illuminate\Cache\RedisStore writes for ints,
// so PHP's RateLimiter / throttle middleware and the proxy share one counter.
// Returns {allowed(0|1), hits, secondsUntilReset, resetAtUnix}.
const hitScript = `
local max, decay, now = tonumber(ARGV[1]), tonumber(ARGV[2]), tonumber(ARGV[3])
local attempts = tonumber(redis.call('GET', KEYS[1]) or '0') or 0
if attempts >= max then
  local t = redis.call('GET', KEYS[2])
  if t then
    local at = tonumber(t) or (now + decay)
    return {0, attempts, math.max(at - now, 1), at}
  end
  redis.call('DEL', KEYS[1])
end
redis.call('SET', KEYS[2], now + decay, 'EX', decay, 'NX')
local added = redis.call('SET', KEYS[1], 0, 'EX', decay, 'NX')
local hits = redis.call('INCR', KEYS[1])
if (not added) and hits == 1 then redis.call('SET', KEYS[1], 1, 'EX', decay) end
local at = tonumber(redis.call('GET', KEYS[2]) or '') or (now + decay)
return {1, hits, math.max(at - now, 0), at}
`

type Limiter struct {
	rdb    *RedisClient
	Prefix string // CACHE_PREFIX, e.g. "laravel-cache-"
	now    func() time.Time
}

func NewLimiter(rdb *RedisClient, prefix string) *Limiter {
	return &Limiter{rdb: rdb, Prefix: prefix, now: time.Now}
}

// LimitKey is the cache key (without prefix) Laravel would use for this client:
// throttle:N,M  -> sha1(domain|ip)  (domain is empty for plain routes)
// named limiter -> md5(name . ip)
func LimitKey(l *RateLimit, ip string) string {
	if l.Name != "" {
		h := md5.Sum([]byte(l.Name + ip))
		return hex.EncodeToString(h[:])
	}
	h := sha1.Sum([]byte("|" + ip))
	return hex.EncodeToString(h[:])
}

type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter int   // seconds, meaningful when !Allowed
	ResetAt    int64 // unix
}

func (lm *Limiter) Hit(ctx context.Context, l *RateLimit, ip string) (Decision, error) {
	key := lm.Prefix + LimitKey(l, ip)
	v, err := lm.rdb.Do(ctx, "EVAL", hitScript, 2, key, key+":timer", l.Max, l.Window, lm.now().Unix())
	if err != nil {
		return Decision{}, err
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != 4 {
		return Decision{}, fmt.Errorf("ratelimit: unexpected script reply %v", v)
	}
	n := func(i int) int64 { x, _ := arr[i].(int64); return x }
	d := Decision{Allowed: n(0) == 1, Limit: l.Max, ResetAt: n(3)}
	if d.Remaining = l.Max - int(n(1)); d.Remaining < 0 {
		d.Remaining = 0
	}
	if !d.Allowed {
		d.RetryAfter = int(n(2))
	}
	return d, nil
}

// clientIP is the TCP peer. A loopback peer is a front on this machine (Paddock, Caddy), so there the last
// X-Forwarded-For hop, the one that front added, is the visitor.
func clientIP(r *http.Request) string {
	if v := r.Header.Values("X-Forwarded-For"); len(v) > 0 && isLoopback(r) {
		hops := strings.Split(v[len(v)-1], ",")
		if ip := net.ParseIP(strings.TrimSpace(hops[len(hops)-1])); ip != nil {
			return ip.String()
		}
	}
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (d Decision) setHeaders(h http.Header) {
	h.Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(d.Remaining))
	if !d.Allowed {
		h.Set("Retry-After", strconv.Itoa(d.RetryAfter))
		h.Set("X-RateLimit-Reset", strconv.FormatInt(d.ResetAt, 10))
	}
}
