package laravelgo_test

import (
	"cmp"
	"net"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// database is where the users and sessions of one stack live. SQLite unless LANESHIFT_E2E_DB names a server:
// "mysql", "mariadb" or "pgsql", at LANESHIFT_E2E_DB_ADDR, with an empty database "laneshift" and no password
// (users "root" and "postgres").
type database struct {
	driver, dsn string   // database/sql, for the test and the Go lane
	url         string   // the frameworks and the laneshift config
	php         []string // the PHP app's environment
}

func databaseFor(t *testing.T, dir string) database {
	kind := cmp.Or(os.Getenv("LANESHIFT_E2E_DB"), "sqlite")
	addr := os.Getenv("LANESHIFT_E2E_DB_ADDR")
	if kind == "sqlite" {
		file := filepath.Join(dir, "app.sqlite")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return database{"sqlite", file + "?_pragma=busy_timeout(5000)", "sqlite:///" + file,
			[]string{"DB_CONNECTION=sqlite", "DB_DATABASE=" + file}}
	}
	if addr == "" {
		t.Fatal("set LANESHIFT_E2E_DB_ADDR=host:port")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"DB_CONNECTION=" + kind, "DB_HOST=" + host, "DB_PORT=" + port, "DB_DATABASE=laneshift", "DB_PASSWORD="}
	switch kind {
	case "mysql", "mariadb":
		return database{"mysql", "root@tcp(" + addr + ")/laneshift", "mysql://root@" + addr + "/laneshift", append(env, "DB_USERNAME=root")}
	case "pgsql":
		url := "postgres://postgres@" + addr + "/laneshift?sslmode=disable"
		// PGGSSENCMODE: on macOS libpq's Kerberos probe crashes php -S's forked workers
		return database{"pgx", url, url, append(env, "DB_USERNAME=postgres", "PGGSSENCMODE=disable")}
	}
	t.Fatalf("unknown LANESHIFT_E2E_DB %q", kind)
	return database{}
}
