// Package laravelgo lets a Laravel Go (go.laravel.com) lane share the sessions PHP Laravel writes: the lane sees
// who is logged in, checks the same CSRF token, and can log users in and out, in the format PHP reads.
//
// It is a module of its own, so the framework is not a dependency of github.com/dply-io/laneshift/go.
package laravelgo

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	laneshift "github.com/dply-io/laneshift/go"
	"go.laravel.com/session"
	"go.laravel.com/validation"
)

const (
	// carried holds, inside the framework's payload, what Read presented and the bytes PHP had stored, so that
	// Write can tell what the request changed. A flushed session loses it.
	carried = "_laneshift"
	// loggedIn is the user the framework's guard holds, signed by [Session]: what lets a user without a password
	// log in.
	loggedIn = "_laneshift_login"
	// held says PHP's session names a user whose login no longer counts, so no remember cookie may log one in.
	held = "_laneshift_held"
	// guardHash is sha1('Illuminate\\Auth\\SessionGuard'), the end of the key PHP keeps the user's id under.
	guardHash = "59ba36addc2b2f9401580f014c7f58ea4e30989d"
)

// Store is a [session.Store] over PHP's sessions.
type Store struct {
	// ReadOnly makes Write and Destroy do nothing, for a lane marked read_only_session.
	ReadOnly bool

	sessions     *laneshift.SessionManager
	key          []byte
	passwordHash func(ctx context.Context, userID string) (string, error)
}

var _ interface {
	session.Store
	session.UserSessions
} = (*Store)(nil)

// New wraps a session manager (redis or database driver). passwordHash returns the password column of a user, or
// "" for no such user; the framework needs it to accept the login.
//
// Register it under the driver name PHP uses, which replaces the framework's own store:
//
//	laravel.Options{SessionStores: map[string]session.Store{"redis": store}}
func New(sessions *laneshift.SessionManager, passwordHash func(context.Context, string) (string, error)) (*Store, error) {
	if sessions.Cfg.Encrypt {
		return nil, errors.New("laneshift: SESSION_ENCRYPT must be off to share sessions with Laravel Go")
	}
	if d := sessions.Cfg.Driver; d != "redis" && d != "database" {
		return nil, fmt.Errorf("laneshift: only the redis and database session drivers can be shared, not %q", d)
	}
	// the framework signs password fingerprints with the key's bytes
	key := []byte(sessions.HashKey)
	if b64, ok := strings.CutPrefix(sessions.HashKey, "base64:"); ok {
		var err error
		if key, err = base64.StdEncoding.DecodeString(b64); err != nil {
			return nil, fmt.Errorf("laneshift: bad APP_KEY: %w", err)
		}
	}
	return &Store{sessions: sessions, key: key, passwordHash: passwordHash}, nil
}

// payload is the framework's stored session.
type payload struct {
	Token       string         `json:"token"`
	Data        map[string]any `json:"data"`
	FlashNew    []string       `json:"flash_new"`
	FlashOld    []string       `json:"flash_old"`
	PreviousURL string         `json:"previous_url"`
}

func decode(b []byte) (p payload, err error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber() // integers stay integers in PHP
	err = d.Decode(&p)
	return p, err
}

// Read returns PHP's session in the framework's payload format.
func (s *Store) Read(ctx context.Context, id string) ([]byte, error) {
	php, err := s.sessions.LoadByID(ctx, id)
	if errors.Is(err, laneshift.ErrNoSession) {
		return nil, nil
	}
	if err != nil {
		// Answering "no session" here would send the browser a new cookie and log the user out of PHP.
		return nil, err
	}
	p := payload{Token: php.CSRFToken, Data: map[string]any{}}
	for i, k := range php.Data.Keys {
		switch name, v := fmt.Sprint(k), php.Data.Values[i]; name {
		case "_token", "_auth", "password_hash_web", "login_web_" + guardHash, carried, loggedIn, held:
		case "_flash":
			flash := plain(v)
			if m, ok := flash.(map[string]any); ok {
				p.FlashNew, p.FlashOld = stringList(m["new"]), stringList(m["old"])
			}
		case "_previous":
			if m, ok := plain(v).(map[string]any); ok {
				p.PreviousURL, _ = m["url"].(string)
			}
		case "errors":
			if bags := laneshift.ParseErrors(v); len(bags) > 0 {
				p.Data[name] = fieldErrors(bags)
			}
		default:
			p.Data[name] = plain(v)
		}
	}
	if php.UserID != "" {
		fingerprint, err := s.hashOf(ctx, php.UserID, s.key)
		if err != nil {
			return nil, err
		}
		// A user without a password, whose fingerprint the framework takes over "". The session manager has to
		// have found them in the users table: passwordHash says "" for no such user too.
		if fingerprint == "" && s.sessions.Cfg.Users != nil && s.sessions.DB != nil {
			fingerprint = sign(s.key, "")
		}
		if fingerprint != "" {
			p.Data["_auth"] = map[string]any{"web": map[string]any{"id": php.UserID, "fingerprint": fingerprint}}
		}
	}
	if php.LoginRefused {
		p.Data[held] = true
	}
	view, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(carry{View: view, Raw: php.Raw})
	if err != nil {
		return nil, err
	}
	p.Data[carried] = base64.StdEncoding.EncodeToString(body) + "." + s.mac(body)
	return json.Marshal(p)
}

type carry struct {
	View json.RawMessage `json:"view"`
	Raw  []byte          `json:"raw"`
}

func (s *Store) mac(body []byte) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte("laneshift-carried\x00"))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// open checks and reads what Read carried. The lane's own code can write any session key, this one included, and
// its bytes end up in PHP's store: so only what Read signed is taken.
func (s *Store) open(v any) (was payload, base []byte, err error) {
	sealed, _ := v.(string)
	encoded, mac, _ := strings.Cut(sealed, ".")
	body, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !hmac.Equal([]byte(mac), []byte(s.mac(body))) {
		return was, nil, errors.New("laneshift: the session key " + carried + " was changed; it is reserved")
	}
	var c carry
	if err := json.Unmarshal(body, &c); err != nil {
		return was, nil, err
	}
	was, err = decode(c.View)
	return was, c.Raw, err
}

// reserved keys are PHP's or the framework's. A session write by name never changes them: a route that lets a
// visitor pick a key must not let them pick who they are. Login and logout go through writeAuth.
func reserved(key string) bool {
	switch key {
	case carried, loggedIn, held, "_auth", "_token", "_flash", "_previous":
		return true
	}
	// password_hash_<guard>, and SessionGuard::getName(): login_<guard>_<sha1>
	return strings.HasPrefix(key, "password_hash_") ||
		strings.HasPrefix(key, "login_") && len(key)-strings.LastIndexByte(key, '_') == 41
}

// same compares two values as the framework holds them, where every number is a float64.
func same(a, b any) bool {
	floats := func(v any) (out any) {
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(floats(a), floats(b))
}

// hashOf signs the user's stored password hash, or returns "" for no such user or no password.
func (s *Store) hashOf(ctx context.Context, userID string, key []byte) (string, error) {
	hash, err := s.passwordHash(ctx, userID)
	if err != nil || hash == "" {
		return "", err
	}
	return sign(key, hash), nil
}

func sign(key []byte, value string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

// loginProof is what [Session] stores for the user the framework logged in.
func (s *Store) loginProof(userID string) string { return s.mac([]byte("login\x00" + userID)) }

// Write stores what the request changed, the way PHP Laravel reads it.
func (s *Store) Write(ctx context.Context, id string, encoded []byte, write session.Write) error {
	if s.ReadOnly {
		return nil
	}
	now, err := decode(encoded)
	if err != nil {
		return fmt.Errorf("laneshift: bad session payload: %w", err)
	}
	w := laneshift.SessionWrite{Existing: write.Existing, IP: write.IP, UserAgent: write.UserAgent, Set: map[string]any{}}

	var was payload
	if sealed, ok := now.Data[carried]; ok {
		if was, w.Base, err = s.open(sealed); err != nil {
			return err
		}
	} else {
		w.Replace = true // a new session, or one this request flushed
	}

	for k, v := range now.Data {
		if before, ok := was.Data[k]; !reserved(k) && (!ok || !same(v, before)) {
			w.Set[k] = v
		}
	}
	for k := range was.Data {
		if _, ok := now.Data[k]; !ok && !reserved(k) {
			w.Remove = append(w.Remove, k)
		}
	}
	if _, changed := w.Set["errors"]; changed {
		if bags, err := errorBags(w.Set["errors"]); err == nil {
			delete(w.Set, "errors")
			w.Errors = bags
		}
	}
	if now.Token != was.Token {
		w.Set["_token"] = now.Token
	}
	if !slices.Equal(now.FlashNew, was.FlashNew) || !slices.Equal(now.FlashOld, was.FlashOld) {
		w.Set["_flash"] = map[string]any{"old": anyList(now.FlashOld), "new": anyList(now.FlashNew)}
	}
	if now.PreviousURL != was.PreviousURL {
		w.Set["_previous"] = map[string]any{"url": now.PreviousURL}
	}
	proof, _ := now.Data[loggedIn].(string)
	if err := s.writeAuth(ctx, &w, login(now), login(was), proof); err != nil {
		return err
	}
	return s.sessions.Write(ctx, id, w)
}

type auth struct{ id, fingerprint string }

func login(p payload) (a auth) {
	m, _ := p.Data["_auth"].(map[string]any)
	web, _ := m["web"].(map[string]any)
	if web != nil {
		if web["id"] != nil {
			a.id = fmt.Sprint(web["id"])
		}
		a.fingerprint, _ = web["fingerprint"].(string)
	}
	return a
}

// writeAuth turns a login or logout into PHP's two keys. A login the request did not touch is left as PHP
// stored it: a lane visit must not re-sign a password hash that changed, or log out an id it cannot read.
func (s *Store) writeAuth(ctx context.Context, w *laneshift.SessionWrite, now, was auth, proof string) error {
	if now == was {
		w.UserID = now.id
		return nil
	}
	// _auth is a session key like any other to the lane's code. Only the framework's own login can compute the
	// fingerprint, so anything else ends the login instead of naming a user. Users without a password all share
	// one fingerprint: for them [Session] must also have seen the framework log this one in.
	password := false
	if now.id != "" {
		fingerprint, err := s.hashOf(ctx, now.id, s.key)
		if err != nil {
			return err
		}
		password = fingerprint != ""
		valid := password && hmac.Equal([]byte(fingerprint), []byte(now.fingerprint))
		if !password {
			valid = hmac.Equal([]byte(proof), []byte(s.loginProof(now.id))) && hmac.Equal([]byte(now.fingerprint), []byte(sign(s.key, "")))
		}
		if !valid {
			now.id = ""
		}
	}
	w.UserID = now.id
	if now.id == "" {
		w.Remove = append(w.Remove, "login_web_"+guardHash, "password_hash_web")
		return nil
	}
	var id any = now.id
	if n, err := strconv.ParseInt(now.id, 10, 64); err == nil {
		id = n
	}
	w.Set["login_web_"+guardHash] = id
	if !password { // as SessionGuard::login(), which keeps no password hash then
		w.Remove = append(w.Remove, "password_hash_web")
		return nil
	}
	// AuthenticateSession keys this one with APP_KEY as written
	hash, err := s.hashOf(ctx, now.id, []byte(s.sessions.HashKey))
	if err != nil {
		return err
	}
	w.Set["password_hash_web"] = hash
	return nil
}

// Destroy deletes the session: logout and id regeneration.
func (s *Store) Destroy(ctx context.Context, id string) error {
	if s.ReadOnly {
		return nil
	}
	return s.sessions.Destroy(ctx, id)
}

// DestroyOthers deletes the user's other sessions (database driver).
func (s *Store) DestroyOthers(ctx context.Context, userID, keep string) error {
	if s.ReadOnly {
		return nil
	}
	return s.sessions.DestroyOthers(ctx, userID, keep)
}

// fieldErrors is the framework's shape for errors: each bag a list, which keeps the fields' order.
func fieldErrors(bags laneshift.ErrorBags) map[string][]validation.FieldError {
	out := map[string][]validation.FieldError{}
	for name, fields := range bags {
		names := make([]string, 0, len(fields))
		for f := range fields {
			names = append(names, f)
		}
		slices.Sort(names)
		for _, f := range names {
			out[name] = append(out[name], validation.FieldError{Field: f, Messages: fields[f]})
		}
	}
	return out
}

func errorBags(v any) (laneshift.ErrorBags, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var stored map[string][]validation.FieldError
	if err := json.Unmarshal(b, &stored); err != nil {
		return nil, err
	}
	bags := laneshift.ErrorBags{}
	for name, fields := range stored {
		bags[name] = map[string][]string{}
		for _, f := range fields {
			bags[name][f.Field] = f.Messages
		}
	}
	return bags, nil
}

func stringList(v any) (out []string) {
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			out = append(out, fmt.Sprint(e))
		}
	case map[string]any: // a PHP list with gaps
		for _, e := range v {
			out = append(out, fmt.Sprint(e))
		}
	}
	return out
}

func anyList(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// plain turns decoded PHP values into what encoding/json writes.
func plain(v any) any {
	switch v := v.(type) {
	case *laneshift.Object:
		return plain(v.Props)
	case *laneshift.Array:
		if v == nil {
			return nil
		}
		list := make([]any, 0, v.Len())
		for i, k := range v.Keys {
			if n, ok := k.(int64); !ok || n != int64(i) {
				m := make(map[string]any, v.Len())
				for j, k := range v.Keys {
					m[fmt.Sprint(k)] = plain(v.Values[j])
				}
				return m
			}
			list = append(list, plain(v.Values[i]))
		}
		return list
	}
	return v
}
