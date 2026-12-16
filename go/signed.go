package laneshift

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SignedError says why a signed URL was refused (Rust: SignedError::{Invalid, Expired}).
type SignedError int

const (
	// SignedInvalid: no signature, malformed, or the HMAC does not match any known key.
	SignedInvalid SignedError = iota + 1
	// SignedExpired: the signature is right but the `expires` timestamp is past.
	SignedExpired
)

func (e SignedError) Error() string {
	if e == SignedExpired {
		return "laneshift: signed URL has expired"
	}
	return "laneshift: invalid signed URL"
}

// Signed is Illuminate\Routing\UrlGenerator::signedRoute / temporarySignedRoute plus
// hasValidSignature / hasValidRelativeSignature (ARCHITECTURE §24). The first key signs,
// every key (APP_KEY then APP_PREVIOUS_KEYS) verifies.
type Signed struct {
	keys [][]byte
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// NewSigned builds a Signed from APP_KEY and APP_PREVIOUS_KEYS. Unlike Crypt, Laravel's URL
// signer HMACs with the configured key string as is (a "base64:" prefix is NOT decoded), so
// pass the same strings as config('app.key') and config('app.previous_keys').
func NewSigned(key string, previous ...string) (*Signed, error) {
	if key == "" {
		return nil, errors.New("laneshift: signed URLs need an APP_KEY")
	}
	s := &Signed{keys: [][]byte{[]byte(key)}}
	for _, p := range previous {
		if p != "" {
			s.keys = append(s.keys, []byte(p))
		}
	}
	return s, nil
}

// NewSignedFromConfig uses cfg.App.Key and cfg.App.PreviousKeys.
func NewSignedFromConfig(cfg *Config) (*Signed, error) {
	return NewSigned(cfg.App.Key, cfg.App.PreviousKeys...)
}

func (s *Signed) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func signHex(key []byte, data string) string {
	return hex.EncodeToString(hmacSHA256(key, data))
}

// Make signs an absolute URL. A zero expiresAt gives a permanent link (signedRoute); otherwise
// `expires` (unix seconds) is added and signed (temporarySignedRoute). Existing query
// parameters are kept; like Laravel, parameters are sorted by key.
func (s *Signed) Make(rawURL string, expiresAt time.Time) string {
	return s.make(rawURL, expiresAt, false)
}

// MakeRelative is Make for `URL::signedRoute(..., absolute: false)`: it signs path+query only
// and returns path+query.
func (s *Signed) MakeRelative(rawURL string, expiresAt time.Time) string {
	return s.make(rawURL, expiresAt, true)
}

type qparam struct{ k, v string }

func (s *Signed) make(rawURL string, expiresAt time.Time, relative bool) string {
	if i := strings.IndexByte(rawURL, '#'); i >= 0 {
		rawURL = rawURL[:i]
	}
	base, query, _ := strings.Cut(rawURL, "?")
	var params []qparam
	for _, part := range strings.Split(query, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		uk, _ := url.QueryUnescape(k)
		uv, _ := url.QueryUnescape(v)
		if uk == "signature" || uk == "expires" {
			continue
		}
		params = append(params, qparam{uk, uv})
	}
	if !expiresAt.IsZero() {
		params = append(params, qparam{"expires", strconv.FormatInt(expiresAt.Unix(), 10)})
	}
	sort.SliceStable(params, func(i, j int) bool { return params[i].k < params[j].k })
	base = encodeRoutePath(base)
	if relative {
		base = pathOf(base)
		if base != "/" {
			base = strings.TrimRight(base, "/")
		}
	} else {
		base = strings.TrimRight(base, "/") // route() trims it, and verification does too
	}
	sig := signHex(s.keys[0], joinQuery(base, params))
	return joinQuery(base, append(params, qparam{"signature", sig}))
}

// encodeRoutePath escapes a path as Laravel's RouteUrlGenerator does: rawurlencode, then the
// reserved characters in its dontEncode list are put back.
func encodeRoutePath(u string) string {
	start := 0
	if i := strings.Index(u, "://"); i >= 0 {
		j := strings.IndexByte(u[i+3:], '/')
		if j < 0 {
			return u
		}
		start = i + 3 + j
	}
	const keep = "-_.~/@:;,=+!*|?&#%"
	var b strings.Builder
	b.WriteString(u[:start])
	for _, c := range []byte(u[start:]) {
		if isBase64Char(c) && c != '+' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// requestRoot lowercases scheme and host and drops the scheme's default port, as Symfony's
// getSchemeAndHttpHost does.
func requestRoot(base string) string {
	scheme, rest, ok := strings.Cut(base, "://")
	if !ok {
		return base
	}
	host, path := rest, ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	scheme, host = strings.ToLower(scheme), strings.ToLower(host)
	switch scheme {
	case "http":
		host = strings.TrimSuffix(host, ":80")
	case "https":
		host = strings.TrimSuffix(host, ":443")
	}
	return scheme + "://" + host + path
}

// phpExpired is Laravel's `$expires && now > $expires`: PHP compares a numeric string as a
// number and any other string as text.
func phpExpired(expires string, now int64) bool {
	if expires == "" || expires == "0" {
		return false
	}
	if phpNumericRe.MatchString(expires) {
		n, _ := strconv.ParseFloat(strings.Trim(expires, " \t\n\r\x0B\x0C"), 64)
		return float64(now) > n
	}
	return strconv.FormatInt(now, 10) > expires
}

// pathOf drops scheme and host from an absolute URL.
func pathOf(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return rest[j:]
		}
		return "/"
	}
	return u
}

func joinQuery(base string, params []qparam) string {
	var b strings.Builder
	b.WriteString(base)
	for i, p := range params {
		if i == 0 {
			b.WriteByte('?')
		} else {
			b.WriteByte('&')
		}
		b.WriteString(phpRawURLEncode(p.k))
		b.WriteByte('=')
		b.WriteString(phpRawURLEncode(p.v))
	}
	return b.String()
}

// phpRawURLEncode is PHP's rawurlencode (what Arr::query / http_build_query RFC3986 emits).
func phpRawURLEncode(s string) string {
	const hexd = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexd[c>>4])
			b.WriteByte(hexd[c&15])
		}
	}
	return b.String()
}

// Verify is hasValidSignature: requestURL is the absolute URL the client requested; ignore are
// query parameters left out of the signed string (Laravel's `ignore` argument). It returns nil,
// SignedInvalid, or SignedExpired (a correct signature whose `expires` is past).
func (s *Signed) Verify(requestURL string, ignore []string) error {
	return s.verify(requestURL, ignore, false)
}

// VerifyRelative is hasValidRelativeSignature: scheme and host are not part of the signature.
func (s *Signed) VerifyRelative(requestURL string, ignore []string) error {
	return s.verify(requestURL, ignore, true)
}

func (s *Signed) verify(requestURL string, ignore []string, relative bool) error {
	if i := strings.IndexByte(requestURL, '#'); i >= 0 {
		requestURL = requestURL[:i]
	}
	base, query, _ := strings.Cut(requestURL, "?")
	var kept []string
	signature, hasSig := "", false
	expires, expiresArray := "", false
	for _, part := range strings.Split(query, "&") {
		name, val, _ := strings.Cut(part, "=")
		uname, _ := url.QueryUnescape(name)
		// PHP reads the value by its decoded name (the last duplicate wins), but leaves only the
		// literally spelled "signature" out of the signed text.
		switch {
		case uname == "signature":
			signature, _ = url.QueryUnescape(val)
			hasSig = true
		case strings.HasPrefix(uname, "signature["):
			hasSig = false // an array is not a signature
		case uname == "expires":
			expires, _ = url.QueryUnescape(val)
		case strings.HasPrefix(uname, "expires["):
			expiresArray = true
		}
		if name == "signature" || containsStr(ignore, name) {
			continue
		}
		kept = append(kept, part)
	}
	if !hasSig {
		return SignedInvalid
	}
	if relative {
		base = pathOf(base)
	} else {
		base = strings.TrimRight(requestRoot(base), "/")
		if !strings.Contains(base, "://") {
			return SignedInvalid
		}
	}
	original := strings.TrimRight(base+"?"+strings.Join(kept, "&"), "?")
	ok := false
	for _, k := range s.keys {
		if subtle.ConstantTimeCompare([]byte(signHex(k, original)), []byte(signature)) == 1 {
			ok = true
		}
	}
	if !ok {
		return SignedInvalid
	}
	if expiresArray {
		return SignedInvalid
	}
	if phpExpired(expires, s.now().Unix()) {
		return SignedExpired
	}
	return nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var validHost = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]+$`)

// RequestURL rebuilds the absolute URL of r the way Laravel sees it behind the proxy:
// X-Forwarded-Proto/Host win over the connection (the proxy keeps them from loopback peers). A forwarded host that
// Laravel would refuse (Symfony's getHost: a path or query smuggled into it) is ignored.
func RequestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if v := r.Header.Get("X-Forwarded-Proto"); v != "" {
		scheme = strings.TrimSpace(strings.Split(v, ",")[0])
	}
	host := r.Host
	if v := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0]); validHost.MatchString(v) {
		host = v
	}
	u := scheme + "://" + host + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		u += "?" + r.URL.RawQuery
	}
	return u
}

// VerifyRequest checks the signature of an incoming request.
func (s *Signed) VerifyRequest(r *http.Request, ignore []string) error {
	return s.Verify(RequestURL(r), ignore)
}

// Middleware answers 403 (Laravel's InvalidSignatureException) unless the request carries a valid,
// unexpired signature.
func (s *Signed) Middleware(ignore ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := s.VerifyRequest(r, ignore); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				w.Write([]byte(`{"message":"Invalid signature."}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
