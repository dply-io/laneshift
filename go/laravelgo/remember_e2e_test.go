package laravelgo_test

// Laravel's "remember me" and users without a password, checked on real PHP and on the lane alike.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	laneshift "github.com/dply-io/laneshift/go"
)

const remember = "remember_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"

// cookie is the value of one of the browser's cookies, or "".
func (b *browser) cookie(name string) string {
	for _, c := range b.http.Jar.Cookies(site) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// holding is a new browser whose only cookie is a remember cookie with this value, as sent.
func (s *stack) holding(t *testing.T, value string) *browser {
	b := s.browser(t)
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(site, []*http.Cookie{{Name: remember, Value: value, Path: "/"}})
	b.http.Jar = jar
	return b
}

// forge encrypts a recaller value the way Laravel would, under the cookie's name or another.
func forge(t *testing.T, name, value string) string {
	t.Helper()
	enc, err := laneshift.NewEncrypter(appKey)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := enc.EncryptCookie(name, value)
	if err != nil {
		t.Fatal(err)
	}
	return url.QueryEscape(sealed)
}

func cookieMAC(password string) string {
	mac := hmac.New(sha256.New, []byte(appKey))
	mac.Write([]byte(password))
	return hex.EncodeToString(mac.Sum(nil))
}

// exec runs a statement with numbered or "?" placeholders, as the database wants them.
func (s *stack) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if s.sqlDriver == "pgx" {
		for i, n := 1, strings.Count(q, "?"); i <= n; i++ {
			q = strings.Replace(q, "?", "$"+string(rune('0'+i)), 1)
		}
	}
	if _, err := s.db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func (s *stack) column(t *testing.T, column string, id int) string {
	t.Helper()
	var v *string
	q := "select " + column + " from users where id = " + string(rune('0'+id))
	if err := s.db.QueryRow(q).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return ""
	}
	return *v
}

// both checks who a browser holding only this remember cookie is, on PHP and on the lane, each on its own.
func (s *stack) both(t *testing.T, what, cookie, user string) {
	t.Helper()
	want(t, what+": PHP", s.holding(t, cookie).user("/whoami"), user)
	want(t, what+": lane", s.holding(t, cookie).user("/lane/me"), user)
}

func testRememberAndPasswordless(t *testing.T, s *stack) {
	remembered := func(t *testing.T, path, extra string) (*browser, string) {
		t.Helper()
		b := s.browser(t)
		b.login(path, "secret", extra)
		c := b.cookie(remember)
		if c == "" {
			t.Fatalf("%s set no remember cookie", path)
		}
		return b, c
	}

	t.Run("remembered on PHP or the lane", func(t *testing.T) {
		b := s.browser(t)
		b.login("/lane/login", "secret", "")
		want(t, "cookie without remember", b.cookie(remember), "")

		b = s.browser(t)
		b.get("/whoami")
		b.post("/login?email=ann@example.com&password=secret&remember=1")
		php := attributes(b.cookies, remember)
		s.both(t, "PHP's cookie", b.cookie(remember), "1")

		b = s.browser(t)
		b.get("/lane/me")
		b.post("/lane/login?email=ann@example.com&password=secret&remember=1")
		want(t, "lane cookie attributes", attributes(b.cookies, remember), php)
		s.both(t, "the lane's cookie", b.cookie(remember), "1")

		// the lane's recall is a login in PHP's format: the session it leaves is good on PHP
		r := s.holding(t, b.cookie(remember))
		want(t, "lane", r.user("/lane/me"), "1")
		kept := r.copy(session)
		want(t, "PHP, with the session the lane made", kept.user("/whoami"), "1")
		want(t, "and again, past AuthenticateSession", kept.user("/whoami"), "1")
	})

	t.Run("the lane gives a user without a token one", func(t *testing.T) {
		s.exec(t, "update users set remember_token = null where id = 1")
		b := s.browser(t)
		b.get("/lane/me")
		b.post("/lane/login?email=ann@example.com&password=secret&remember=1")
		if s.column(t, "remember_token", 1) == "" {
			t.Fatal("no token was stored")
		}
		s.both(t, "the lane's cookie", b.cookie(remember), "1")
	})

	t.Run("remember cookies both refuse", func(t *testing.T) {
		_, real := remembered(t, "/login", "&remember=1")
		password, token := s.column(t, "password", 1), s.column(t, "remember_token", 1)
		good := "1|" + token + "|" + cookieMAC(password)

		s.both(t, "control: Laravel's cookie", real, "1")
		s.both(t, "control: a forged good one", forge(t, remember, good), "1")
		s.both(t, "control: the raw hash, older Laravel", forge(t, remember, "1|"+token+"|"+password), "1")

		for what, value := range map[string]string{
			"wrong token":         "1|x" + token + "|" + cookieMAC(password),
			"wrong password hash": "1|" + token + "|" + cookieMAC("other"),
			"empty password hash": "1|" + token + "|",
			"two segments":        "1|" + token,
			"blank id":            " |" + token + "|" + cookieMAC(password),
			"blank token":         "1| |" + cookieMAC(password),
			"another user's id":   "2|" + token + "|" + cookieMAC(password),
			"no such user":        "9|" + token + "|" + cookieMAC(password),
			"no separator":        "1",
		} {
			s.both(t, what, forge(t, remember, value), "")
		}
		s.both(t, "encrypted for another cookie", forge(t, session, good), "")
		s.both(t, "not encrypted", url.QueryEscape(good), "")
		s.both(t, "tampered", real[:len(real)-8]+"AAAAAAAA", "")

		// what changes in the database ends the same cookie
		for _, c := range []struct {
			what, column string
			to           any
		}{
			{"rotated token", "remember_token", "rotated"},
			{"no token", "remember_token", nil},
			{"empty token", "remember_token", ""},
			{"changed password", "password", "$2y$04$changedchangedchangedchangedchangedchangedchangedchange"},
			{"soft-deleted user", "deleted_at", "2026-01-01 00:00:00"},
		} {
			s.exec(t, "update users set "+c.column+" = ? where id = 1", c.to)
			s.both(t, c.what, real, "")
			var back any = token
			switch c.column {
			case "password":
				back = password
			case "deleted_at":
				back = nil
			}
			s.exec(t, "update users set "+c.column+" = ? where id = 1", back)
			s.both(t, "control after "+c.what, real, "1")
		}

		// a "0" token is falsy to PHP
		s.exec(t, "update users set remember_token = '0' where id = 1")
		s.both(t, `token "0"`, forge(t, remember, "1|0|"+cookieMAC(password)), "")
		s.exec(t, "update users set remember_token = ? where id = 1", token)

		// a user without a password is never remembered, whatever the cookie says
		s.exec(t, "update users set remember_token = 'carol-token' where id = 3")
		for what, hash := range map[string]string{"empty hash": "", "hmac of nothing": cookieMAC("")} {
			s.both(t, "no password, "+what, forge(t, remember, "3|carol-token|"+hash), "")
		}

		// a deleted row
		s.exec(t, "update users set remember_token = 'bob-token' where id = 2")
		bob := forge(t, remember, "2|bob-token|"+cookieMAC(s.column(t, "password", 2)))
		s.both(t, "control: Bob", bob, "2")
		bobs := s.column(t, "password", 2)
		s.exec(t, "delete from users where id = 2")
		s.both(t, "deleted user", bob, "")
		s.exec(t, "insert into users (id, name, email, password) values (2, 'Bob', 'bob@example.com', ?)", bobs)
	})

	t.Run("logout and the remember cookie", func(t *testing.T) {
		for _, from := range []string{"/login", "/lane/login"} {
			b, c := remembered(t, from, "&remember=1")
			b.get("/lane/me")
			b.post("/lane/logout")
			want(t, "lane logout removes the cookie", b.cookie(remember), "")
			s.both(t, "a copy after lane logout", c, "")

			b, c = remembered(t, from, "&remember=1")
			b.get("/whoami")
			b.post("/logout")
			s.both(t, "a copy after PHP logout", c, "")

			// logoutCurrentDevice: this browser forgets, a copy elsewhere stays good, as in Laravel
			b, c = remembered(t, from, "&remember=1")
			b.get("/lane/me")
			b.post("/lane/logout-current")
			want(t, "lane logout-current removes the cookie", b.cookie(remember), "")
			want(t, "this browser, lane", b.user("/lane/me"), "")
			want(t, "this browser, PHP", b.user("/whoami"), "")
			s.both(t, "a copy after lane logout-current", c, "1")

			b, c = remembered(t, from, "&remember=1")
			b.get("/whoami")
			b.post("/logout-current")
			want(t, "PHP logout-current removes the cookie", b.cookie(remember), "")
			s.both(t, "a copy after PHP logout-current", c, "1")
		}

		// a remembered visitor whose first request is the logout
		_, c := remembered(t, "/login", "&remember=1")
		r := s.holding(t, c)
		r.get("/lane/me")
		r.post("/lane/logout")
		want(t, "recalled then logged out", r.cookie(remember), "")
		s.both(t, "its copy", c, "")
	})

	t.Run("a stale session is not revived by a current cookie", func(t *testing.T) {
		b, _ := remembered(t, "/login", "&remember=1")
		old := b.copy(session)
		password := s.column(t, "password", 1)
		changed := "$2y$04$changedchangedchangedchangedchangedchangedchangedchange"
		s.exec(t, "update users set password = ? where id = 1", changed)
		defer s.exec(t, "update users set password = ? where id = 1", password)
		current := forge(t, remember, "1|"+s.column(t, "remember_token", 1)+"|"+cookieMAC(changed))
		both := s.holding(t, current)
		both.http.Jar.SetCookies(site, []*http.Cookie{{Name: session, Value: old.cookie(session), Path: "/"}})
		want(t, "lane, stale session and current cookie", both.user("/lane/me"), "")
	})

	t.Run("read-only lane with a remember cookie", func(t *testing.T) {
		_, c := remembered(t, "/login", "&remember=1")
		ro := s.holding(t, c)
		ro.base = s.read
		want(t, "read-only lane", ro.user("/lane/me"), "1")
		want(t, "its cookie is left alone", ro.cookie(remember), c)
		want(t, "nothing set", attributes(ro.cookies, remember), "not set")
	})

	t.Run("users without a password", func(t *testing.T) {
		b := s.browser(t)
		b.get("/lane/me")
		b.post("/lane/login-as?id=3&remember=1")
		want(t, "lane", b.user("/lane/me"), "3")
		want(t, "PHP", b.user("/whoami"), "3")
		want(t, "PHP again", b.user("/whoami"), "3")
		want(t, "lane again", b.user("/lane/me"), "3")
		want(t, "no remember cookie", b.cookie(remember), "")

		b = s.browser(t)
		b.get("/whoami")
		b.post("/login-as?id=3")
		want(t, "lane sees PHP's login", b.user("/lane/me"), "3")
		b.post("/lane/put?key=cart&value=apples")
		want(t, "after a lane write", b.user("/whoami"), "3")
		b.get("/lane/me")
		b.post("/lane/logout")
		want(t, "lane logout, lane", b.user("/lane/me"), "")
		want(t, "lane logout, PHP", b.user("/whoami"), "")

		// all users without a password share one fingerprint: a session write must not move between them
		for _, id := range []string{"4", "1"} {
			b := s.browser(t)
			b.get("/whoami")
			b.post("/login-as?id=3")
			b.get("/lane/me")
			b.send("POST", "/lane/put?key=_auth.web.id&value="+id)
			if u := b.user("/whoami"); u == id {
				t.Errorf("a session write made PHP see user %s", u)
			}
			if u := b.user("/lane/me"); u == id {
				t.Errorf("a session write made the lane see user %s", u)
			}
		}
		b = s.browser(t)
		b.get("/whoami")
		b.post("/login-as?id=3")
		b.get("/lane/me")
		b.send("POST", "/lane/put?key=_auth.web.id&value=4&regenerate=1")
		b.send("POST", "/lane/put?key=_laneshift_login&value=forged")
		if u := b.user("/whoami"); u == "4" {
			t.Error("regenerating did not stop the switch to user 4")
		}
		guest := s.browser(t)
		guest.get("/lane/me")
		guest.send("POST", "/lane/put?key=_auth.web.id&value=3")
		guest.send("POST", "/lane/put?key=_auth.web.fingerprint&value="+cookieMAC(""))
		want(t, "a guest naming a user", guest.user("/whoami"), "")
	})
}
