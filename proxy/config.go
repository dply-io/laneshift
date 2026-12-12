package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// rawConfig mirrors storage/laneshift/config.json (export of config/laneshift.php).
type rawConfig struct {
	Lanes map[string]struct {
		URL string `json:"url"`
	} `json:"lanes"`
	Routes []struct {
		Path       string     `json:"path"`
		Lane       string     `json:"lane"`
		Methods    []string   `json:"methods"`
		Shadow     bool       `json:"shadow"`
		ShadowLane string     `json:"shadow_lane"`
		Limit      *RateLimit `json:"rate_limit"`
		Canary     *Canary    `json:"canary"`
		Cache      *CacheCfg  `json:"cache"`
		Pinned     string     `json:"pinned"` // why an origin route is pinned; sent as X-Laneshift-Pinned
	} `json:"routes"`
	Origin           string `json:"origin"`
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
}

type Route struct {
	Pattern string
	re      *regexp.Regexp
	Lane    string
	Methods map[string]bool // empty = any
	Shadow  bool
	// ShadowLane is the lane shadow replays are compared against; empty = the origin.
	ShadowLane string
	Pinned     string     // non-empty: why this route is on the origin (a pin, or a `pinned` rule)
	Guarded    bool       // matched a pin (pins.go): not even the forced lane moves it
	Limit      *RateLimit // nil = inherit RateLimitDefault
	Canary     *Canary    // ARCHITECTURE.md §21
	Cache      *CacheCfg  // ARCHITECTURE.md §22
	Key        string     // md5("<METHODS>|<path>"): canary state key and metrics id
}

type Config struct {
	Lanes        map[string]*url.URL // includes Origin
	Origin       string              // the host app: owns sessions/auth, serves pins and unmoved routes
	Routes       []Route
	Pins         []Pin // §30, built-ins + exported
	ShadowSample float64
	// Fallback lane (§29): serves every request no route matches. FallbackFailover names the lane that retries its failed GET/HEAD.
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
	ConsoleToken             string // §23: when set, the console needs `Authorization: Bearer <token>`
	hash                     [32]byte
}

const defaultShadowSample = 0.1

// globToRegexp: `*` matches any characters including `/`; everything else is literal.
func globToRegexp(glob string) *regexp.Regexp {
	parts := strings.Split(glob, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*") + "$")
}

func parseLaneURL(name, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("lane %q has invalid url %q", name, raw)
	}
	return u, nil
}

// ParseConfig validates and compiles config JSON. originURL is used when the
// config does not define a lane for the origin ("php" unless `origin` says otherwise).
func ParseConfig(data []byte, originURL string) (*Config, error) {
	var rc rawConfig
	if err := json.Unmarshal(data, &rc); err != nil {
		return nil, fmt.Errorf("config json: %w", err)
	}
	pins, err := parsePins(data)
	if err != nil {
		return nil, err
	}
	c := &Config{Lanes: map[string]*url.URL{}, ShadowSample: defaultShadowSample, Pins: pins, hash: sha256.Sum256(data)}
	for name, l := range rc.Lanes {
		u, err := parseLaneURL(name, l.URL)
		if err != nil {
			return nil, err
		}
		c.Lanes[name] = u
	}
	if c.Origin = rc.Origin; c.Origin == "" {
		c.Origin = "php"
	}
	if _, ok := c.Lanes[c.Origin]; !ok {
		u, err := parseLaneURL(c.Origin, originURL)
		if err != nil {
			return nil, err
		}
		c.Lanes[c.Origin] = u
	}
	if c.FallbackLane = rc.FallbackLane; c.FallbackLane == "" {
		c.FallbackLane = c.Origin
	}
	if _, ok := c.Lanes[c.FallbackLane]; !ok {
		return nil, fmt.Errorf("fallback_lane: unknown lane %q", c.FallbackLane)
	}
	if c.FallbackFailover = rc.FallbackFailover; c.FallbackFailover != "" && c.Lanes[c.FallbackFailover] == nil {
		return nil, fmt.Errorf("fallback_failover: unknown lane %q", c.FallbackFailover)
	}
	c.FallbackCookie = rc.FallbackCookie
	for i, r := range rc.Routes {
		if r.Path == "" || !strings.HasPrefix(r.Path, "/") && !strings.HasPrefix(r.Path, "*") {
			return nil, fmt.Errorf("route %d: path %q must start with / or *", i, r.Path)
		}
		if _, ok := c.Lanes[r.Lane]; !ok {
			return nil, fmt.Errorf("route %d (%s): unknown lane %q", i, r.Path, r.Lane)
		}
		if r.ShadowLane != "" && c.Lanes[r.ShadowLane] == nil {
			return nil, fmt.Errorf("route %d (%s): shadow_lane: unknown lane %q", i, r.Path, r.ShadowLane)
		}
		rt := Route{Pattern: r.Path, re: globToRegexp(r.Path), Lane: r.Lane, Shadow: r.Shadow, ShadowLane: r.ShadowLane, Methods: map[string]bool{}}
		if r.Lane == c.Origin {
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
	if rc.Console != nil {
		c.ConsoleToken = rc.Console.Token
	}
	return c, nil
}

func LoadConfig(path, originURL string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfig(data, originURL)
}

// Match returns the first matching route; ok=false means the fallback lane.
func (c *Config) Match(method, path string) (Route, bool) {
	for _, r := range c.Routes {
		if len(r.Methods) > 0 && !r.Methods[strings.ToUpper(method)] {
			continue
		}
		if r.re.MatchString(path) {
			return r, true
		}
	}
	return Route{}, false
}
