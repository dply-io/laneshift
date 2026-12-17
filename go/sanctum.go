package laneshift

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrUnauthenticated is returned when a request carries no valid Sanctum token or session.
var ErrUnauthenticated = errors.New("laneshift: unauthenticated")

// AccessToken is a row of Sanctum's personal_access_tokens table.
type AccessToken struct {
	ID            int64
	TokenableType string // e.g. App\Models\User
	TokenableID   string
	Name          string
	Abilities     []string
	LastUsedAt    *time.Time
	ExpiresAt     *time.Time
	CreatedAt     time.Time
	// Transient marks a stateful (session) login: like Sanctum's TransientToken it can do everything.
	Transient bool
}

// Can reports whether the token has an ability ('*' means all), like PersonalAccessToken::can.
func (t *AccessToken) Can(ability string) bool {
	if t.Transient {
		return true
	}
	for _, a := range t.Abilities {
		if a == "*" || a == ability {
			return true
		}
	}
	return false
}

// Cant is the negation of Can.
func (t *AccessToken) Cant(ability string) bool { return !t.Can(ability) }

// Sanctum authenticates requests against Laravel Sanctum's personal_access_tokens
// table: `Authorization: Bearer <id>|<plain>`, the stored value is sha256(plain),
// compared in constant time, with Sanctum's expiry rules.
type Sanctum struct {
	DB *sql.DB
	// Table defaults to personal_access_tokens.
	Table string
	// Expiration mirrors config('sanctum.expiration') (zero = tokens never age out).
	Expiration time.Duration
	// TokenPrefix mirrors config('sanctum.token_prefix'); only used when creating tokens.
	TokenPrefix string
	// TokenableType is the only model class whose tokens are accepted (Sanctum's provider check), default
	// App\Models\User. Its row must exist in UsersTable and not be soft-deleted.
	TokenableType string
	// UsersTable is TokenableType's table, default users.
	UsersTable string
	// TrackLastUsed updates last_used_at on every authenticated request, like Sanctum (default true via NewSanctum).
	TrackLastUsed bool
	// Sessions enables the stateful (SPA) fallback: a logged-in Laravel session counts as
	// authenticated, as with Sanctum's `web` guard check. Like EnsureFrontendRequestsAreStateful
	// it only applies to requests whose Origin/Referer host matches StatefulDomains (empty = the
	// fallback is off), and unsafe methods must also carry a valid CSRF token.
	Sessions *SessionManager
	// StatefulDomains mirrors config('sanctum.stateful'): host or host:port patterns, `*` wildcard.
	StatefulDomains []string
	// SessionTokenableType is the model class the session guard authenticates (the guard's provider
	// model), default App\Models\User. When TokenableType is set the session fallback is refused unless
	// they are equal.
	SessionTokenableType string
	// Location is the timezone timestamps are stored in (Laravel's app.timezone; default UTC).
	Location *time.Location
	// Placeholder renders bind parameters ("?" default, PgPlaceholder for PostgreSQL).
	Placeholder func(n int) string
	// Now overrides the clock (tests).
	Now func() time.Time
}

// NewSanctum returns a Sanctum authenticator with Sanctum's defaults.
func NewSanctum(db *sql.DB) *Sanctum {
	return &Sanctum{DB: db, TrackLastUsed: true}
}

func (s *Sanctum) table() string {
	if s.Table == "" {
		return "personal_access_tokens"
	}
	return s.Table
}

func (s *Sanctum) ph(n int) string {
	if s.Placeholder != nil {
		return s.Placeholder(n)
	}
	return "?"
}

func (s *Sanctum) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sanctum) loc() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.UTC
}

// BearerToken is Request::bearerToken().
func BearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	// strripos, folding ASCII only so the index still fits h
	low := []byte(h)
	for i, c := range low {
		if c >= 'A' && c <= 'Z' {
			low[i] = c + 'a' - 'A'
		}
	}
	i := bytes.LastIndex(low, []byte("bearer "))
	if i < 0 {
		return ""
	}
	tok, _, _ := strings.Cut(h[i+len("bearer "):], ",")
	return tok
}

func validBearerShape(tok string) bool {
	if tok == "" {
		return false
	}
	if i := strings.Index(tok, "|"); i >= 0 {
		id, rest := tok[:i], tok[i+1:]
		if id == "" || rest == "" {
			return false
		}
		for _, c := range id {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

const tokenCols = "id, tokenable_type, tokenable_id, name, abilities, last_used_at, expires_at, created_at"

type rowScanner interface{ Scan(...any) error }

func (s *Sanctum) scan(row rowScanner) (*AccessToken, string, error) {
	var (
		t                        AccessToken
		tid                      any
		abil, last, exp, created sql.NullString
		hash                     string
	)
	// Select the hash last so scan() serves both lookups.
	if err := row.Scan(&t.ID, &t.TokenableType, &tid, &t.Name, &abil, &last, &exp, &created, &hash); err != nil {
		return nil, "", err
	}
	t.TokenableID = fmt.Sprint(tid)
	if b, ok := tid.([]byte); ok {
		t.TokenableID = string(b)
	}
	if abil.Valid && abil.String != "" {
		if err := json.Unmarshal([]byte(abil.String), &t.Abilities); err != nil {
			return nil, "", fmt.Errorf("laneshift: bad token abilities: %w", err)
		}
	}
	t.LastUsedAt = s.parseTime(last)
	t.ExpiresAt = s.parseTime(exp)
	if t.ExpiresAt == nil && exp.Valid && exp.String != "" {
		t.ExpiresAt = &time.Time{} // unreadable is expired, never "no expiry"
	}
	if c := s.parseTime(created); c != nil {
		t.CreatedAt = *c
	}
	return &t, hash, nil
}

var timeLayouts = []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05.999999999-07:00", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999", "2006-01-02"}

func (s *Sanctum) parseTime(n sql.NullString) *time.Time {
	if !n.Valid || n.String == "" {
		return nil
	}
	// Drivers that decode a zone-less column into a time.Time label the wall clock "Z"; it is loc()'s.
	v := strings.TrimSuffix(n.String, "Z")
	for _, l := range timeLayouts {
		if t, err := time.ParseInLocation(l, v, s.loc()); err == nil {
			return &t
		}
	}
	return nil
}

// FindToken is PersonalAccessToken::findToken: `id|plain` looks the row up by id and
// compares sha256(plain) in constant time; a bare token is looked up by its hash.
func (s *Sanctum) FindToken(ctx context.Context, plain string) (*AccessToken, error) {
	if !identOK(s.table()) {
		return nil, errors.New("laneshift: bad token table name")
	}
	want := ""
	var row rowScanner
	if i := strings.Index(plain, "|"); i >= 0 {
		id, err := strconv.ParseInt(plain[:i], 10, 64)
		if err != nil {
			return nil, ErrUnauthenticated
		}
		want = sha256Hex(plain[i+1:])
		row = s.DB.QueryRowContext(ctx, "SELECT "+tokenCols+", token FROM "+s.table()+" WHERE id = "+s.ph(1), id)
	} else {
		want = sha256Hex(plain)
		row = s.DB.QueryRowContext(ctx, "SELECT "+tokenCols+", token FROM "+s.table()+" WHERE token = "+s.ph(1), want)
	}
	t, hash, err := s.scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) != 1 {
		return nil, ErrUnauthenticated
	}
	return t, nil
}

func orUserModel(class string) string {
	if class == "" {
		return `App\Models\User`
	}
	return class
}

func (s *Sanctum) valid(t *AccessToken) bool {
	now := s.now()
	if s.Expiration > 0 && !t.CreatedAt.After(now.Add(-s.Expiration)) {
		return false
	}
	if t.ExpiresAt != nil && !t.ExpiresAt.After(now) { // isPast()
		return false
	}
	return t.TokenableType == orUserModel(s.TokenableType)
}

// userLive reports whether the token's owner still exists and is not soft-deleted.
func (s *Sanctum) userLive(ctx context.Context, id string) (bool, error) {
	table := s.UsersTable
	if table == "" {
		table = "users"
	}
	if !identOK(table) {
		return false, errors.New("laneshift: bad users table name")
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT * FROM "+table+" WHERE id = "+s.ph(1), id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil || !rows.Next() {
		return false, errors.Join(err, rows.Err())
	}
	vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return false, err
	}
	for i, c := range cols {
		if strings.EqualFold(c, "deleted_at") && vals[i] != nil {
			return false, nil
		}
	}
	return true, nil
}

// Authenticate resolves the caller: a logged-in Laravel session first (when Sessions is set),
// then the bearer token. It returns ErrUnauthenticated for anything else.
func (s *Sanctum) Authenticate(r *http.Request) (*AccessToken, error) {
	if at, err := s.sessionToken(r); at != nil || err != nil {
		return at, err
	}
	tok := BearerToken(r)
	if !validBearerShape(tok) {
		return nil, ErrUnauthenticated
	}
	t, err := s.FindToken(r.Context(), tok)
	if err != nil {
		return nil, err
	}
	if !s.valid(t) {
		return nil, ErrUnauthenticated
	}
	if live, err := s.userLive(r.Context(), t.TokenableID); err != nil {
		return nil, err
	} else if !live {
		return nil, ErrUnauthenticated
	}
	if s.TrackLastUsed {
		now := s.now().In(s.loc()).Format("2006-01-02 15:04:05")
		// Like forceFill(['last_used_at' => now()])->save(): bumps updated_at as well.
		if _, err := s.DB.ExecContext(r.Context(), "UPDATE "+s.table()+" SET last_used_at = "+s.ph(1)+", updated_at = "+s.ph(2)+" WHERE id = "+s.ph(3), now, now, t.ID); err != nil {
			return nil, err
		}
		n := s.now()
		t.LastUsedAt = &n
	}
	return t, nil
}

// fromFrontend is Sanctum's EnsureFrontendRequestsAreStateful::fromFrontend: the Referer (else
// Origin) host[:port] must match one of the stateful patterns.
func (s *Sanctum) fromFrontend(r *http.Request) bool {
	src := r.Header.Get("Referer")
	if src == "" {
		src = r.Header.Get("Origin")
	}
	if src == "" {
		return false
	}
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return false
	}
	for _, d := range s.StatefulDomains {
		if d != "" && (GlobMatch(d, u.Host) || (u.Port() != "" && GlobMatch(d, u.Hostname()) && !strings.Contains(d, ":"))) {
			return true
		}
	}
	return false
}

func (s *Sanctum) sessionToken(r *http.Request) (*AccessToken, error) {
	if s.Sessions == nil || len(s.StatefulDomains) == 0 || !s.fromFrontend(r) || !s.Sessions.sanctumCookie(r) {
		return nil, nil
	}
	if s.TokenableType != "" && orUserModel(s.SessionTokenableType) != s.TokenableType {
		return nil, nil
	}
	sess := FromContext(r.Context())
	if sess == nil {
		var err error
		if sess, err = s.Sessions.Load(r); err != nil {
			return nil, nil
		}
	}
	if !sess.Authenticated() {
		return nil, nil
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		if !s.Sessions.VerifyCSRF(r, sess) {
			return nil, nil // cookie auth without CSRF proof is not accepted (falls through to bearer)
		}
	}
	// A changed password ends the request here: no bearer fallback, as the middleware throws.
	if ok, err := s.Sessions.sanctumCurrent(r, sess); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrUnauthenticated
	}
	return &AccessToken{TokenableType: orUserModel(s.SessionTokenableType), TokenableID: sess.UserID, Transient: true}, nil
}

const randAlnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// CreateToken issues a token exactly like HasApiTokens::createToken and returns
// the plain text (`<id>|<40 chars + crc32b checksum>`) to show the user once.
func (s *Sanctum) CreateToken(ctx context.Context, tokenableType, tokenableID, name string, abilities []string, expiresAt *time.Time) (string, *AccessToken, error) {
	if !identOK(s.table()) {
		return "", nil, errors.New("laneshift: bad token table name")
	}
	if abilities == nil {
		abilities = []string{"*"}
	}
	entropy := randomString(40)
	plain := s.TokenPrefix + entropy + fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(entropy)))
	ab, _ := json.Marshal(abilities)
	now := s.now().In(s.loc()).Format("2006-01-02 15:04:05")
	var exp any
	if expiresAt != nil {
		exp = expiresAt.In(s.loc()).Format("2006-01-02 15:04:05")
	}
	res, err := s.DB.ExecContext(ctx, "INSERT INTO "+s.table()+" (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at) VALUES ("+
		s.ph(1)+","+s.ph(2)+","+s.ph(3)+","+s.ph(4)+","+s.ph(5)+","+s.ph(6)+","+s.ph(7)+","+s.ph(8)+")",
		tokenableType, tokenableID, name, sha256Hex(plain), string(ab), exp, now, now)
	if err != nil {
		return "", nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", nil, err
	}
	t := &AccessToken{ID: id, TokenableType: tokenableType, TokenableID: tokenableID, Name: name, Abilities: abilities, ExpiresAt: expiresAt, CreatedAt: s.now()}
	return fmt.Sprintf("%d|%s", id, plain), t, nil
}

// Revoke deletes a token (Sanctum's $token->delete()).
func (s *Sanctum) Revoke(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM "+s.table()+" WHERE id = "+s.ph(1), id)
	return err
}

type tokenCtxKey struct{}

// TokenFromContext returns the token stored by Middleware (nil when unauthenticated).
func TokenFromContext(ctx context.Context) *AccessToken {
	t, _ := ctx.Value(tokenCtxKey{}).(*AccessToken)
	return t
}

// Middleware is `auth:sanctum` (+ `abilities:` when abilities are given): unauthenticated callers get
// 401 {"message":"Unauthenticated."}; callers whose token lacks one of the abilities get 403 with
// {"message":"Invalid ability provided."} like Sanctum's CheckAbilities.
func (s *Sanctum) Middleware(abilities ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t, err := s.Authenticate(r)
			switch {
			case errors.Is(err, ErrUnauthenticated):
				writeMessage(w, http.StatusUnauthorized, "Unauthenticated.")
				return
			case err != nil:
				writeMessage(w, http.StatusInternalServerError, "Server Error")
				return
			}
			for _, a := range abilities {
				if t.Cant(a) {
					writeMessage(w, http.StatusForbidden, "Invalid ability provided.")
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenCtxKey{}, t)))
		})
	}
}

func writeMessage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"message": msg})
}
