package laneshift

// Laravel's `file` and `cookie` session stores, and `session.encrypt`.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (m *SessionManager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *SessionManager) lifetime() time.Duration {
	if m.Cfg.Lifetime <= 0 {
		return 120 * time.Minute
	}
	return time.Duration(m.Cfg.Lifetime) * time.Minute
}

// open decrypts a stored payload when session.encrypt is on (the cache store's second serialize() is already
// undone). A payload that does not decrypt is no session: Laravel reads it as an empty one.
func (m *SessionManager) open(raw []byte) ([]byte, error) {
	if !m.Cfg.Encrypt {
		return raw, nil
	}
	plain, err := m.Enc.Decrypt(string(raw))
	if err != nil {
		return nil, ErrNoSession
	}
	v, err := PHPUnserialize(plain)
	s, ok := v.(string)
	if err != nil || !ok {
		return nil, ErrNoSession
	}
	return []byte(s), nil
}

// seal is the reverse: the payload as the store holds it.
func (m *SessionManager) seal(a *Array, isJSON, double bool) ([]byte, error) {
	if !m.Cfg.Encrypt {
		return encodeSession(a, isJSON, double)
	}
	inner, err := encodeSession(a, isJSON, false)
	if err != nil {
		return nil, err
	}
	s, err := PHPSerialize(string(inner))
	if err != nil {
		return nil, err
	}
	enc, err := m.Enc.Encrypt(s)
	if err != nil || !double {
		return []byte(enc), err
	}
	return PHPSerialize(enc)
}

// ---- file store ----

// validSessionID is Store::isValidId: what may name a file (or a cookie).
func validSessionID(id string) bool {
	return len(id) == 40 && strings.IndexFunc(id, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9')
	}) < 0
}

// openFile locks <session.files>/<id> and returns its body. A missing or expired file is ErrNoSession; a missing
// directory is an error, because it means the lane does not see PHP's filesystem.
func (m *SessionManager) openFile(id string, write bool) (*os.File, []byte, error) {
	if !validSessionID(id) {
		return nil, nil, ErrNoSession
	}
	flag := os.O_RDONLY
	if write {
		flag = os.O_RDWR // never O_CREATE: a session PHP destroyed stays destroyed
	}
	f, err := os.OpenFile(filepath.Join(m.Cfg.Files, id), flag, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if st, serr := os.Stat(m.Cfg.Files); serr == nil && st.IsDir() {
			return nil, nil, ErrNoSession
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("laneshift: session file in %q (file sessions need the filesystem PHP writes to): %w", m.Cfg.Files, err)
	}
	body, err := m.readLocked(f, write)
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, body, nil
}

func (m *SessionManager) readLocked(f *os.File, exclusive bool) ([]byte, error) {
	if err := flock(f, exclusive); err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// FileSessionHandler::read: mtime within the lifetime.
	if st.ModTime().Unix() < m.now().Add(-m.lifetime()).Unix() {
		return nil, ErrNoSession
	}
	body, err := io.ReadAll(f)
	if err == nil && len(body) == 0 {
		err = ErrNoSession
	}
	return body, err
}

func (m *SessionManager) readFile(id string) ([]byte, error) {
	m.sweep()
	f, body, err := m.openFile(id, false)
	if err != nil {
		return nil, err
	}
	return body, f.Close()
}

// updateFile is a read-modify-write under the file's exclusive lock.
func (m *SessionManager) updateFile(id string, fn func(raw []byte) ([]byte, error)) error {
	f, raw, err := m.openFile(id, true)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := fn(raw)
	if err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(out, 0)
	return err
}

// sweep is Laravel's garbage collection lottery, so expired files still go when most traffic is on lanes. Only
// names shaped like a session id are touched.
func (m *SessionManager) sweep() {
	l := m.Cfg.Lottery
	if len(l) != 2 || l[1] <= 0 || rand.IntN(l[1])+1 > l[0] {
		return
	}
	dir, cutoff := m.Cfg.Files, m.now().Add(-m.lifetime()).Unix()
	go func() {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if i, err := e.Info(); err == nil && i.Mode().IsRegular() && validSessionID(e.Name()) && i.ModTime().Unix() <= cutoff {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}()
}

// ---- cookie store ----

var errCookieNeedsRequest = errors.New("laneshift: the cookie session store lives in the request: use Load or ReadSessionState")

// readCookie is CookieSessionHandler::read: a second cookie named after the session id holds
// {"data": payload, "expires": unix}.
func (m *SessionManager) readCookie(r *http.Request, id string) ([]byte, error) {
	if r == nil {
		return nil, errCookieNeedsRequest
	}
	c, err := r.Cookie(id)
	if err != nil {
		return nil, ErrNoSession
	}
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return nil, ErrNoSession
	}
	plain, err := m.Enc.DecryptCookie(id, v)
	if err != nil {
		return nil, ErrNoSession
	}
	var p struct {
		Data    string `json:"data"`
		Expires int64  `json:"expires"`
	}
	if json.Unmarshal([]byte(plain), &p) != nil || p.Data == "" || m.now().Unix() > p.Expires {
		return nil, ErrNoSession
	}
	return []byte(p.Data), nil
}

// setSessionCookie (re)writes the data cookie on h, with the attributes Laravel's cookie jar uses.
func (m *SessionManager) setSessionCookie(h http.Header, id string, payload []byte, https bool) error {
	b, err := json.Marshal(map[string]any{"data": string(payload), "expires": m.now().Add(m.lifetime()).Unix()})
	if err != nil {
		return err
	}
	value, err := m.Enc.EncryptCookie(id, string(b))
	if err != nil {
		return err
	}
	c := &http.Cookie{Name: id, Value: url.QueryEscape(value), Path: m.Cfg.Path, Domain: m.Cfg.Domain, HttpOnly: true, Secure: https}
	if c.Path == "" {
		c.Path = "/"
	}
	if m.Cfg.Secure != nil {
		c.Secure = *m.Cfg.Secure
	}
	if !m.Cfg.ExpireOnClose {
		c.MaxAge = int(m.lifetime() / time.Second)
	}
	switch strings.ToLower(m.Cfg.SameSite) {
	case "lax":
		c.SameSite = http.SameSiteLaxMode
	case "strict":
		c.SameSite = http.SameSiteStrictMode
	case "none":
		c.SameSite = http.SameSiteNoneMode
	}
	var others []string
	for _, v := range h.Values("Set-Cookie") {
		if !strings.HasPrefix(v, id+"=") {
			others = append(others, v)
		}
	}
	h["Set-Cookie"] = append(others, c.String())
	return nil
}
