package laravelgo

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	guards "go.laravel.com/auth"
	"go.laravel.com/cookie"
	"go.laravel.com/session"
	"go.laravel.com/web"
)

// rememberFor is SessionGuard::$rememberDuration, 576000 minutes.
const rememberFor = 576000 * time.Minute

type rememberKey struct{}

// Session is [auth.Session] with PHP's "remember me" and password-less logins. Append it to the web group instead
// of auth.Session:
//
//	m.Web.Append(laravelgo.Session[User]{Store: store})
//
// A visitor PHP's remember cookie names is logged in as SessionGuard does it; a logout removes that cookie; a login
// followed by [Remember] sets it.
type Session[U guards.Authenticatable] struct {
	guards.Session[U]
	Store *Store
}

// Remember sets PHP's "remember me" cookie for the user this request logged in. Call it after auth.Attempt or
// auth.Login, and pass those false: the framework's own remember cookie is one PHP cannot read or end.
func Remember(r *web.Request) error {
	wanted, ok := r.Context().Value(rememberKey{}).(*atomic.Bool)
	if !ok {
		return errors.New("laneshift: Remember needs the laravelgo.Session middleware")
	}
	wanted.Store(true)
	return nil
}

// Handle runs auth.Session with the above around it.
func (m Session[U]) Handle(r *web.Request, next web.Next) *web.Response {
	if !r.HasSession() {
		return m.Session.Handle(r, next)
	}
	s, sessions := r.Session(), m.Store.sessions
	name := sessions.RememberCookie()
	sent := r.CookieValue(name)
	had := s.Get(session.UserIDKey) != nil || s.Get(held) != nil
	if !had && sent != "" {
		id, err := sessions.Recall(r.Context(), sent)
		if err != nil {
			return web.Fail(err)
		}
		if id != "" {
			fingerprint, err := m.Store.hashOf(r.Context(), id, m.Store.key)
			if err != nil {
				return web.Fail(err)
			}
			if fingerprint != "" {
				s.Regenerate()
				s.Put(session.UserIDKey, id)
				s.Put("_auth.web.fingerprint", fingerprint)
				had = true
			}
		}
	}

	wanted := new(atomic.Bool)
	r = r.WithContext(context.WithValue(r.Context(), rememberKey{}, wanted))
	ran, user := false, ""
	res := m.Session.Handle(r, func(r *web.Request) *web.Response {
		res := next(r)
		// the guard's user, which only its own load and login set
		ran, user = true, guards.ID(r.Context())
		if user != "" {
			s.Put(loggedIn, m.Store.loginProof(user))
		}
		return res
	})

	switch {
	case !ran || m.Store.ReadOnly:
	case user == "" && had && sent != "":
		res.WithCookie(cookie.Forget(name))
	case user != "" && wanted.Load():
		value, err := sessions.Recaller(r.Context(), user)
		if err != nil {
			return web.Fail(err)
		}
		if value != "" {
			res.WithCookie(cookie.New(name, value, rememberFor))
		}
	}
	return res
}
