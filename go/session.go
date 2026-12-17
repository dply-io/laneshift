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
	// Raw is the stored payload, decrypted: PHP serialize() or JSON. What [SessionWrite.Base] takes.
	Raw []byte
	// ViaRemember says the user comes from PHP's remember cookie, not from the session.
	ViaRemember bool
	// LoginRefused says the session names a user who exists, but the login no longer counts (a changed password,
	// ValidateUser). Laravel ends such a session; a remember cookie must not get around it.
	LoginRefused bool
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
// A request without a valid cookie or whose session is missing yields ErrNoSession,
// unless PHP's remember cookie logs a user in: then the Session has that UserID (and,
// with no stored session, no ID or CSRF token). Nothing is written.
func (m *SessionManager) Load(r *http.Request) (*Session, error) {
	var s *Session
	id, err := m.SessionID(r)
	if err == nil {
		s, err = m.load(r.Context(), r, id)
	}
	switch {
	case errors.Is(err, ErrNoSession):
		s = &Session{Data: &Array{}}
	case err != nil:
		return nil, err
	}
	// SessionGuard::user(): the session's user, else the remembered one
	if s.UserID == "" && !s.LoginRefused {
		user, err := m.recallRequest(r)
		if err != nil {
			return nil, err
		}
		if user != "" {
			s.UserID, s.PasswordHash, s.ViaRemember = user, "", true
			if m.ValidateUser != nil && !m.ValidateUser(s) {
				s.UserID, s.ViaRemember = "", false
			}
		}
	}
	if s.UserID == "" && s.ID == "" {
		return nil, ErrNoSession
	}
	return s, nil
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
	s := &Session{ID: id, Data: data, Raw: raw}
	if t, ok := data.Get("_token"); ok {
		s.CSRFToken, _ = t.(string)
	}
	guard := m.guard()
	// Exact key, as SessionGuard::getName(): login_<guard>_sha1(SessionGuard::class)
	if v, ok := data.Get("login_" + guard + "_" + sessionGuardHash); ok && v != nil {
		s.UserID = fmt.Sprint(v)
	}
	if h, ok := data.Get("password_hash_" + guard); ok {
		s.PasswordHash, _ = h.(string)
	}
	// SessionGuard::user() looks the id up: a deleted (or soft-deleted) user is a guest.
	if s.UserID != "" && m.Cfg.Users != nil && m.DB != nil {
		ok, err := m.userExists(ctx, s.UserID)
		if err != nil {
			return nil, err
		}
		if !ok {
			s.UserID = ""
		}
	}
	if s.UserID != "" && m.Cfg.AuthenticateSession {
		ok, err := m.passwordCurrent(ctx, s)
		if err != nil {
			return nil, err
		}
		if !ok {
			s.UserID, s.LoginRefused = "", true // a guest here; the session itself is Laravel's to end
		}
	}
	if s.UserID != "" && m.ValidateUser != nil && !m.ValidateUser(s) {
		s.UserID, s.LoginRefused = "", true // invalidated (e.g. password changed): treat as guest
	}
	return s, nil
}

func (m *SessionManager) userExists(ctx context.Context, id string) (bool, error) {
	u := m.Cfg.Users
	if !identOK(u.Table) || !identOK(u.ID) || u.DeletedAt != "" && !identOK(u.DeletedAt) {
		return false, errors.New("laneshift: bad users table or column name")
	}
	q := "SELECT 1 FROM " + u.Table + " WHERE " + u.ID + " = " + m.ph(1)
	if u.DeletedAt != "" {
		q += " AND " + u.DeletedAt + " IS NULL"
	}
	var one int
	err := m.DB.QueryRowContext(ctx, q, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// passwordCurrent is AuthenticateSession's check, made read-only.
func (m *SessionManager) passwordCurrent(ctx context.Context, s *Session) (bool, error) {
	hash, found, err := m.storedPassword(ctx, s.UserID)
	if err != nil || !found {
		return false, err
	}
	if hash == "" { // no password: Laravel skips the check, and login() stored no hash
		return s.PasswordHash == "", nil
	}
	return passwordMatches(m.HashKey, hash, s.PasswordHash), nil
}

// storedPassword reads the user's password hash. found is false when there is no such user, or the export could
// not describe where users are.
func (m *SessionManager) storedPassword(ctx context.Context, id string) (hash string, found bool, err error) {
	u := m.Cfg.Users
	if u == nil {
		return "", false, nil
	}
	if m.DB == nil {
		return "", false, errors.New("laneshift: this app uses AuthenticateSession: checking password_hash needs a *sql.DB")
	}
	if !identOK(u.Table) || !identOK(u.ID) || !identOK(u.Password) {
		return "", false, errors.New("laneshift: bad users table or column name")
	}
	var v sql.NullString
	err = m.DB.QueryRowContext(ctx, "SELECT "+u.Password+" FROM "+u.Table+" WHERE "+u.ID+" = "+m.ph(1), id).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v.String, err == nil, err
}

func (m *SessionManager) guard() string {
	if m.Cfg.Guard == "" {
		return "web"
	}
	return m.Cfg.Guard
}

// sanctumCookie reports whether the session cookie may log anyone in on an API request. PHP starts no session for
// one that is not from a stateful frontend, so neither do the lanes.
func (m *SessionManager) sanctumCookie(r *http.Request) bool {
	return m.Cfg.SanctumStateful == nil || fromStatefulFrontend(m.Cfg.SanctumStateful, r)
}

// sanctumCurrent is Sanctum's AuthenticateSession, for requests sanctumCookie accepted: only a session that holds a
// password hash can fail it (a user without a password is compared as the empty string, as PHP does).
func (m *SessionManager) sanctumCurrent(r *http.Request, s *Session) (bool, error) {
	if !m.Cfg.SanctumAuthenticateSession {
		return true, nil
	}
	if v, ok := s.Data.Get("password_hash_" + m.guard()); !ok || v == nil {
		return true, nil
	}
	hash, found, err := m.storedPassword(r.Context(), s.UserID)
	if err != nil || !found {
		return false, err
	}
	return passwordMatches(m.HashKey, hash, s.PasswordHash), nil
}

// fromStatefulFrontend is EnsureFrontendRequestsAreStateful::fromFrontend over the exported list.
func fromStatefulFrontend(stateful []string, r *http.Request) bool {
	domain := r.Header.Get("Referer")
	if domain == "" || domain == "0" {
		domain = r.Header.Get("Origin")
	}
	if domain == "" {
		return false
	}
	domain = strings.Replace(strings.Replace(domain, "https://", "", 1), "http://", "", 1)
	if !strings.HasSuffix(domain, "/") {
		domain += "/"
	}
	for _, uri := range stateful {
		if uri == "__SANCTUM_CURRENT_REQUEST_HOST__" {
			uri = r.Host
		}
		if uri != "" && GlobMatch(strings.TrimSpace(uri)+"/*", domain) {
			return true
		}
	}
	return false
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

// VerifyCSRF mirrors PreventRequestForgery: the origin check when the export enables it, else
// `input('_token') ?: X-CSRF-TOKEN`, else the decrypted X-XSRF-TOKEN, must equal the session `_token`.
// Method exemptions are the middleware's job.
func (m *SessionManager) VerifyCSRF(r *http.Request, s *Session) bool {
	if o := m.Cfg.OriginCheck; o != nil {
		switch site := r.Header.Get("Sec-Fetch-Site"); {
		case site == "same-origin", site == "same-site" && o.AllowSameSite:
			return true
		case o.OriginOnly:
			return false
		}
	}
	if s == nil || s.CSRFToken == "" {
		return false
	}
	tok := m.requestToken(r)
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.CSRFToken)) == 1
}

// VerifyCSRF is the package-level form for callers holding only an Encrypter
// (needed to read X-XSRF-TOKEN).
func VerifyCSRF(enc *Encrypter, r *http.Request, s *Session) bool {
	return (&SessionManager{Enc: enc}).VerifyCSRF(r, s)
}

// requestToken is getTokenFromRequest. PHP's `?:` also skips "0".
func (m *SessionManager) requestToken(r *http.Request) string {
	set := func(t string) bool { return t != "" && t != "0" }
	// input('_token'): the body's key wins over the query's
	t, ok := bodyToken(r)
	if !ok {
		t = r.URL.Query().Get("_token")
	}
	if set(t) {
		return t
	}
	if t = r.Header.Get("X-CSRF-TOKEN"); set(t) {
		return t
	}
	if h := r.Header.Get("X-XSRF-TOKEN"); h != "" && m.Enc != nil {
		if u, err := url.QueryUnescape(h); err == nil {
			h = u
		}
		if t, err := m.Enc.DecryptCookie("XSRF-TOKEN", h); err == nil {
			return t
		}
	}
	return ""
}

// bodyToken reads `_token` from a form or JSON body and restores the body; ok is whether the key is there.
// Up to 8MiB is buffered before any limit the handler sets.
func bodyToken(r *http.Request) (string, bool) {
	ct := r.Header.Get("Content-Type")
	isJSON := strings.Contains(ct, "/json") || strings.Contains(ct, "+json") // Request::isJson
	form := strings.HasPrefix(ct, "application/x-www-form-urlencoded")
	multi := strings.HasPrefix(ct, "multipart/form-data")
	if r.Body == nil || r.Body == http.NoBody || !isJSON && !form && !multi {
		return "", false
	}
	const max = 8 << 20
	body, err := io.ReadAll(io.LimitReader(r.Body, max))
	if err != nil {
		return "", false
	}
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
	switch {
	case isJSON:
		var o map[string]any
		if json.Unmarshal(body, &o) == nil {
			v, ok := o["_token"]
			t, isString := v.(string)
			if ok && !isString && v != nil && v != false {
				t = "-" // Laravel compares a non-string and refuses; no header rescues it
			}
			return t, ok
		}
	case form:
		if v, err := url.ParseQuery(string(body)); err == nil {
			return v.Get("_token"), v.Has("_token")
		}
	case multi:
		cp := r.Clone(r.Context())
		cp.Body = io.NopCloser(bytes.NewReader(body))
		if cp.ParseMultipartForm(max) == nil {
			v, ok := cp.PostForm["_token"]
			if ok && len(v) > 0 {
				return v[0], true
			}
		}
	}
	return "", false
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

// CookieNeedsCSRF is for groups that do not check CSRF (an API group): on an unsafe method a session cookie
// without CSRF proof logs nobody in. The stored session is not touched. Run it after Middleware.
func (m *SessionManager) CookieNeedsCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if s := FromContext(r.Context()); s != nil && s.Authenticated() && !m.VerifyCSRF(r, s) {
				guest := *s
				guest.UserID = ""
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &guest))
			}
		}
		// statefulApi() runs Sanctum's password check on the api group, whether or not the route needs a user.
		if s := FromContext(r.Context()); s != nil && s.Authenticated() {
			ok, err := true, error(nil)
			if !m.sanctumCookie(r) {
				guest := *s
				guest.UserID = ""
				r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &guest))
			} else {
				ok, err = m.sanctumCurrent(r, s)
			}
			switch {
			case err != nil:
				writeMessage(w, http.StatusInternalServerError, "Server Error")
				return
			case !ok:
				writeMessage(w, http.StatusUnauthorized, "Unauthenticated.")
				return
			}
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
