package laneshift

// PHP's "remember me" on a lane, compared with the real SessionGuard case by case.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRememberMatchesSessionGuard(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "users.sqlite")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("create table users (id integer primary key, password text, remember_token text, deleted_at text, updated_at text)")
	exec("create table sessions (id text primary key, user_id integer, ip_address text, user_agent text, payload text, last_activity integer)")
	exec(`insert into users (id, password, remember_token, deleted_at) values
		(1, '$2y$ann', 'ann-token', null), (2, '$2y$bob', 'bob-token', null), (3, null, 'carol-token', null),
		(4, '', 'dan-token', null), (5, '$2y$eve', null, null), (6, '$2y$fay', '', null), (7, '$2y$gus', '0', null),
		(8, '$2y$hal', 'hal-token', '2026-01-01 00:00:00')`)

	cfg := &Config{}
	cfg.App.Key = testAppKey
	cfg.Session = SessionConfig{Driver: "database", Cookie: testCookie, Table: "sessions", Serialization: "php", Lifetime: 120,
		AuthenticateSession: true,
		Users:               &UserTable{Table: "users", ID: "id", Password: "password", RememberToken: "remember_token", DeletedAt: "deleted_at"}}
	m, err := NewSessionManager(cfg, nil, db)
	if err != nil {
		t.Fatal(err)
	}
	mac := func(password string) string {
		h := hmac.New(sha256.New, []byte(testAppKey))
		h.Write([]byte(password))
		return hex.EncodeToString(h.Sum(nil))
	}
	guard := func(args map[string]any) map[string]any {
		args["op"], args["sqlite"], args["app_key"] = "remember", file, testAppKey
		return php(t, args)
	}

	for value, user := range map[string]string{
		"1|ann-token|" + mac("$2y$ann"):            "1",
		"1|ann-token|$2y$ann":                      "1", // older Laravel put the hash itself
		"1|ann-token|" + mac("$2y$ann") + "|extra": "1",
		"1|ann-token|" + mac("$2y$bob"):            "",
		"1|ann-token|":                             "",
		"1|ann-token":                              "",
		"1|bob-token|" + mac("$2y$ann"):            "",
		"2|ann-token|" + mac("$2y$ann"):            "",
		"99|ann-token|" + mac("$2y$ann"):           "",
		"|ann-token|" + mac("$2y$ann"):             "",
		"1| |" + mac("$2y$ann"):                    "",
		"1":                                        "",
		"3|carol-token|":                           "", // NULL password: never
		"3|carol-token|" + mac(""):                 "",
		"4|dan-token|" + mac(""):                   "4", // an empty string is a password to Laravel
		"5||" + mac("$2y$eve"):                     "",
		"6| |" + mac("$2y$fay"):                    "",
		"7|0|" + mac("$2y$gus"):                    "",
		"8|hal-token|" + mac("$2y$hal"):            "", // soft-deleted
	} {
		if got := guard(map[string]any{"value": value})["user"]; got != user {
			t.Errorf("PHP: %q = %q, want %q", value, got, user)
		}
		got, err := m.Recall(ctx, value)
		if err != nil || got != user {
			t.Errorf("Go: %q = %q %v, want %q", value, got, err, user)
		}
	}
	if name := guard(map[string]any{"value": "x"})["name"]; name != m.RememberCookie() {
		t.Errorf("cookie name %q, PHP %q", m.RememberCookie(), name)
	}

	// PHP's own cookie, and ours as PHP reads it, a user with no token yet included
	real := guard(map[string]any{"login": 1})["value"].(string)
	if got, _ := m.Recall(ctx, real); got != "1" {
		t.Errorf("PHP's cookie %q = %q", real, got)
	}
	for _, id := range []string{"1", "5"} {
		ours, err := m.Recaller(ctx, id)
		if err != nil || guard(map[string]any{"value": ours})["user"] != id {
			t.Errorf("PHP refuses our cookie for %s: %q %v", id, ours, err)
		}
	}
	for _, id := range []string{"3", "4", "8", "99"} {
		if ours, err := m.Recaller(ctx, id); err != nil || ours != "" {
			t.Errorf("a cookie for %s: %q %v", id, ours, err)
		}
	}

	// Load: the cookie as the browser sends it
	seal := func(name, value string) *http.Cookie {
		v, err := m.Enc.EncryptCookie(name, value)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: name, Value: url.QueryEscape(v)}
	}
	load := func(cookies ...*http.Cookie) (*Session, error) {
		r, _ := http.NewRequest("GET", "/", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return m.Load(r)
	}
	remember := seal(m.RememberCookie(), real)
	s, err := load(remember)
	if err != nil || s.UserID != "1" || !s.ViaRemember || s.ID != "" || s.CSRFToken != "" {
		t.Fatalf("remembered: %+v %v", s, err)
	}
	post, _ := http.NewRequest("POST", "/", strings.NewReader(""))
	post.Header.Set("X-CSRF-TOKEN", "")
	if m.VerifyCSRF(post, s) {
		t.Error("CSRF passes with no session")
	}
	for what, c := range map[string]*http.Cookie{
		"encrypted for another name": {Name: m.RememberCookie(), Value: seal("other", real).Value},
		"not encrypted":              {Name: m.RememberCookie(), Value: url.QueryEscape(real)},
		"garbage":                    {Name: m.RememberCookie(), Value: "nope"},
	} {
		if s, err := load(c); !errors.Is(err, ErrNoSession) {
			t.Errorf("%s: %+v %v", what, s, err)
		}
	}

	session := func(login int, hash string) *http.Cookie {
		id := strings.Repeat("a", 40)
		set := map[string]any{"_token": "t", "password_hash_web": hash}
		if login != 0 {
			set["login_web_"+sessionGuardHash] = login
		}
		exec("delete from sessions")
		if err := m.Write(ctx, id, SessionWrite{Set: set}); err != nil {
			t.Fatal(err)
		}
		return seal(testCookie, id)
	}
	if s, err := load(session(2, mac("$2y$bob")), remember); err != nil || s.UserID != "2" || s.ViaRemember {
		t.Errorf("the session's user wins: %+v %v", s, err)
	}
	if s, err := load(session(0, ""), remember); err != nil || s.UserID != "1" || s.CSRFToken != "t" {
		t.Errorf("a guest session is remembered: %+v %v", s, err)
	}
	if s, err := load(session(99, ""), remember); err != nil || s.UserID != "1" {
		t.Errorf("a deleted session user: %+v %v", s, err)
	}
	if s, err := load(session(1, mac("$2y$old")), remember); err != nil || s.UserID != "" || !s.LoginRefused {
		t.Errorf("a stale session is not revived: %+v %v", s, err)
	}
	cfg.Session.Users.RememberToken = ""
	if s, err := load(remember); !errors.Is(err, ErrNoSession) {
		t.Errorf("no remember column: %+v %v", s, err)
	}
}
