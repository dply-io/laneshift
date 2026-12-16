package helpers

import (
	"context"
	"net/http"

	laneshift "github.com/dply-io/laneshift/go"
)

// Middleware is the standard net/http decorator.
type Middleware = func(http.Handler) http.Handler

// Chain wraps h in mws; the first listed is the outermost (runs first).
//
//	handler := helpers.Chain(mux, app.Web(), app.Throttle("api", 60))
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// WebOption tunes Web.
type WebOption func(*webOpts)

type webOpts struct {
	csrf   bool
	except []string
}

// Except exempts paths (globs, * = any chars) from CSRF checks
// (`$middleware->validateCsrfTokens(except: [...])`).
func Except(paths ...string) WebOption {
	return func(o *webOpts) { o.except = append(o.except, paths...) }
}

// Web is the `web` middleware group in one call: request id + trace + access log, maintenance mode,
// session load, CSRF verification on unsafe methods (419), and the request Ctx. Order: trace,
// maintenance, session, csrf, ctx.
//
// raw: tracing.Middleware(maint.Middleware(sessions.Middleware(sessions.CSRFMiddleware(next))))
func (a *App) Web(opts ...WebOption) Middleware {
	o := webOpts{csrf: true}
	for _, f := range opts {
		f(&o)
	}
	return func(next http.Handler) http.Handler {
		var h http.Handler = a.ctxMiddleware(next)
		if o.csrf {
			checked := a.raw.Sessions.CSRFMiddleware(h)
			if len(o.except) == 0 {
				h = checked
			} else {
				plain := h
				h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					for _, p := range o.except {
						if laneshift.GlobMatch(p, r.URL.Path) {
							plain.ServeHTTP(w, r)
							return
						}
					}
					checked.ServeHTTP(w, r)
				})
			}
		}
		return a.raw.Tracing.Middleware(a.raw.Maint.Middleware(a.raw.Sessions.Middleware(h)))
	}
}

// Api is Web without CSRF: for token (Sanctum) routes and JSON APIs. A session cookie on an unsafe method still
// needs CSRF proof to count as logged in (Rust `web_api`).
func (a *App) Api() Middleware {
	return func(next http.Handler) http.Handler {
		return a.raw.Tracing.Middleware(a.raw.Maint.Middleware(a.raw.Sessions.Middleware(a.raw.Sessions.CookieNeedsCSRF(a.ctxMiddleware(next)))))
	}
}

// ctxMiddleware builds the request Ctx once, after the session middleware has run.
func (a *App) ctxMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := &Ctx{App: a, sessLoaded: true, sess: laneshift.FromContext(r.Context())}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, c))
		c.Context, c.R = r.Context(), r
		next.ServeHTTP(w, r)
	})
}

// Auth answers 401 `Unauthenticated.` to guests (`middleware('auth')`).
//
// raw: laneshift.RequireAuth
func (a *App) Auth() Middleware { return laneshift.RequireAuth }

// Throttle is `throttle:name,max` per minute: counted per user id, or per client IP for guests, in the
// same Redis counter Laravel's named limiter uses. decayMinutes defaults to 1.
//
//	mux.Handle("GET /search", app.Throttle("api", 60)(h))
//
// raw: limiter.Throttle(name, func(r) []Limit { return []Limit{PerMinute(max).By(key)} })
func (a *App) Throttle(name string, max int, decayMinutes ...int) Middleware {
	return a.ThrottleBy(name, max, decayMinutes, nil)
}

// ThrottleBy is Throttle with your own key (`Limit::perMinute(60)->by($request->user()?->id ?: $request->ip())`
// is the default). key may be nil.
func (a *App) ThrottleBy(name string, max int, decayMinutes []int, key func(r *http.Request) string) Middleware {
	decay := 1
	if len(decayMinutes) > 0 && decayMinutes[0] > 0 {
		decay = decayMinutes[0]
	}
	return a.raw.Limiter.Throttle(name, func(r *http.Request) []laneshift.Limit {
		var k string
		if key != nil {
			k = key(r)
		} else if s := laneshift.FromContext(r.Context()); s != nil && s.Authenticated() {
			k = s.UserID
		} else {
			k = laneshift.ClientIP(r)
		}
		return []laneshift.Limit{laneshift.PerMinutes(decay, int64(max)).By(k)}
	})
}

// Sanctum is `auth:sanctum` plus `abilities:a,b`: 401 without a valid token or session, 403
// `Invalid ability provided.` when an ability is missing. The token is then available as Ctx.Token().
// It needs a database (DB_URL or WithDB).
//
// raw: sanctum.Middleware(abilities...)
func (a *App) Sanctum(abilities ...string) Middleware {
	if a.raw.Sanctum == nil {
		return func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, ErrNoDB.Error(), http.StatusInternalServerError)
			})
		}
	}
	inner := a.raw.Sanctum.Middleware(abilities...)
	return func(next http.Handler) http.Handler {
		return inner(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Reuse the middleware's token on the Ctx instead of authenticating twice.
			if c, ok := r.Context().Value(ctxKey{}).(*Ctx); ok {
				c.tok, c.tokLoaded = laneshift.TokenFromContext(r.Context()), true
			}
			next.ServeHTTP(w, r)
		}))
	}
}
