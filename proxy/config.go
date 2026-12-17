package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// rawConfig mirrors storage/laneshift/config.json (export of config/laneshift.php).
type rawConfig struct {
	Lanes map[string]struct {
		URL             string `json:"url"`
		ReadOnlySession bool   `json:"read_only_session"`
	} `json:"lanes"`
	App *struct {
		URL string `json:"url"`
	} `json:"app"`
	Routes []struct {
		Path    string     `json:"path"`
		Lane    string     `json:"lane"`
		Methods []string   `json:"methods"`
		Shadow  bool       `json:"shadow"`
		Limit   *RateLimit `json:"rate_limit"`
		Canary  *Canary    `json:"canary"`
		Cache   *CacheCfg  `json:"cache"`
		Pinned  string     `json:"pinned"` // why a php route is pinned; sent as X-Laneshift-Pinned
	} `json:"routes"`
	FallbackLane     string `json:"fallback_lane"`
	FallbackFailover string `json:"fallback_failover"`
	FallbackCookie   string `json:"fallback_cookie"`
	Shadow           *struct {
		Sample *float64 `json:"sample"`
		Report string   `json:"report"`
	} `json:"shadow"`
	Redis *struct {
		CacheDB *int   `json:"cache_db"`
		Prefix  string `json:"prefix"`
	} `json:"redis"`
	Cache *struct {
		Prefix string `json:"prefix"`
	} `json:"cache"`
	RateLimit *struct {
		Redis   string     `json:"redis"`
		Prefix  *string    `json:"prefix"`
		Default *RateLimit `json:"default"`
	} `json:"rate_limit"`
	Console *struct {
		Token string `json:"token"`
	} `json:"console"`
	AllowForceLane bool `json:"allow_force_lane"`
	Session        *struct {
		Cookie string `json:"cookie"`
	} `json:"session"`
}

type Route struct {
	Pattern string
	re      *regexp.Regexp
	Lane    string
	Methods map[string]bool // empty = any
	Shadow  bool
	Pinned  string     // non-empty: why this route is on php (a pin, or a `pinned` rule)
	Guarded bool       // matched a pin (pins.go): not even the forced lane moves it
	Limit   *RateLimit // nil = inherit RateLimitDefault
	Also    *RateLimit // second bucket a dirty path must pass too (pins.go match)
	Canary  *Canary    // ARCHITECTURE.md §21
	Cache   *CacheCfg  // ARCHITECTURE.md §22
	Key     string     // md5("<METHODS>|<path>"): canary state key and metrics id
}

type Config struct {
	Lanes        map[string]*url.URL // includes "php"
	Routes       []Route
	Pins         []Pin // §30, built-ins + exported
	ShadowSample float64
	// Fallback lane (§29): serves every request no route matches. Failover "php" retries failed GET/HEAD there.
	FallbackLane, FallbackFailover string
	// FallbackCookie (opt-in) names a cookie with which one visitor picks their own fallback lane.
	FallbackCookie string
	ShadowReport   string
	// Edge rate limit (ARCHITECTURE.md §11). Redis/Prefix may also come from
	// --redis/--cache-prefix (or REDIS_URL/CACHE_PREFIX), which win over the file.
	RateLimitRedis string
	// CacheDB is the Redis database of Laravel's cache (export-config); it replaces the one in --redis/REDIS_URL.
	CacheDB *int
	// Laravel's Redis and cache key prefixes (export-config): every key the proxy shares starts with both.
	RedisPrefix, CachePrefix string
	RateLimitPrefix          *string
	RateLimitDefault         *RateLimit
	AllowForceLane           bool   // §31: honour X-Laneshift-Force-Lane from loopback peers (dev/test only)
	SessionCookie            string // exported session.cookie: any name the app chose
	// ReadOnlySession marks lanes whose session and XSRF-TOKEN cookies never reach the browser.
	ReadOnlySession map[string]bool
	PublicHost      string // host of the exported app.url; the health check sends it
	ConsoleToken    string // §23: when set, the console needs `Authorization: Bearer <token>`
	hash            [32]byte
}

const defaultShadowSample = 0.1

// globToRegexp: `*` matches any characters including `/` and newlines (Laravel's `{id}` takes them); everything
// else is literal.
func globToRegexp(glob string) *regexp.Regexp {
	parts := strings.Split(glob, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("(?s)^" + strings.Join(parts, ".*") + "$")
}

func parseLaneURL(name, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("lane %q has invalid url %q", name, raw)
	}
	return u, nil
}

// ParseConfig validates and compiles config JSON. phpDefault is used when the
// config does not define lanes.php.
func ParseConfig(data []byte, phpDefault string) (*Config, error) {
	var rc rawConfig
	if err := json.Unmarshal(data, &rc); err != nil {
		return nil, fmt.Errorf("config json: %w", err)
	}
	pins, err := parsePins(data)
	if err != nil {
		return nil, err
	}
	c := &Config{Lanes: map[string]*url.URL{}, ReadOnlySession: map[string]bool{}, ShadowSample: defaultShadowSample, Pins: pins, hash: sha256.Sum256(data)}
	for name, l := range rc.Lanes {
		u, err := parseLaneURL(name, l.URL)
		if err != nil {
			return nil, err
		}
		c.Lanes[name] = u
		if l.ReadOnlySession {
			c.ReadOnlySession[name] = true
		}
	}
	if _, ok := c.Lanes["php"]; !ok {
		u, err := parseLaneURL("php", phpDefault)
		if err != nil {
			return nil, err
		}
		c.Lanes["php"] = u
	}
	if c.FallbackLane = rc.FallbackLane; c.FallbackLane == "" {
		c.FallbackLane = "php"
	}
	if _, ok := c.Lanes[c.FallbackLane]; !ok {
		return nil, fmt.Errorf("fallback_lane: unknown lane %q", c.FallbackLane)
	}
	if c.FallbackFailover = rc.FallbackFailover; c.FallbackFailover != "" && c.FallbackFailover != "php" {
		return nil, fmt.Errorf("fallback_failover: must be php or empty, got %q", c.FallbackFailover)
	}
	c.FallbackCookie = rc.FallbackCookie
	for i, r := range rc.Routes {
		if r.Path == "" || !strings.HasPrefix(r.Path, "/") && !strings.HasPrefix(r.Path, "*") {
			return nil, fmt.Errorf("route %d: path %q must start with / or *", i, r.Path)
		}
		if _, ok := c.Lanes[r.Lane]; !ok {
			return nil, fmt.Errorf("route %d (%s): unknown lane %q", i, r.Path, r.Lane)
		}
		rt := Route{Pattern: r.Path, re: globToRegexp(r.Path), Lane: r.Lane, Shadow: r.Shadow, Methods: map[string]bool{}}
		if r.Lane == "php" {
			rt.Pinned = r.Pinned
		}
		for _, m := range r.Methods {
			rt.Methods[strings.ToUpper(m)] = true
		}
		if r.Limit != nil {
			if !r.Limit.valid() {
				return nil, fmt.Errorf("route %d (%s): rate_limit needs max > 0 and window > 0", i, r.Path)
			}
			rt.Limit = r.Limit
		}
		var ms []string
		for m := range rt.Methods {
			ms = append(ms, m)
		}
		sort.Strings(ms)
		sum := md5.Sum([]byte(strings.Join(ms, ",") + "|" + r.Path))
		rt.Key = hex.EncodeToString(sum[:])
		if r.Canary != nil {
			if err := r.Canary.validate(c.Lanes, r.Lane); err != nil {
				return nil, fmt.Errorf("route %d (%s): canary: %w", i, r.Path, err)
			}
			rt.Canary = r.Canary
		}
		if r.Cache != nil {
			if err := r.Cache.validate(); err != nil {
				return nil, fmt.Errorf("route %d (%s): cache: %w", i, r.Path, err)
			}
			rt.Cache = r.Cache
		}
		c.Routes = append(c.Routes, rt)
	}
	if rc.Shadow != nil {
		if s := rc.Shadow.Sample; s != nil {
			if *s < 0 || *s > 1 {
				return nil, fmt.Errorf("shadow.sample %v out of range 0..1", *s)
			}
			c.ShadowSample = *s
		}
		c.ShadowReport = rc.Shadow.Report
	}
	if rl := rc.RateLimit; rl != nil {
		if rl.Default != nil && !rl.Default.valid() {
			return nil, fmt.Errorf("rate_limit.default needs max > 0 and window > 0")
		}
		c.RateLimitRedis, c.RateLimitPrefix, c.RateLimitDefault = rl.Redis, rl.Prefix, rl.Default
	}
	if rc.Redis != nil {
		c.CacheDB, c.RedisPrefix = rc.Redis.CacheDB, rc.Redis.Prefix
	}
	if rc.Cache != nil {
		c.CachePrefix = rc.Cache.Prefix
	}
	c.AllowForceLane = rc.AllowForceLane
	if rc.Session != nil {
		c.SessionCookie = rc.Session.Cookie
	}
	if len(c.ReadOnlySession) > 0 && c.SessionCookie == "" {
		return nil, fmt.Errorf("read_only_session needs session.cookie in the config (run laneshift:export-config)")
	}
	if rc.App != nil {
		if u, err := url.Parse(rc.App.URL); err == nil {
			c.PublicHost = u.Host
		}
	}
	if rc.Console != nil {
		c.ConsoleToken = rc.Console.Token
	}
	return c, nil
}

func LoadConfig(path, phpDefault string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data, phpDefault)
}

// allowsMethod: no list means any, and as in Laravel a GET route also answers HEAD.
func allowsMethod(methods map[string]bool, method string) bool {
	m := strings.ToUpper(method)
	return len(methods) == 0 || methods[m] || m == http.MethodHead && methods[http.MethodGet]
}

// Match returns the first matching route; ok=false means the fallback lane.
func (c *Config) Match(method, path string) (Route, bool) {
	for _, r := range c.Routes {
		if !allowsMethod(r.Methods, method) {
			continue
		}
		if r.re.MatchString(path) {
			return r, true
		}
	}
	return Route{}, false
}
