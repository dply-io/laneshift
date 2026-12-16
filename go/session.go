package laneshift

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrNoSession is returned by Load when the request has no valid session.
var ErrNoSession = errors.New("laneshift: no session")

// Session is a decoded Laravel session.
type Session struct {
	ID        string
	UserID    string // "" when guest; string form of the auth id (int or uuid)
	CSRFToken string
	Data      *Array
	// PasswordHash is the session's password_hash_<guard> value (AuthenticateSession).
	PasswordHash string
}

// sessionGuardHash is sha1('Illuminate\\Auth\\SessionGuard').
const sessionGuardHash = "59ba36addc2b2f9401580f014c7f58ea4e30989d"

// Get returns a raw session attribute.
func (s *Session) Get(key string) (any, bool) { return s.Data.Get(key) }

// Authenticated reports whether a user is logged in.
func (s *Session) Authenticated() bool { return s.UserID != "" }

// UserIDInt returns the user id as int64, if numeric.
func (s *Session) UserIDInt() (int64, bool) {
	n, err := strconv.ParseInt(s.UserID, 10, 64)
	return n, err == nil
}

// SessionManager loads sessions from the Laravel store (redis, database, file or cookie).
type SessionManager struct {
	Enc    *Encrypter
	Cfg    SessionConfig
	Redis  redis.Cmdable // required for the redis driver
	DB     *sql.DB       // required for the database driver
	Prefix string        // Redis prefix + cache prefix, used by the redis driver
	// HashKey is APP_KEY as written ("base64:..." included): what password_hash_<guard> is keyed with.
	HashKey string
	// ValidateUser, when set, is called for logged-in sessions; return false
	// to treat the session as a guest. AuthenticateSession's password check is
	// built in (Cfg.AuthenticateSession): s.PasswordHash is an HMAC in current
	// Laravel, not the stored hash, so do not compare the two here.
	ValidateUser func(s *Session) bool
	// Now overrides the clock (tests).
	Now func() time.Time
	// Placeholder renders the n-th (1-based) bind parameter; default "?".
	// Use PgPlaceholder for pgx/lib/pq.
	Placeholder func(n int) string
}

// PgPlaceholder renders $1, $2, ... for PostgreSQL drivers.
func PgPlaceholder(n int) string { return "$" + strconv.Itoa(n) }

// NewSessionManager wires a manager from config.
func NewSessionManager(cfg *Config, rdb redis.Cmdable, db *sql.DB) (*SessionManager, error) {
	enc, err := NewEncrypter(cfg.App.Key, cfg.App.PreviousKeys...)
	if err != nil {
		return nil, err
	}
	enc.GCM = strings.HasSuffix(strings.ToUpper(cfg.Cipher), "-GCM")
	return &SessionManager{Enc: enc, Cfg: cfg.Session, Redis: redisFor(rdb, cfg.Redis.SessionDB), DB: db, Prefix: cfg.Redis.Prefix + cfg.Cache.Prefix, HashKey: cfg.App.Key}, nil
}

// SessionID extracts the decrypted session id from the request cookie.
func (m *SessionManager) SessionID(r *http.Request) (string, error) {
	c, err := r.Cookie(m.Cfg.Cookie)
	if err != nil {
		return "", ErrNoSession
	}
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return "", ErrNoSession
	}
	id, err := m.Enc.DecryptCookie(m.Cfg.Cookie, v)
	if err != nil || id == "" {
		return "", ErrNoSession
	}
	return id, nil
}

// Load decrypts the session cookie, reads the session payload from the
// configured store and returns the decoded Session (mirrors Session::load).
// A request without a valid cookie or whose session is missing yields ErrNoSession.
func (m *SessionManager) Load(r *http.Request) (*Session, error) {
	id, err := m.SessionID(r)
	if err != nil {
		return nil, err
	}
	return m.load(r.Context(), r, id)
}

// LoadByID reads a session by raw id. The cookie store lives in the request: use Load.
func (m *SessionManager) LoadByID(ctx context.Context, id string) (*Session, error) {
	return m.load(ctx, nil, id)
}

func (m *SessionManager) load(ctx context.Context, r *http.Request, id string) (*Session, error) {
	var raw []byte
	var err error
	switch m.Cfg.Driver {
	case "redis":
		raw, err = m.readRedis(ctx, id)
	case "database":
		raw, err = m.readDB(ctx, id)
	case "file":
		raw, err = m.readFile(id)
	case "cookie":
		raw, err = m.readCookie(r, id)
	default:
		return nil, fmt.Errorf("laneshift: unsupported session driver %q", m.Cfg.Driver)
	}
	if err == nil {
		raw, err = m.open(raw)
	}
	if err != nil {
		return nil, err
	}
	data, err := m.decode(raw)
	if err != nil {
		return nil, err
	}
	s := &Session{ID: id, Data: data}
	if t, ok := data.Get("_token"); ok {
		s.CSRFToken, _ = t.(string)
	}
	guard := m.Cfg.Guard
	if guard == "" {
		guard = "web"
	}
	// Exact key, as SessionGuard::getName(): login_<guard>_sha1(SessionGuard::class)
	if v, ok := data.Get("login_" + guard + "_" + sessionGuardHash); ok && v != nil {
		s.UserID = fmt.Sprint(v)
	}
	if h, ok := data.Get("password_hash_" + guard); ok {
		s.PasswordHash, _ = h.(string)
	}
	if s.UserID != "" && m.Cfg.AuthenticateSession {
		ok, err := m.passwordCurrent(ctx, s)
		if err != nil {
			return nil, err
		}
		if !ok {
			s.UserID = "" // a guest here; the session itself is Laravel's to end
		}
	}
	if s.UserID != "" && m.ValidateUser != nil && !m.ValidateUser(s) {
		s.UserID = "" // invalidated (e.g. password changed): treat as guest
	}
	return s, nil
}

// passwordCurrent is AuthenticateSession's check, made read-only.
func (m *SessionManager) passwordCurrent(ctx context.Context, s *Session) (bool, error) {
	u := m.Cfg.Users
	if u == nil {
		return false, nil
	}
	if m.DB == nil {
		return false, errors.New("laneshift: this app uses AuthenticateSession: checking password_hash needs a *sql.DB")
	}
	if !identOK(u.Table) || !identOK(u.ID) || !identOK(u.Password) {
		return false, errors.New("laneshift: bad users table or column name")
	}
	var hash sql.NullString
	err := m.DB.QueryRowContext(ctx, "SELECT "+u.Password+" FROM "+u.Table+" WHERE "+u.ID+" = "+m.ph(1), s.UserID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if hash.String == "" { // no password: Laravel skips the check, and login() stored no hash
		return s.PasswordHash == "", nil
	}
	return passwordMatches(m.HashKey, hash.String, s.PasswordHash), nil
}

// passwordMatches is AuthenticateSession::validatePasswordHash: the HMAC, or (older Laravel) the hash itself.
func passwordMatches(appKey, hash, stored string) bool {
	h := hmac.New(sha256.New, []byte(appKey))
	h.Write([]byte(hash))
	mac := subtle.ConstantTimeCompare([]byte(hex.EncodeToString(h.Sum(nil))), []byte(stored))
	return mac|subtle.ConstantTimeCompare([]byte(hash), []byte(stored)) == 1
}

func (m *SessionManager) readRedis(ctx context.Context, id string) ([]byte, error) {
	if m.Redis == nil {
		return nil, errors.New("laneshift: redis session driver needs a redis client")
	}
	v, err := m.Redis.Get(ctx, m.Prefix+id).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	// The cache store serializes the (already serialized) session string again.
	if n, err := PHPUnserialize(v); err == nil {
		if s, ok := n.(string); ok {
			return []byte(s), nil
		}
	}
	return v, nil
}

func (m *SessionManager) ph(n int) string {
	if m.Placeholder != nil {
		return m.Placeholder(n)
	}
	return "?"
}

func (m *SessionManager) readDB(ctx context.Context, id string) ([]byte, error) {
	if m.DB == nil {
		return nil, errors.New("laneshift: database session driver needs a *sql.DB")
	}
	if !identOK(m.Cfg.Table) {
		return nil, errors.New("laneshift: bad session table name")
	}
	var payload string
	var last int64
	err := m.DB.QueryRowContext(ctx, "SELECT payload, last_activity FROM "+m.Cfg.Table+" WHERE id = "+m.ph(1), id).Scan(&payload, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	// Laravel's DatabaseSessionHandler::expired(): last_activity older than the lifetime.
	if last < m.now().Add(-m.lifetime()).Unix() {
		return nil, ErrNoSession
	}
	b, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("laneshift: bad session payload: %w", err)
	}
	return b, nil
}

func (m *SessionManager) decode(raw []byte) (*Array, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, ErrNoSession
	}
	if m.Cfg.Serialization == "json" || raw[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("laneshift: bad json session: %w", err)
		}
		a := &Array{}
		for k, v := range obj {
			var x any
			dec := json.NewDecoder(bytes.NewReader(v))
			dec.UseNumber()
			if err := dec.Decode(&x); err != nil {
				return nil, err
			}
			if n, ok := x.(json.Number); ok {
				if i, err := n.Int64(); err == nil {
					x = i
				}
			}
			a.Keys = append(a.Keys, k)
			a.Values = append(a.Values, x)
		}
		return a, nil
	}
	v, err := PHPUnserialize(raw)
	if err != nil {
		return nil, err
	}
	a, ok := v.(*Array)
	if !ok {
		return nil, errors.New("laneshift: session payload is not an array")
	}
	return a, nil
}

func identOK(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// VerifyCSRF mirrors VerifyCsrfToken: the request token (the `_token` form or
// JSON field, X-CSRF-TOKEN header, or the decrypted X-XSRF-TOKEN header) must
// equal the session `_token`. Method exemptions are the middleware's job.
func (m *SessionManager) VerifyCSRF(r *http.Request, s *Session) bool {
	if s == nil || s.CSRFToken == "" {
		return false
	}
	match := func(tok string) bool {
		return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.CSRFToken)) == 1
	}
	for _, tok := range m.requestTokens(r) {
		if match(tok) {
			return true
		}
	}
	// The body last: reading it here happens before the handler's own size limit.
	return match(bodyToken(r))
}

// VerifyCSRF is the package-level form for callers holding only an Encrypter
// (needed to read X-XSRF-TOKEN).
func VerifyCSRF(enc *Encrypter, r *http.Request, s *Session) bool {
	return (&SessionManager{Enc: enc}).VerifyCSRF(r, s)
}

func (m *SessionManager) requestTokens(r *http.Request) []string {
	var out []string
	if t := r.Header.Get("X-CSRF-TOKEN"); t != "" {
		out = append(out, t)
	}
	if t := r.URL.Query().Get("_token"); t != "" {
		out = append(out, t)
	}
	if h := r.Header.Get("X-XSRF-TOKEN"); h != "" && m.Enc != nil {
		if u, err := url.QueryUnescape(h); err == nil {
			h = u
		}
		if t, err := m.Enc.DecryptCookie("XSRF-TOKEN", h); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// bodyToken reads `_token` from a form or JSON body and restores the body.
func bodyToken(r *http.Request) string {
	if r.Body == nil || r.Body == http.NoBody {
		return ""
	}
	ct := r.Header.Get("Content-Type")
	const max = 8 << 20
	body, err := io.ReadAll(io.LimitReader(r.Body, max))
	if err != nil {
		return ""
	}
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
	switch {
	case strings.HasPrefix(ct, "application/json"):
		var o struct {
			Token any `json:"_token"`
		}
		if json.Unmarshal(body, &o) == nil {
			if s, ok := o.Token.(string); ok {
				return s
			}
		}
	case strings.HasPrefix(ct, "application/x-www-form-urlencoded"):
		if v, err := url.ParseQuery(string(body)); err == nil {
			return v.Get("_token")
		}
	case strings.HasPrefix(ct, "multipart/form-data"):
		cp := r.Clone(r.Context())
		cp.Body = io.NopCloser(bytes.NewReader(body))
		if cp.ParseMultipartForm(max) == nil {
			return cp.PostFormValue("_token")
		}
	}
	return ""
}

type ctxKey struct{}

// FromContext returns the Session stored by Middleware (nil for guests).
func FromContext(ctx context.Context) *Session {
	s, _ := ctx.Value(ctxKey{}).(*Session)
	return s
}

// Middleware loads the session (if any) into the request context. Requests
// without a session pass through as guests. Unexpected store errors yield 500.
func (m *SessionManager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := m.Load(r)
		switch {
		case err == nil:
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, s))
		case errors.Is(err, ErrNoSession):
		default:
			http.Error(w, "session store error", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CSRFMiddleware rejects unsafe-method requests whose token does not match
// the session (419, like Laravel). Run it after Middleware.
func (m *SessionManager) CSRFMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !m.VerifyCSRF(r, FromContext(r.Context())) {
				http.Error(w, "CSRF token mismatch.", 419)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireAuth answers 401 for guests.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s := FromContext(r.Context()); s == nil || !s.Authenticated() {
			http.Error(w, "Unauthenticated.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
