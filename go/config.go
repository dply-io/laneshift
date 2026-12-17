// Package laneshift is the Go lane helper for laneshift: it lets a Go HTTP
// service sit behind a Laravel app on one domain and share its sessions,
// auth, CSRF, cache, locks and queues. See ARCHITECTURE.md at the repo root.
package laneshift

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// DefaultConfigPath is where `laneshift:export-config` writes the route map.
const DefaultConfigPath = "storage/laneshift/config.json"

// Lane is one backend lane (rust or go).
type Lane struct {
	URL string `json:"url"`
}

// Route maps a path glob to a lane. First match wins; PHP is the fallback.
type Route struct {
	Path    string   `json:"path"`
	Lane    string   `json:"lane"`
	Methods []string `json:"methods,omitempty"`
	Shadow  bool     `json:"shadow,omitempty"`
}

// Shadow is the shadow-request sampling config.
type Shadow struct {
	Sample float64 `json:"sample"`
	Report string  `json:"report"`
}

// Config is the exported route map plus optional runtime sections. The route
// map part has exactly the shape of config/laneshift.php; the optional
// "app", "redis", "session", "cache" and "queue" sections let a lane run
// without any environment variables, and each field falls back to the same
// environment variable Laravel reads.
type Config struct {
	Lanes  map[string]Lane `json:"lanes"`
	Routes []Route         `json:"routes"`
	Shadow Shadow          `json:"shadow"`

	App     AppConfig     `json:"app"`
	Cipher  string        `json:"cipher"` // app.cipher; APP_CIPHER, default AES-256-CBC
	Redis   RedisConfig   `json:"redis"`
	Session SessionConfig `json:"session"`
	Cache   CacheConfig   `json:"cache"`
	Queue   QueueConfig   `json:"queue"`

	Tracing TracingConfig `json:"tracing"`

	// Round 3 (feature 28): filesystem disks and the broadcasting connection.
	Disks     map[string]DiskConfig `json:"disks"`
	Broadcast BroadcastConfig       `json:"broadcast"`
}

// AppConfig carries the encryption keys.
type AppConfig struct {
	Key          string   `json:"key"`           // APP_KEY (base64: prefix ok)
	PreviousKeys []string `json:"previous_keys"` // APP_PREVIOUS_KEYS (comma separated in env)
	Name         string   `json:"name"`          // APP_NAME, used for default cookie/prefix names
	Timezone     string   `json:"timezone"`      // app.timezone, the zone Laravel stores timestamps in (default UTC)
}

// RedisConfig describes the Redis connection.
type RedisConfig struct {
	URL      string `json:"url"` // REDIS_URL, or built from host/port/password/db
	Host     string `json:"host"`
	Port     string `json:"port"`
	Password string `json:"password"`
	DB       int    `json:"db"`
	// Prefix is Laravel's database.redis.options.prefix (e.g. "myapp-database-"), in front of every key:
	// queue keys, and before cache.prefix on session, cache and lock keys.
	Prefix string `json:"prefix"`
	// Written by export-config: Laravel's database numbers for the default connection (locks, queues),
	// sessions, the cache and its locks (nil LockDB = the default's). Each replaces the client's database;
	// nil leaves it alone.
	DefaultDB *int `json:"default_db"`
	SessionDB *int `json:"session_db"`
	CacheDB   *int `json:"cache_db"`
	LockDB    *int `json:"lock_db"`
}

// SessionConfig describes the Laravel session store.
type SessionConfig struct {
	Driver        string `json:"driver"`        // SESSION_DRIVER: redis | database | file | cookie
	Cookie        string `json:"cookie"`        // SESSION_COOKIE
	Table         string `json:"table"`         // sessions
	Serialization string `json:"serialization"` // php | json
	Guard         string `json:"guard"`         // auth guard name, default web
	Lifetime      int    `json:"lifetime"`      // minutes; SESSION_LIFETIME, default 120 (database driver expiry)
	// Written by export-config when the app uses AuthenticateSession: a logged-in session then counts
	// only while its password_hash_<guard> matches the user's password. No Users: nobody can be checked.
	AuthenticateSession bool `json:"authenticate_session"`
	// SanctumStateful is written by export-config when Sanctum is installed: config('sanctum.stateful') with
	// statefulApi(), else empty. On the api group and Sanctum routes the session cookie then counts for requests
	// from these frontends only, as in Laravel. Nil (no Sanctum): no such limit.
	SanctumStateful []string `json:"sanctum_stateful"`
	// SanctumAuthenticateSession: Sanctum runs its password check for those requests.
	SanctumAuthenticateSession bool       `json:"sanctum_authenticate_session"`
	Users                      *UserTable `json:"users"`
	// Written by export-config when the app runs Laravel 13's PreventRequestForgery: an unsafe request the
	// browser marks Sec-Fetch-Site: same-origin then needs no token. Nil: tokens only.
	OriginCheck *OriginCheck `json:"origin_check"`
	// session.encrypt: the stored payload is Crypt::encrypt(payload), in every store.
	Encrypt bool `json:"encrypt"`
	// file driver: session.files, on the filesystem PHP writes (LANESHIFT_SESSION_FILES overrides the path,
	// e.g. for another mount point), and session.lottery, the odds of sweeping expired files (empty: never).
	Files   string `json:"files"`
	Lottery []int  `json:"lottery"`
	// cookie driver: the attributes of the cookie that holds the session. Secure nil: when the request came
	// over https.
	Path          string `json:"path"`
	Domain        string `json:"domain"`
	Secure        *bool  `json:"secure"`
	SameSite      string `json:"same_site"`
	ExpireOnClose bool   `json:"expire_on_close"`
}

// UserTable is where the guard's users keep their password.
type UserTable struct {
	Table    string `json:"table"`
	ID       string `json:"id"`
	Password string `json:"password"`
	// DeletedAt is the soft-delete column, "" when the user model does not soft delete.
	DeletedAt string `json:"deleted_at"`
	// RememberToken is the remember_token column, "" for no "remember me".
	RememberToken string `json:"remember_token"`
}

// OriginCheck is Laravel 13's PreventRequestForgery::hasValidOrigin and its two switches.
type OriginCheck struct {
	AllowSameSite bool `json:"allow_same_site"`
	OriginOnly    bool `json:"origin_only"`
}

// CacheConfig describes cache key naming.
type CacheConfig struct {
	Prefix string `json:"prefix"` // CACHE_PREFIX; default slug(APP_NAME)-cache-
}

// QueueConfig describes the Laravel queue bridge.
type QueueConfig struct {
	Connection  string `json:"connection"`   // recorded in failed_jobs.connection
	FailedTable string `json:"failed_table"` // failed_jobs
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s, sep string) string {
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), sep), sep)
	return s
}

// LoadConfig reads and validates a config.json. An empty path uses
// $LANESHIFT_CONFIG or storage/laneshift/config.json.
func LoadConfig(p string) (*Config, error) {
	if p == "" {
		p = os.Getenv("LANESHIFT_CONFIG")
	}
	if p == "" {
		p = DefaultConfigPath
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("laneshift: read config: %w", err)
	}
	return ParseConfig(raw)
}

// ParseConfig parses config JSON, applies env/default fallbacks and validates.
func ParseConfig(raw []byte) (*Config, error) {
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("laneshift: parse config: %w", err)
	}
	// an exported "" is a prefix, not a missing one
	var given struct {
		Redis, Cache struct{ Prefix *string }
	}
	if err := json.Unmarshal(raw, &given); err != nil {
		return nil, fmt.Errorf("laneshift: parse config: %w", err)
	}
	c.applyEnv(given.Redis.Prefix != nil, given.Cache.Prefix != nil)
	c.applyTracingEnv()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if v := os.Getenv("LANESHIFT_TRUSTED_PROXIES"); v != "" {
		if err := SetTrustedProxies(strings.Split(v, ",")...); err != nil {
			return nil, fmt.Errorf("laneshift: LANESHIFT_TRUSTED_PROXIES: %w", err)
		}
	}
	return &c, nil
}

func envOr(cur, name string) string {
	if cur != "" {
		return cur
	}
	return os.Getenv(name)
}

func (c *Config) applyEnv(redisPrefix, cachePrefix bool) {
	c.App.Key = envOr(c.App.Key, "APP_KEY")
	c.App.Name = envOr(c.App.Name, "APP_NAME")
	if c.App.Name == "" {
		c.App.Name = "Laravel"
	}
	if len(c.App.PreviousKeys) == 0 {
		for _, k := range strings.Split(os.Getenv("APP_PREVIOUS_KEYS"), ",") {
			if k = strings.TrimSpace(k); k != "" {
				c.App.PreviousKeys = append(c.App.PreviousKeys, k)
			}
		}
	}
	r := &c.Redis
	r.URL = envOr(r.URL, "REDIS_URL")
	r.Host = envOr(r.Host, "REDIS_HOST")
	r.Port = envOr(r.Port, "REDIS_PORT")
	r.Password = envOr(r.Password, "REDIS_PASSWORD")
	if r.Prefix == "" && !redisPrefix {
		if v, ok := os.LookupEnv("REDIS_PREFIX"); ok {
			r.Prefix = v
		} else {
			r.Prefix = slug(c.App.Name, "-") + "-database-"
		}
	}
	c.Cipher = envOr(c.Cipher, "APP_CIPHER")
	s := &c.Session
	if v := os.Getenv("LANESHIFT_SESSION_FILES"); v != "" {
		s.Files = v
	}
	if s.Files == "" {
		s.Files = "storage/framework/sessions"
	}
	// Absent, not null (which the export writes for an app without SameSite): Laravel's default.
	if s.SameSite == "" && s.Path == "" {
		s.SameSite = "lax"
	}
	s.Driver = envOr(s.Driver, "SESSION_DRIVER")
	if s.Driver == "" {
		s.Driver = "database"
	}
	if s.Cookie == "" {
		s.Cookie = os.Getenv("SESSION_COOKIE")
	}
	if s.Cookie == "" {
		s.Cookie = slug(c.App.Name, "_") + "_session"
	}
	if s.Table == "" {
		s.Table = "sessions"
	}
	if s.Serialization == "" {
		s.Serialization = "php"
	}
	if s.Lifetime == 0 {
		if n, err := strconv.Atoi(os.Getenv("SESSION_LIFETIME")); err == nil && n > 0 {
			s.Lifetime = n
		}
	}
	if s.Guard == "" {
		s.Guard = "web"
	}
	if c.Cache.Prefix == "" && !cachePrefix {
		if v, ok := os.LookupEnv("CACHE_PREFIX"); ok {
			c.Cache.Prefix = v
		} else {
			c.Cache.Prefix = slug(c.App.Name, "-") + "-cache-"
		}
	}
	if c.Queue.Connection == "" {
		c.Queue.Connection = "redis"
	}
	if c.Queue.FailedTable == "" {
		c.Queue.FailedTable = "failed_jobs"
	}
}

// Validate checks the route map (the same rules as the PHP RouteMap).
func (c *Config) Validate() error {
	for name, l := range c.Lanes {
		if name == "php" {
			return errors.New("laneshift: 'php' is the implicit fallback lane and cannot be declared")
		}
		if !strings.HasPrefix(l.URL, "http://") && !strings.HasPrefix(l.URL, "https://") {
			return fmt.Errorf("laneshift: lane %q needs an http(s) url", name)
		}
	}
	for i, r := range c.Routes {
		if r.Path == "" || !strings.HasPrefix(r.Path, "/") {
			return fmt.Errorf("laneshift: route %d: path must start with '/'", i)
		}
		if r.Lane != "php" {
			if _, ok := c.Lanes[r.Lane]; !ok {
				return fmt.Errorf("laneshift: route %d: unknown lane %q", i, r.Lane)
			}
		}
	}
	return nil
}

// GlobMatch matches a route path glob where * matches any characters including '/'.
func GlobMatch(pattern, p string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == p
	}
	if !strings.HasPrefix(p, parts[0]) {
		return false
	}
	p = p[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(p, mid)
		if i < 0 {
			return false
		}
		p = p[i+len(mid):]
	}
	return strings.HasSuffix(p, last) && len(p) >= len(last)
}

// Match returns the lane for a request (first matching route wins; "php" otherwise).
func (c *Config) Match(method, urlPath string) (lane string, route *Route) {
	for i := range c.Routes {
		r := &c.Routes[i]
		if len(r.Methods) > 0 {
			ok := false
			for _, m := range r.Methods {
				if strings.EqualFold(m, method) {
					ok = true
				}
			}
			if !ok {
				continue
			}
		}
		if GlobMatch(r.Path, urlPath) {
			return r.Lane, r
		}
	}
	return "php", nil
}
