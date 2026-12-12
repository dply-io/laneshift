package helpers_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/dply-io/laneshift/go/helpers"
	_ "modernc.org/sqlite"
)

const (
	appKey    = "base64:Xr0K3o4kJ0b1c2d3e4f5g6h7i8j9k0l1m2n3o4p5q6s="
	cookie    = "laneshift_session"
	csrfToken = "tok_AbCdEf1234567890AbCdEf1234567890AbCd"
	prefix    = "helpers-cache-"
)

var (
	redisURL string
	rdb      *redis.Client
)

func TestMain(m *testing.M) {
	code := func() int {
		bin, err := exec.LookPath("redis-server")
		if err != nil {
			fmt.Fprintln(os.Stderr, "redis-server not found; helper tests need it")
			return 1
		}
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		dir, _ := os.MkdirTemp("", "helpers-redis")
		defer os.RemoveAll(dir)
		cmd := exec.Command(bin, "--port", fmt.Sprint(port), "--bind", "127.0.0.1", "--save", "", "--appendonly", "no", "--dir", dir)
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer func() { cmd.Process.Kill(); cmd.Wait() }()
		redisURL = fmt.Sprintf("redis://127.0.0.1:%d/0", port)
		rdb = redis.NewClient(&redis.Options{Addr: fmt.Sprintf("127.0.0.1:%d", port)})
		for i := 0; i < 100 && rdb.Ping(context.Background()).Err() != nil; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		return m.Run()
	}()
	os.Exit(code)
}

func flush(t testing.TB) {
	t.Helper()
	if err := rdb.FlushAll(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
}

// boot sets the environment a deployed lane has and boots the helper app from it, once, with no
// URL, key or prefix passed in code.
func boot(t testing.TB, db *sql.DB, opts ...helpers.Option) *helpers.App {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "storage", "laneshift", "config.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{"lanes":{},"routes":[]}`), 0o644)
	t.Setenv("LANESHIFT_CONFIG", cfg)
	t.Setenv("APP_KEY", appKey)
	t.Setenv("REDIS_URL", redisURL)
	t.Setenv("CACHE_PREFIX", prefix)
	t.Setenv("REDIS_PREFIX", "") // the fixture writes without one
	t.Setenv("SESSION_DRIVER", "redis")
	t.Setenv("SESSION_COOKIE", cookie)
	t.Setenv("DB_URL", "")
	t.Setenv("DATABASE_URL", "")
	if db != nil {
		opts = append(opts, helpers.WithDB(db))
	}
	opts = append([]helpers.Option{helpers.WithLogs(&bytes.Buffer{})}, opts...)
	app, err := helpers.Boot(opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close(context.Background()); app.Raw().Redis.Close() })
	return app
}

// ---- real Laravel fixture (same one the raw tests use) ----

func vendor(t testing.TB) string {
	t.Helper()
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php not installed")
	}
	v := os.Getenv("LARAVEL_VENDOR")
	if v == "" {
		v = filepath.Join("..", "testdata", "vendor")
	}
	if _, err := os.Stat(filepath.Join(v, "autoload.php")); err != nil {
		t.Skipf("no Laravel vendor dir at %s (run `composer install` in go/testdata or set LARAVEL_VENDOR)", v)
	}
	return v
}

func php(t testing.TB, cmd map[string]any) map[string]any {
	t.Helper()
	v := vendor(t)
	cmd["redis_url"], cmd["cache_prefix"], cmd["app_key"] = redisURL, prefix, appKey
	b, _ := json.Marshal(cmd)
	c := exec.Command("php", "-d", "display_errors=stderr", filepath.Join("..", "testdata", "laravel.php"), string(b))
	c.Env = append(os.Environ(), "LARAVEL_VENDOR="+v)
	out, err := c.Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("php %v failed: %v\n%s\n%s", cmd["op"], err, stderr, out)
	}
	var m map[string]any
	if len(out) > 0 {
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatalf("php output not json: %q", out)
		}
	}
	return m
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeFile(t testing.TB, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeConfig(t testing.TB) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "storage", "laneshift", "config.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	writeFile(t, p, `{"lanes":{},"routes":[]}`)
	return p
}

func openSQLite(t testing.TB, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func jsonUnmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }
