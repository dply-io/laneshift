package laneshift

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

// RateLimiter is Laravel's Illuminate\Cache\RateLimiter on the shared Redis
// cache: same keys (`<cache prefix><key>` and `<key>:timer`), same values,
// same call sequence, so a PHP route and a Go route throttling the same key
// share one counter.
type RateLimiter struct {
	Cache *Cache
	// Now overrides the clock (tests).
	Now func() time.Time
}

// NewRateLimiter wraps a cache (use the store Laravel's `cache.limiter` uses).
func NewRateLimiter(c *Cache) *RateLimiter { return &RateLimiter{Cache: c} }

func (l *RateLimiter) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

var entityName = regexp.MustCompile(`(?i)&([a-z])[a-z]+;`)

// CleanKey is RateLimiter::cleanRateLimiterKey:
// preg_replace('/&([a-z])[a-z]+;/i', '$1', htmlentities($key)).
func CleanKey(key string) string {
	if plainKey(key) { // md5 and sha1 signatures: nothing to encode, so nothing to strip
		return key
	}
	var sb strings.Builder
	for i := 0; i < len(key); {
		r, n := utf8.DecodeRuneInString(key[i:])
		if r == utf8.RuneError && n <= 1 {
			sb.WriteRune(utf8.RuneError) // ENT_SUBSTITUTE
			i++
			continue
		}
		if e, ok := htmlEntities[r]; ok {
			sb.WriteString(e)
		} else {
			sb.WriteString(key[i : i+n])
		}
		i += n
	}
	return entityName.ReplaceAllString(sb.String(), "$1")
}

// plainKey reports a key that htmlentities leaves as it is and that holds no `&`: ASCII without &<>"'.
func plainKey(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= utf8.RuneSelf || c == '&' || c == '<' || c == '>' || c == '"' || c == '\'' {
			return false
		}
	}
	return true
}

// decaySecs keeps decay to whole seconds as Laravel has them: <= 0 stays 0 (nothing is kept).
func decaySecs(d time.Duration) time.Duration {
	switch {
	case d <= 0:
		return 0
	case d < time.Second:
		return time.Second
	}
	return d
}

// Hit increments the counter (RateLimiter::hit) and returns the new count.
func (l *RateLimiter) Hit(ctx context.Context, key string, decay time.Duration) (int64, error) {
	return l.Increment(ctx, key, decay, 1)
}

// Increment is RateLimiter::increment: add the timer, add the counter, INCRBY,
// and re-put the counter with a ttl when the counter existed without one.
func (l *RateLimiter) Increment(ctx context.Context, key string, decay time.Duration, amount int64) (int64, error) {
	key = CleanKey(key)
	decay = decaySecs(decay)
	// One round trip for the three commands Laravel sends one after another. Not MULTI: the same commands,
	// in the same order, with nothing made atomic that was not.
	ttl := time.Duration(math.Floor(decay.Seconds())) * time.Second // as Add and Put round it
	name := l.Cache.Prefix + key
	pipe := l.Cache.rdb.Pipeline()
	var add *redis.BoolCmd
	if ttl > 0 { // as Cache::add, which stores nothing for no time at all
		pipe.SetNX(ctx, name+":timer", strconv.FormatInt(l.now().Add(decay).Unix(), 10), ttl)
		add = pipe.SetNX(ctx, name, "0", ttl)
	}
	incr := pipe.IncrBy(ctx, name, amount)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	added, hits := add != nil && add.Val(), incr.Val()
	if !added && hits == amount {
		if err := l.Cache.Put(ctx, key, amount, decay); err != nil {
			return 0, err
		}
	}
	return hits, nil
}

// Decrement is RateLimiter::decrement.
func (l *RateLimiter) Decrement(ctx context.Context, key string, decay time.Duration, amount int64) (int64, error) {
	return l.Increment(ctx, key, decay, -amount)
}

// Attempts is RateLimiter::attempts (0 when unset).
func (l *RateLimiter) Attempts(ctx context.Context, key string) (int64, error) {
	v, ok, err := l.Cache.Get(ctx, CleanKey(key))
	if err != nil || !ok {
		return 0, err
	}
	switch x := v.(type) {
	case int64:
		return x, nil
	case float64:
		return int64(x), nil
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n, nil
	}
	return 0, nil
}

// TooManyAttempts is RateLimiter::tooManyAttempts, including its side effect:
// an exhausted counter whose timer is gone is reset.
func (l *RateLimiter) TooManyAttempts(ctx context.Context, key string, max int64) (bool, error) {
	n, err := l.Attempts(ctx, key)
	if err != nil || n < max {
		return false, err
	}
	has, err := l.Cache.Has(ctx, CleanKey(key)+":timer")
	if err != nil {
		return false, err
	}
	if has {
		return true, nil
	}
	return false, l.ResetAttempts(ctx, key)
}

// ResetAttempts forgets the counter.
func (l *RateLimiter) ResetAttempts(ctx context.Context, key string) error {
	_, err := l.Cache.Forget(ctx, CleanKey(key))
	return err
}

// Remaining is RateLimiter::remaining (also RetriesLeft).
func (l *RateLimiter) Remaining(ctx context.Context, key string, max int64) (int64, error) {
	// Laravel cleans the key, then Attempts cleans it again: a key that changes when cleaned reads another counter.
	n, err := l.Attempts(ctx, CleanKey(key))
	if n > max {
		return 0, err
	}
	return max - n, err
}

// RetriesLeft is an alias of Remaining, as in Laravel.
func (l *RateLimiter) RetriesLeft(ctx context.Context, key string, max int64) (int64, error) {
	return l.Remaining(ctx, key, max)
}

// Clear drops the counter and the lockout timer.
func (l *RateLimiter) Clear(ctx context.Context, key string) error {
	if err := l.ResetAttempts(ctx, key); err != nil {
		return err
	}
	_, err := l.Cache.Forget(ctx, CleanKey(key)+":timer")
	return err
}

// AvailableIn is the number of seconds until the key is usable again.
func (l *RateLimiter) AvailableIn(ctx context.Context, key string) (int64, error) {
	v, ok, err := l.Cache.Get(ctx, CleanKey(key)+":timer")
	if err != nil || !ok {
		return 0, err
	}
	var ts int64
	switch x := v.(type) {
	case int64:
		ts = x
	case float64:
		ts = int64(x)
	}
	if d := ts - l.now().Unix(); d > 0 {
		return d, nil
	}
	return 0, nil
}

// Attempt runs fn unless the key is exhausted; it counts a hit after fn
// returns without error (RateLimiter::attempt). ran=false means throttled.
func (l *RateLimiter) Attempt(ctx context.Context, key string, max int64, decay time.Duration, fn func() error) (ran bool, err error) {
	limited, err := l.TooManyAttempts(ctx, key, max)
	if err != nil || limited {
		return false, err
	}
	if err := fn(); err != nil {
		return true, err
	}
	_, err = l.Hit(ctx, key, decay)
	return true, err
}

// ---- limits and keys as ThrottleRequests builds them ----

// Limit mirrors Illuminate\Cache\RateLimiting\Limit.
type Limit struct {
	Key   string
	Max   int64
	Decay time.Duration
}

// PerSecond, PerMinute, PerMinutes, PerHour and PerDay mirror the Limit constructors.
func PerSecond(max int64) Limit { return Limit{Max: max, Decay: time.Second} }

// PerMinute allows max hits per minute.
func PerMinute(max int64) Limit { return Limit{Max: max, Decay: time.Minute} }

// PerMinutes allows max hits per n minutes.
func PerMinutes(n int, max int64) Limit {
	return Limit{Max: max, Decay: time.Duration(n) * time.Minute}
}

// PerHour allows max hits per hour.
func PerHour(max int64) Limit { return Limit{Max: max, Decay: time.Hour} }

// PerDay allows max hits per day.
func PerDay(max int64) Limit { return Limit{Max: max, Decay: 24 * time.Hour} }

// By sets the limit key (Limit::by).
func (l Limit) By(key string) Limit { l.Key = key; return l }

func hexSum(b []byte) string { return hex.EncodeToString(b) }

// NamedKey is the cache key ThrottleRequests uses for RateLimiter::for($name)
// limiters: md5($name . $limit->key).
func NamedKey(name, limitKey string) string {
	h := md5.Sum([]byte(name + limitKey))
	return hexSum(h[:])
}

// UserSignature is the key for `throttle:60,1` on an authenticated request:
// sha1($user->getAuthIdentifier()).
func UserSignature(id string) string {
	h := sha1.Sum([]byte(id))
	return hexSum(h[:])
}

// IPSignature is the key for `throttle:60,1` on a guest request:
// sha1($route->getDomain().'|'.$request->ip()). domain is "" for routes without one.
func IPSignature(domain, ip string) string {
	h := sha1.Sum([]byte(domain + "|" + ip))
	return hexSum(h[:])
}

// TrustedProxies lists the peers whose X-Forwarded-For header is believed (Laravel's TrustProxies).
// Lanes bind to 127.0.0.1 behind the laneshift proxy, so loopback is trusted by default;
// call SetTrustedProxies with CIDRs or IPs for anything else.
var trustedProxies = mustCIDRs("127.0.0.0/8", "::1/128")

func mustCIDRs(in ...string) []*net.IPNet {
	n, err := parseCIDRs(in)
	if err != nil {
		panic(err)
	}
	return n
}

func parseCIDRs(in []string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, c := range in {
		if !strings.Contains(c, "/") {
			if strings.Contains(c, ":") {
				c += "/128"
			} else {
				c += "/32"
			}
		}
		_, n, err := net.ParseCIDR(strings.TrimSpace(c))
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// trustPeer is the "*" entry: whoever connects is a proxy (TrustProxies::at('*')).
var trustPeer bool

// SetTrustedProxies replaces the trusted proxy list (IPs or CIDRs; "*" trusts the direct peer, for a lane only a
// proxy can reach). LANESHIFT_TRUSTED_PROXIES (comma separated) calls it when the config loads. Call it at
// startup, before serving.
func SetTrustedProxies(cidrs ...string) error {
	var list []string
	peer := false
	for _, c := range cidrs {
		if c = strings.TrimSpace(c); c == "*" {
			peer = true
		} else if c != "" {
			list = append(list, c)
		}
	}
	n, err := parseCIDRs(list)
	if err != nil {
		return err
	}
	trustedProxies, trustPeer = n, peer
	return nil
}

func isTrusted(ip net.IP) bool {
	for _, n := range trustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP is the caller's address. X-Forwarded-For is only read when the peer is a trusted
// proxy, and then the right-most hop that is not itself a trusted proxy wins, so a client
// cannot pick its own rate-limit key by sending the header.
func ClientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if h, _, err := net.SplitHostPort(peer); err == nil {
		peer = h
	}
	pip := net.ParseIP(peer)
	if pip == nil || !(trustPeer || isTrusted(pip)) {
		return peer
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h := strings.TrimSpace(hops[i])
		ip := net.ParseIP(h)
		if ip == nil {
			break // malformed entry: stop trusting the chain
		}
		if !isTrusted(ip) {
			return h
		}
	}
	return peer
}

// Throttle is the ThrottleRequests middleware for a named limiter: resolve
// returns the limits for the request (several limits all apply). Keys are
// md5(name + limit.Key) like Laravel, so `throttle:name` in PHP and here share counters.
// Responses carry X-RateLimit-Limit/Remaining; a throttled request gets 429 with
// Retry-After and X-RateLimit-Reset, as Laravel sends.
func (l *RateLimiter) Throttle(name string, resolve func(r *http.Request) []Limit) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limits := resolve(r)
			keys := make([]string, len(limits))
			ctx := r.Context()
			for i, lim := range limits {
				keys[i] = NamedKey(name, lim.Key)
				limited, err := l.TooManyAttempts(ctx, keys[i], lim.Max)
				if err != nil {
					http.Error(w, "rate limiter store error", http.StatusInternalServerError)
					return
				}
				if limited {
					retry, _ := l.AvailableIn(ctx, keys[i])
					h := w.Header()
					h.Set("X-RateLimit-Limit", strconv.FormatInt(lim.Max, 10))
					h.Set("X-RateLimit-Remaining", "0")
					h.Set("Retry-After", strconv.FormatInt(retry, 10))
					h.Set("X-RateLimit-Reset", strconv.FormatInt(l.now().Unix()+retry, 10))
					http.Error(w, "Too Many Attempts.", http.StatusTooManyRequests)
					return
				}
			}
			for i, lim := range limits {
				if _, err := l.Hit(ctx, keys[i], lim.Decay); err != nil {
					http.Error(w, "rate limiter store error", http.StatusInternalServerError)
					return
				}
			}
			// Headers are set before the handler writes, so compute remaining from the hit result.
			for i, lim := range limits {
				rem, _ := l.Remaining(ctx, keys[i], lim.Max)
				// Laravel keeps the smallest remaining when several limits apply.
				if cur := w.Header().Get("X-RateLimit-Remaining"); cur != "" {
					if c, _ := strconv.ParseInt(cur, 10, 64); c <= rem {
						continue
					}
				}
				w.Header().Set("X-RateLimit-Limit", strconv.FormatInt(lim.Max, 10))
				w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(rem, 10))
			}
			next.ServeHTTP(w, r)
		})
	}
}
