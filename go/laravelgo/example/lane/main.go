// A small Laravel Go app as a laneshift lane: login, logout and session routes under /lane, and the proxy health
// route. Reads LANESHIFT_CONFIG; the framework reads its own environment (APP_KEY, SESSION_DRIVER, SERVER_PORT,
// DATABASE_URL). LANE_READ_ONLY=1 for a lane marked read_only_session.
package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"strconv"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/routing"
	"go.laravel.com/session"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	ls "github.com/dply-io/laneshift/go"
	"github.com/dply-io/laneshift/go/laravelgo"
)

type User struct {
	ID            int64
	Name, Email   string
	Password      string
	RememberToken *string
}

func (u User) AuthIdentifier() string { return strconv.FormatInt(u.ID, 10) }
func (u User) AuthPassword() string   { return u.Password }

// No token, so no "remember me" on the lane: PHP's logoutCurrentDevice could not end the lane's cookie. Logout
// still writes a new remember_token, which ends PHP's remember cookies.
func (u User) AuthRememberToken() string { return "" }

func sessions() (session.Store, string, error) {
	cfg, err := ls.LoadConfig("") // LANESHIFT_CONFIG
	if err != nil {
		return nil, "", err
	}
	rdb, err := cfg.NewRedis()
	if err != nil {
		return nil, "", err
	}
	// PHP's database: LANE_DB_DRIVER is "sqlite", "mysql" or "pgx", LANE_DB_DSN its data source name
	driver := os.Getenv("LANE_DB_DRIVER")
	conn, err := sql.Open(driver, os.Getenv("LANE_DB_DSN"))
	if err != nil {
		return nil, "", err
	}
	manager, err := ls.NewSessionManager(cfg, rdb, conn)
	if err != nil {
		return nil, "", err
	}
	query := "select password from users where id = ?"
	if driver == "pgx" {
		manager.Placeholder, query = ls.PgPlaceholder, "select password from users where id = $1"
	}
	store, err := laravelgo.New(manager, func(ctx context.Context, id string) (hash string, err error) {
		err = conn.QueryRowContext(ctx, query, id).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return hash, err
	})
	if err != nil {
		return nil, "", err
	}
	store.ReadOnly = os.Getenv("LANE_READ_ONLY") != ""
	return store, cfg.Session.Driver, nil
}

func ok() *web.Response { return web.JSON(map[string]any{"ok": true}) }

func fail(err error) *web.Response {
	log.Print(err)
	return web.JSON(map[string]any{"ok": false, "error": err.Error()}).WithStatus(500)
}

func act(do func(*web.Request) error) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		if err := do(r); err != nil {
			return fail(err)
		}
		return ok()
	}
}

func routes(r *routing.Router, _ *config.Config) {
	r.Get("/__laneshift/health", func(*web.Request) *web.Response {
		return web.JSON(map[string]any{"ok": true, "lane": "go"})
	})
	r.Get("/lane/me", func(req *web.Request) *web.Response {
		s := req.Session()
		data := s.All()
		delete(data, "_laneshift")
		out := map[string]any{"token": s.Token(), "user": nil, "session": data, "errors": s.Errors("")}
		if u := auth.User[User](req.Context()); u != nil {
			out["user"] = u.ID
		}
		return web.JSON(out)
	})
	r.Post("/lane/login", func(req *web.Request) *web.Response {
		if err := auth.Attempt(req, req.URL.Query().Get("email"), req.URL.Query().Get("password"), req.URL.Query().Get("remember") != ""); err != nil {
			return web.JSON(map[string]any{"ok": false, "error": err.Error()}).WithStatus(401)
		}
		return ok()
	})
	r.Post("/lane/logout", act(auth.Logout))
	r.Post("/lane/logout-current", act(auth.LogoutCurrentDevice))
	r.Post("/lane/password", act(func(r *web.Request) error { return auth.UpdatePassword(r, r.URL.Query().Get("password")) }))
	r.Post("/lane/put", act(func(r *web.Request) error {
		r.Session().Put(r.URL.Query().Get("key"), r.URL.Query().Get("value"))
		if r.URL.Query().Get("regenerate") != "" {
			r.Session().Regenerate()
		}
		return nil
	}))
	r.Post("/lane/forget", act(func(r *web.Request) error {
		r.Session().Forget(r.URL.Query().Get("key"))
		return nil
	}))
	r.Post("/lane/flash", act(func(r *web.Request) error {
		r.Session().Flash("status", "from lane")
		r.Session().FlashErrors("", validation.Errors{{Field: "name", Messages: []string{"lane says no"}}})
		return nil
	}))
	r.Post("/lane/slow", act(func(r *web.Request) error {
		time.Sleep(1500 * time.Millisecond)
		r.Session().Put("slow", "done")
		return nil
	}))
}

func main() {
	store, driver, err := sessions()
	if err != nil {
		log.Fatal(err)
	}
	laravel.Run(laravel.Options{
		Drivers:       []db.Driver{sqlite.Driver, mysql.Driver, postgres.Driver},
		SessionStores: map[string]session.Store{driver: store},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(auth.Session[User]{})
		},
		Routes: laravel.Routes{Web: routes},
	})
}
