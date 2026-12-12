// The demo's Go lane: the console page, who is logged in, and a shared cache entry.
package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	adonis "github.com/dply-io/laneshift/adapters/adonis/go"
	"github.com/redis/go-redis/v9"
	_ "modernc.org/sqlite"
)

func main() {
	lane := cmp.Or(os.Getenv("LANESHIFT_LANE"), "go")
	db, _ := strconv.Atoi(os.Getenv("REDIS_DB"))
	rdb := redis.NewClient(&redis.Options{
		Addr: os.Getenv("REDIS_HOST") + ":" + os.Getenv("REDIS_PORT"),
		DB:   db,
	})
	prefix := os.Getenv("REDIS_KEY_PREFIX")
	app, err := adonis.New(adonis.Config{
		AppKeys:   []string{os.Getenv("APP_KEY")},
		Driver:    os.Getenv("SESSION_DRIVER"),
		Redis:     rdb,
		KeyPrefix: prefix,
	})
	if err != nil {
		log.Fatal(err)
	}
	cache := adonis.NewCache(rdb, prefix)

	page := read("../../console/page.html")
	css := read("../../console/console.css")

	sessions, err := sql.Open("sqlite", "../../tmp/"+os.Getenv("DB_DATABASE"))
	if err != nil {
		log.Fatal(err)
	}

	load := func(r *http.Request) (*adonis.Session, error) {
		if os.Getenv("SESSION_DRIVER") != "database" {
			return app.Session(r)
		}
		id, err := app.SessionID(r)
		if err != nil {
			return nil, err
		}
		var data string
		// knex stores a Date in sqlite as epoch milliseconds.
		err = sessions.QueryRowContext(r.Context(),
			"SELECT data FROM sessions WHERE id = ? AND expires_at > ?", id, time.Now().UnixMilli()).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adonis.ErrNoSession
		} else if err != nil {
			return nil, err
		}
		return app.Decode(id, data)
	}

	email := func(ctx context.Context, userID string) (email string, err error) {
		err = sessions.QueryRowContext(ctx, "SELECT email FROM users WHERE id = ?", userID).Scan(&email)
		return
	}

	// auth passes a logged-in session to the handler, checking CSRF on unsafe methods.
	auth := func(h func(http.ResponseWriter, *http.Request, *adonis.Session, string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s, err := load(r)
			if err != nil && !errors.Is(err, adonis.ErrNoSession) {
				serverError(w, err)
				return
			}
			userID, ok := "", false
			if s != nil {
				userID, ok = s.UserID()
			}
			if !ok {
				reply(w, 401, map[string]any{"lane": lane, "message": "Unauthenticated."})
				return
			}
			if !app.VerifyCSRF(r, s) {
				reply(w, 403, map[string]any{"lane": lane, "message": "Invalid CSRF token."})
				return
			}
			h(w, r, s, userID)
		}
	}

	mux := http.NewServeMux()
	mux.Handle("GET /__laneshift/health", adonis.Health(lane))
	mux.Handle("GET /whoami", auth(func(w http.ResponseWriter, r *http.Request, _ *adonis.Session, user string) {
		address, err := email(r.Context(), user)
		if err != nil {
			serverError(w, err)
			return
		}
		reply(w, 200, map[string]any{"lane": lane, "userId": user, "email": address})
	}))
	// The console page, for browsers: a guest is sent to AdonisJS to log in.
	mux.HandleFunc("GET /console", func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		s, err := load(r)
		if errors.Is(err, adonis.ErrNoSession) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		} else if err != nil {
			serverError(w, err)
			return
		}
		user, ok := s.UserID()
		if !ok {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		address, err := email(r.Context(), user)
		if err != nil {
			serverError(w, err)
			return
		}
		values := []string{
			"{{css}}", css,
			"{{lane}}", lane,
			"{{runtime}}", "Go " + strings.TrimPrefix(runtime.Version(), "go") + " · net/http",
			"{{email}}", escape(address),
			"{{userId}}", escape(user),
			"{{sessionId}}", escape(s.ID[:min(8, len(s.ID))]),
			"{{driver}}", escape(os.Getenv("SESSION_DRIVER")),
			"{{csrf}}", escape(s.CSRFToken()),
			"{{ms}}", strconv.FormatFloat(float64(time.Since(started).Microseconds())/1000, 'f', 1, 64),
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = strings.NewReplacer(values...).WriteString(w, page)
	})
	mux.Handle("GET /cache/{key}", auth(func(w http.ResponseWriter, r *http.Request, _ *adonis.Session, _ string) {
		var value any
		if _, err := cache.Get(r.Context(), r.PathValue("key"), &value); err != nil {
			serverError(w, err)
			return
		}
		reply(w, 200, map[string]any{"lane": lane, "value": value})
	}))
	mux.Handle("POST /cache/{key}", auth(func(w http.ResponseWriter, r *http.Request, _ *adonis.Session, _ string) {
		if err := cache.Put(r.Context(), r.PathValue("key"), r.PostFormValue("value"), 5*time.Minute); err != nil {
			serverError(w, err)
			return
		}
		reply(w, 200, map[string]any{"lane": lane, "ok": true})
	}))
	log.Fatal(http.ListenAndServe("127.0.0.1:"+cmp.Or(os.Getenv("GO_PORT"), "18623"), adonis.Request(mux)))
}

var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;", "{", "&#123;").Replace

func read(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	return string(b)
}

func serverError(w http.ResponseWriter, err error) {
	log.Print(err)
	reply(w, 500, map[string]any{"message": "Server Error"})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
