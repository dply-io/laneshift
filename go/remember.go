package laneshift

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Laravel's "remember me", as SessionGuard reads and writes it: the cookie holds `id|token|HMAC(password hash)`.

// RememberCookie is SessionGuard::getRecallerName().
func (m *SessionManager) RememberCookie() string {
	return "remember_" + m.guard() + "_" + sessionGuardHash
}

// phpBlank is PHP's trim($s) === "".
func phpBlank(s string) bool { return strings.Trim(s, " \t\n\r\x00\x0b") == "" }

// rememberRow reads the user's password hash and remember token. found is false for no such (or a soft-deleted)
// user, or when the export names no remember token column: nobody is remembered then.
func (m *SessionManager) rememberRow(ctx context.Context, id string) (password, token sql.NullString, found bool, err error) {
	u := m.Cfg.Users
	if u == nil || u.RememberToken == "" || m.DB == nil {
		return password, token, false, nil
	}
	if !identOK(u.Table) || !identOK(u.ID) || !identOK(u.Password) || !identOK(u.RememberToken) || u.DeletedAt != "" && !identOK(u.DeletedAt) {
		return password, token, false, errors.New("laneshift: bad users table or column name")
	}
	q := "SELECT " + u.Password + ", " + u.RememberToken + " FROM " + u.Table + " WHERE " + u.ID + " = " + m.ph(1)
	if u.DeletedAt != "" {
		q += " AND " + u.DeletedAt + " IS NULL"
	}
	err = m.DB.QueryRowContext(ctx, q, id).Scan(&password, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return password, token, false, nil
	}
	return password, token, err == nil, err
}

// Recall returns the id of the user a remember cookie logs in, or "" for none, as SessionGuard::userFromRecaller
// does. value is the decrypted cookie ([Encrypter.DecryptCookie]).
func (m *SessionManager) Recall(ctx context.Context, value string) (string, error) {
	parts := strings.Split(value, "|")
	if len(parts) < 3 || phpBlank(parts[0]) || phpBlank(parts[1]) {
		return "", nil
	}
	password, token, found, err := m.rememberRow(ctx, parts[0])
	if err != nil || !found {
		return "", err
	}
	// an empty (or "0") token is falsy to PHP, and a user without a password is never remembered
	if token.String == "" || token.String == "0" || subtle.ConstantTimeCompare([]byte(token.String), []byte(parts[1])) != 1 {
		return "", nil
	}
	if !password.Valid || !passwordMatches(m.HashKey, password.String, parts[2]) {
		return "", nil
	}
	return parts[0], nil
}

// Recaller returns the remember cookie's value for a user who just logged in with "remember me", giving them a
// remember token if they have none. It is "" when Laravel could not remember them: no password, or no such user.
// The caller encrypts it under [SessionManager.RememberCookie] and must only call this for a checked login.
func (m *SessionManager) Recaller(ctx context.Context, userID string) (string, error) {
	password, token, found, err := m.rememberRow(ctx, userID)
	if err != nil || !found || password.String == "" {
		return "", err
	}
	if token.String == "" || token.String == "0" {
		raw := make([]byte, 30)
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		token.String = hex.EncodeToString(raw)
		u := m.Cfg.Users
		q := "UPDATE " + u.Table + " SET " + u.RememberToken + " = " + m.ph(1) + " WHERE " + u.ID + " = " + m.ph(2)
		if _, err := m.DB.ExecContext(ctx, q, token.String, userID); err != nil {
			return "", err
		}
	}
	mac := hmac.New(sha256.New, []byte(m.HashKey))
	mac.Write([]byte(password.String))
	return userID + "|" + token.String + "|" + hex.EncodeToString(mac.Sum(nil)), nil
}

// recallRequest is Recall over the request's own cookie.
func (m *SessionManager) recallRequest(r *http.Request) (string, error) {
	c, err := r.Cookie(m.RememberCookie())
	if err != nil || m.Enc == nil {
		return "", nil
	}
	v, err := url.QueryUnescape(c.Value)
	if err != nil {
		return "", nil
	}
	value, err := m.Enc.DecryptCookie(m.RememberCookie(), v)
	if err != nil {
		return "", nil
	}
	return m.Recall(r.Context(), value)
}
