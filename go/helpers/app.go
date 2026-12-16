// Package helpers is the Laravel-flavoured layer over the raw laneshift package:
// boot once, then cache / lock / session / queue / throttle / flags / sanctum in one to three lines.
//
// Every helper is a thin wrapper. The raw API (github.com/dply-io/laneshift/go) is untouched and
// stays reachable through App.Raw*, and each helper's doc comment names the raw call it expands to
// on a "raw:" line. Nothing here uses reflection on a hot path.
//
//	app := helpers.MustBoot()
//	app.Cache.Put(ctx, "greeting", "hi", 300)
//	n, ok, _ := helpers.Get[int](ctx, app.Cache, "visits")
//	http.ListenAndServe(":7002", app.Web()(mux))
package helpers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	laneshift "github.com/dply-io/laneshift/go"
	"github.com/redis/go-redis/v9"
)

// App is the booted lane: one value holding every collaborator the raw API needs, built from the
// same config the lane already uses (LANESHIFT_CONFIG, APP_KEY, REDIS_URL, CACHE_PREFIX, DB_URL).
// It is safe for concurrent use; share one per process.
type App struct {
	lane  string
	raw   Raw
	cache *Cache
	queue *Queue

	ctx      context.Context // base context of the helpers that take none; cancelled by Close
	cancel   context.CancelFunc
	log      *slog.Logger
	shutdown func(context.Context) error
}

// Raw is the raw laneshift parts behind an App. Reach for it to leave the helper layer for a call:
// `app.Raw().Cache.Get(ctx, key)`.
type Raw struct {
	Config   *laneshift.Config
	Redis    *redis.Client
	DB       *sql.DB // nil unless DB_URL / WithDB; Sanctum and the database session driver need it
	Cache    *laneshift.Cache
	Queue    *laneshift.Queue
	Limiter  *laneshift.RateLimiter
	Features *laneshift.Features
	Sessions *laneshift.SessionManager
	Maint    *laneshift.Maintenance
	Tracing  *laneshift.Tracing
	Sanctum  *laneshift.Sanctum // nil without a DB
}

// Option customises Boot. The zero configuration reads everything from the environment.
type Option func(*bootOpts)

type bootOpts struct {
	configPath string
	lane       string
	db         *sql.DB
	logs       io.Writer
	downFile   string
	except     []string
	rdb        *redis.Client
}

// WithConfig loads this config.json instead of $LANESHIFT_CONFIG.
func WithConfig(path string) Option { return func(o *bootOpts) { o.configPath = path } }

// WithLane names the lane (default $LANESHIFT_LANE, else "go").
func WithLane(name string) Option { return func(o *bootOpts) { o.lane = name } }

// WithDB supplies the *sql.DB instead of opening DB_URL.
func WithDB(db *sql.DB) Option { return func(o *bootOpts) { o.db = db } }

// WithLogs sends the JSON logs here instead of stdout.
func WithLogs(w io.Writer) Option { return func(o *bootOpts) { o.logs = w } }

// WithDownFile points maintenance mode at a storage/framework/down file
// (default: next to the config, ../framework/down, or $LANESHIFT_DOWN_FILE).
func WithDownFile(path string) Option { return func(o *bootOpts) { o.downFile = path } }

// WithMaintenanceExcept lists paths always served during maintenance (glob, * = any chars).
func WithMaintenanceExcept(paths ...string) Option {
	return func(o *bootOpts) { o.except = append(o.except, paths...) }
}

// WithRedis supplies the Redis client instead of building one from REDIS_URL.
func WithRedis(c *redis.Client) Option { return func(o *bootOpts) { o.rdb = c } }

// Boot builds the App once from LANESHIFT_CONFIG plus the environment.
//
// raw: LoadConfig("") + cfg.NewRedis() + NewCacheFromConfig + NewSessionManager + NewQueue +
// NewRateLimiter + NewFeatures + &Maintenance{...} + NewTracingFromConfig (+ NewSanctum with a DB).
func Boot(opts ...Option) (*App, error) {
	var o bootOpts
	for _, f := range opts {
		f(&o)
	}
	cfg, err := laneshift.LoadConfig(o.configPath)
	if err != nil {
		return nil, err
	}
	if o.rdb == nil {
		if o.rdb, err = cfg.NewRedis(); err != nil {
			return nil, err
		}
	}
	if o.db == nil {
		if o.db, err = openDB(); err != nil {
			return nil, err
		}
	}
	return New(cfg, o.rdb, o.db, opts...)
}

// New wraps pieces you already built (the "from raw" door): the helper layer on top of a raw
// Config, Redis client and optional DB. Boot calls it. WithConfig/WithRedis/WithDB are ignored here.
func New(cfg *laneshift.Config, rdb *redis.Client, db *sql.DB, opts ...Option) (*App, error) {
	var o bootOpts
	for _, f := range opts {
		f(&o)
	}
	a := &App{lane: o.lane}
	if a.lane == "" {
		a.lane = os.Getenv("LANESHIFT_LANE")
	}
	if a.lane == "" {
		a.lane = "go"
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	r := &a.raw
	r.Config, r.Redis, r.DB = cfg, rdb, db
	r.Cache = laneshift.NewCacheFromConfig(rdb, cfg)
	r.Limiter = laneshift.NewRateLimiter(r.Cache)
	r.Features = laneshift.NewFeatures(r.Cache, a.lane)
	var err error
	if r.Sessions, err = laneshift.NewSessionManager(cfg, rdb, db); err != nil {
		return nil, err
	}
	if db != nil && postgres(db) {
		r.Sessions.Placeholder = laneshift.PgPlaceholder
	}
	r.Queue = laneshift.NewQueue(cfg, rdb, db, a.lane)
	if db != nil {
		r.Sanctum = laneshift.NewSanctum(db)
		r.Sanctum.Sessions = r.Sessions
		if tz := cfg.App.Timezone; tz != "" {
			if r.Sanctum.Location, err = time.LoadLocation(tz); err != nil {
				return nil, fmt.Errorf("laneshift: app.timezone: %w", err)
			}
		}
	}

	down := o.downFile
	if down == "" {
		down = os.Getenv("LANESHIFT_DOWN_FILE")
	}
	if down == "" {
		down = defaultDownFile()
	}
	except := append([]string{laneshift.HealthPath}, o.except...)
	r.Maint = &laneshift.Maintenance{File: down, Cache: r.Cache, Except: except}
	r.Queue.Maintenance = r.Maint // so WithDownFile reaches the worker too

	logs := o.logs
	if logs == nil {
		logs = os.Stdout
	}
	if r.Tracing, a.shutdown, err = laneshift.NewTracingFromConfig(cfg, a.lane, logs); err != nil {
		return nil, err
	}
	a.log = r.Tracing.Logger
	a.cache = &Cache{raw: r.Cache, ctx: a.ctx}
	a.queue = newQueue(r.Queue, a.ctx)
	return a, nil
}

// MustBoot is Boot that exits the process on error (what a main() wants).
func MustBoot(opts ...Option) *App {
	a, err := Boot(opts...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "laneshift: boot:", err)
		os.Exit(1)
	}
	return a
}

// Raw hands back the raw laneshift parts (the explicit fast path).
func (a *App) Raw() *Raw { return &a.raw }

// Lane is this lane's name.
func (a *App) Lane() string { return a.lane }

// Cache is the shared cache (Cache::*) bound to the app's lifetime.
func (a *App) Cache() *Cache { return a.cache }

// Queue is the lane job queue (dispatch + work) bound to the app's lifetime.
func (a *App) Queue() *Queue { return a.queue }

// Close stops the queue workers and flushes the span exporter. Call it on shutdown.
func (a *App) Close(ctx context.Context) error {
	a.cancel()
	return a.shutdown(ctx)
}

// Logger is the app-level JSON logger (request code uses Ctx.Log, which adds the request id).
func (a *App) Logger() *slog.Logger { return a.log }

func defaultDownFile() string {
	p := os.Getenv("LANESHIFT_CONFIG")
	if p == "" {
		p = laneshift.DefaultConfigPath
	}
	// storage/laneshift/config.json -> storage/framework/down
	return filepath.Join(filepath.Dir(filepath.Dir(p)), "framework", "down")
}

// openDB opens DB_URL (Laravel 9+ style) when set. The driver must be linked into the binary
// (import _ "modernc.org/sqlite", _ "github.com/jackc/pgx/v5/stdlib", ...). No DB_URL = no DB.
func openDB() (*sql.DB, error) {
	raw := os.Getenv("DB_URL")
	if raw == "" {
		raw = os.Getenv("DATABASE_URL")
	}
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("laneshift: DB_URL: %w", err)
	}
	driver, dsn := u.Scheme, raw
	switch u.Scheme {
	case "sqlite", "sqlite3":
		driver, dsn = "sqlite", strings.TrimPrefix(strings.TrimPrefix(raw, u.Scheme+"://"), u.Scheme+":")
	case "postgres", "postgresql", "pgsql":
		driver = "pgx"
	}
	if !hasDriver(driver) {
		return nil, fmt.Errorf("laneshift: DB_URL uses %q but no %q sql driver is linked in; import one with a blank import or pass WithDB", u.Scheme, driver)
	}
	return sql.Open(driver, dsn)
}

// pgx and lib/pq take $1, not ?.
func postgres(db *sql.DB) bool {
	t := fmt.Sprintf("%T", db.Driver())
	return t == "*stdlib.Driver" || t == "*pq.Driver"
}

func hasDriver(name string) bool {
	for _, d := range sql.Drivers() {
		if d == name {
			return true
		}
	}
	return false
}

// ErrNoDB is returned by helpers that need a database when none was configured.
var ErrNoDB = errors.New("laneshift: no database configured (set DB_URL or pass helpers.WithDB)")
