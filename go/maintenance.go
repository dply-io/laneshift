package laneshift

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

// MaintenanceCookie is the bypass cookie Laravel sets after the secret URL is visited.
const MaintenanceCookie = "laravel_maintenance"

// DefaultMaintenanceCacheKey is the key Laravel's cache-based maintenance driver uses.
const DefaultMaintenanceCacheKey = "illuminate:foundation:down"

// MaintenanceData is the payload `php artisan down` writes (file driver: storage/framework/down as JSON;
// cache driver: the same array PHP-serialized under illuminate:foundation:down).
type MaintenanceData struct {
	Except   []string
	Redirect string
	Retry    string // Retry-After header value, "" when unset
	Refresh  string // Refresh header value, "" when unset
	Secret   string
	Status   int
	Template string
}

// Maintenance reads the maintenance state Laravel owns and enforces it in the lane, so a Go route
// is "down" exactly when the PHP app is.
type Maintenance struct {
	// File is the path of storage/framework/down. Empty disables the file driver.
	File string
	// Cache and CacheKey select the cache driver (CacheKey defaults to DefaultMaintenanceCacheKey).
	Cache    *Cache
	CacheKey string
	// Except are paths always served (PreventRequestsDuringMaintenance::except); the payload's own
	// `except` list is honoured too. `*` matches any characters.
	Except []string
	// CookiePath is session.path for the bypass cookie (default "/").
	CookiePath string
	Now        func() time.Time
}

func (m *Maintenance) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Data returns the payload and whether the app is down. The file driver is checked first, then the cache.
func (m *Maintenance) Data(ctx context.Context) (*MaintenanceData, bool, error) {
	if m.File != "" {
		b, err := os.ReadFile(m.File)
		if err == nil {
			var raw map[string]any
			if err := json.Unmarshal(b, &raw); err != nil {
				return nil, true, fmt.Errorf("laneshift: bad maintenance file: %w", err)
			}
			return parseMaintenance(raw), true, nil
		}
		if !os.IsNotExist(err) {
			return nil, false, err
		}
	}
	if m.Cache != nil {
		key := m.CacheKey
		if key == "" {
			key = DefaultMaintenanceCacheKey
		}
		v, ok, err := m.Cache.Get(ctx, key)
		if err != nil || !ok {
			return nil, false, err
		}
		if arr, isArr := v.(*Array); isArr {
			return parseMaintenance(arr.Map()), true, nil
		}
		return &MaintenanceData{Status: 503}, true, nil
	}
	return nil, false, nil
}

// exists is Laravel's active(): the down file or cache entry is there, readable or not.
func (m *Maintenance) exists(ctx context.Context) (bool, error) {
	if m.File != "" {
		if _, err := os.Stat(m.File); err == nil {
			return true, nil
		}
	}
	if m.Cache == nil {
		return false, nil
	}
	key := m.CacheKey
	if key == "" {
		key = DefaultMaintenanceCacheKey
	}
	_, ok, err := m.Cache.Get(ctx, key)
	return ok, err
}

// Active reports whether the application is in maintenance mode.
func (m *Maintenance) Active(ctx context.Context) (bool, error) {
	_, down, err := m.Data(ctx)
	return down, err
}

func scalar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case bool:
		if !x {
			return ""
		}
	}
	return fmt.Sprint(v)
}

func parseMaintenance(raw map[string]any) *MaintenanceData {
	d := &MaintenanceData{
		Redirect: scalar(raw["redirect"]), Retry: scalar(raw["retry"]), Refresh: scalar(raw["refresh"]),
		Secret: scalar(raw["secret"]), Template: scalar(raw["template"]), Status: 503,
	}
	if s := scalar(raw["status"]); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			d.Status = n
		}
	}
	switch e := raw["except"].(type) {
	case []any:
		for _, x := range e {
			d.Except = append(d.Except, scalar(x))
		}
	case *Array:
		for _, x := range e.Values {
			d.Except = append(d.Except, scalar(x))
		}
	}
	return d
}

func macFor(expires string, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(expires))
	return hex.EncodeToString(h.Sum(nil))
}

// BypassCookie mints the cookie Laravel's MaintenanceModeBypassCookie::create does (valid 12 hours).
func BypassCookie(secret string, now time.Time, path string) *http.Cookie {
	if path == "" {
		path = "/"
	}
	exp := now.Add(12 * time.Hour)
	ts := strconv.FormatInt(exp.Unix(), 10)
	payload, _ := json.Marshal(map[string]any{"expires_at": exp.Unix(), "mac": macFor(ts, secret)})
	return &http.Cookie{Name: MaintenanceCookie, Value: base64.StdEncoding.EncodeToString(payload), Path: path,
		Expires: exp, MaxAge: 12 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// ValidBypassCookie is MaintenanceModeBypassCookie::isValid.
func ValidBypassCookie(value, secret string, now time.Time) bool {
	if u, err := url.QueryUnescape(strings.ReplaceAll(value, "+", "%2B")); err == nil {
		value = u
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return false
	}
	var p struct {
		ExpiresAt json.Number `json:"expires_at"`
		MAC       string      `json:"mac"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&p) != nil || p.MAC == "" {
		return false
	}
	exp, err := p.ExpiresAt.Int64()
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(macFor(p.ExpiresAt.String(), secret)), []byte(p.MAC)) && exp >= now.Unix()
}

// requestPath is Request::path() on the canonical path: dot-segments are resolved (the same way the
// router will resolve them) so "/api/ping/../admin" can never ride on an "api/ping*" exclusion.
func requestPath(r *http.Request) string {
	p := strings.Trim(path.Clean("/"+r.URL.Path), "/")
	if p == "" {
		return "/"
	}
	return p
}

// hasEncodedSlash is true for %2f / %5c in the raw path, which routers and PHP decode differently;
// such requests never qualify for an exclusion.
func hasEncodedSlash(r *http.Request) bool {
	raw := strings.ToLower(r.URL.EscapedPath())
	return strings.Contains(raw, "%2f") || strings.Contains(raw, "%5c")
}

func (m *Maintenance) excluded(r *http.Request, d *MaintenanceData) bool {
	if hasEncodedSlash(r) {
		return false
	}
	p := requestPath(r)
	// Patterns that name a scheme (Laravel's fullUrlIs) match scheme://host + path; the query string is
	// attacker-controlled and never takes part. Host is only meaningful for such patterns.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	full := scheme + "://" + r.Host + "/" + strings.TrimPrefix(p, "/")
	if p == "/" {
		full = scheme + "://" + r.Host + "/"
	}
	for _, list := range [][]string{m.Except, d.Except} {
		for _, e := range list {
			if strings.Contains(e, "://") {
				if GlobMatch(e, full) {
					return true
				}
				continue
			}
			if e != "/" {
				e = strings.Trim(e, "/")
			}
			if GlobMatch(e, p) {
				return true
			}
		}
	}
	return false
}

// expectsJson mirrors Request::expectsJson().
func expectsJSON(r *http.Request) bool {
	first := strings.ToLower(strings.TrimSpace(strings.SplitN(strings.SplitN(r.Header.Get("Accept"), ",", 2)[0], ";", 2)[0]))
	if strings.Contains(first, "/json") || strings.Contains(first, "+json") {
		return true
	}
	ajax := strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest")
	pjax := strings.EqualFold(r.Header.Get("X-PJAX"), "true")
	return ajax && !pjax && (first == "" || first == "*/*" || first == "*")
}

// Middleware answers like PreventRequestsDuringMaintenance: pass through when up or excluded; the
// secret path sets the bypass cookie and redirects to "/"; a valid cookie passes; else redirect /
// pre-rendered template / 503 with Retry-After and Refresh. Read errors fail closed (503).
func (m *Maintenance) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, down, err := m.Data(r.Context())
		if err != nil {
			http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
			return
		}
		// Like the Rust lane's ALWAYS list: health keeps answering while the app is down.
		if !down || (!hasEncodedSlash(r) && requestPath(r) == strings.Trim(HealthPath, "/")) || m.excluded(r, d) {
			next.ServeHTTP(w, r)
			return
		}
		path := requestPath(r)
		if d.Secret != "" && hmac.Equal([]byte(d.Secret), []byte(path)) {
			http.SetCookie(w, BypassCookie(d.Secret, m.now(), m.CookiePath))
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		if d.Secret != "" {
			if c, err := r.Cookie(MaintenanceCookie); err == nil && c.Value != "" && ValidBypassCookie(c.Value, d.Secret, m.now()) {
				next.ServeHTTP(w, r)
				return
			}
		}
		if d.Retry != "" {
			w.Header().Set("Retry-After", d.Retry)
		}
		if d.Refresh != "" {
			w.Header().Set("Refresh", d.Refresh)
		}
		js := expectsJSON(r)
		if d.Redirect != "" && !js {
			target := d.Redirect
			if target != "/" {
				target = strings.Trim(target, "/")
			}
			if path != target {
				http.Redirect(w, r, "/"+strings.TrimPrefix(target, "/"), http.StatusFound)
				return
			}
		}
		switch {
		case d.Template != "" && !js:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(d.Status)
			w.Write([]byte(d.Template))
		case js:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(d.Status)
			w.Write([]byte(`{"message":"Service Unavailable"}`))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(d.Status)
			w.Write([]byte("<!doctype html><title>Service Unavailable</title><h1>503 | Service Unavailable</h1>"))
		}
	})
}
