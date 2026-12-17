package laravelgo_test

// End to end: a real PHP Laravel app and a Laravel Go or Rust app behind laneshift-proxy, sharing sessions, driven
// like a browser. Needs php, redis-server, `composer install` in ../testdata, and for the Rust lane
// LANESHIFT_RUST_LANE=<the built crates/laneshift-laravel example "lane">.
//
//	LANESHIFT_E2E=1 go test ./...

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"context"

	"github.com/redis/go-redis/v9"
)

const (
	host    = "shop.example.com"
	appKey  = "base64:a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="
	session = "shop_session"
)

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func run(t *testing.T, dir string, env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// start runs a server until the test ends and waits for its port; its output is logged if the test fails.
func start(t *testing.T, dir, port string, env []string, name string, args ...string) {
	out, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	cmd.Env = append(os.Environ(), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			log, _ := os.ReadFile(out.Name())
			t.Logf("%s:\n%.6000s", filepath.Base(name), log)
		}
	})
	for range 200 {
		if c, err := net.Dial("tcp", "127.0.0.1:"+port); err == nil {
			c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	log, _ := os.ReadFile(out.Name())
	t.Fatalf("%s did not listen on %s:\n%s", name, port, log)
}

func TestLanes(t *testing.T) {
	if os.Getenv("LANESHIFT_E2E") == "" {
		t.Skip("set LANESHIFT_E2E=1")
	}
	tmp := t.TempDir()
	goLane, proxy := filepath.Join(tmp, "go-lane"), filepath.Join(tmp, "laneshift-proxy")
	run(t, ".", nil, "go", "build", "-o", goLane, "./example/lane")
	run(t, "../../proxy", nil, "go", "build", "-o", proxy, ".")
	script, err := filepath.Abs("testdata/app.php")
	if err != nil {
		t.Fatal(err)
	}

	redisPort := freePort(t)
	start(t, tmp, redisPort, nil, "redis-server", "--port", redisPort, "--bind", "127.0.0.1", "--save", "", "--dir", tmp)
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:" + redisPort})
	t.Cleanup(func() { rdb.Close() })

	lanes := map[string]string{"go": goLane}
	if rust := os.Getenv("LANESHIFT_RUST_LANE"); rust != "" {
		lanes["rust"] = rust
	} else {
		t.Log("LANESHIFT_RUST_LANE is not set: the Rust lane is not tested")
	}
	for lane, bin := range lanes {
		for _, driver := range []string{"redis", "database"} {
			for _, serialization := range []string{"php", "json"} {
				t.Run(lane+"/"+driver+"/"+serialization, func(t *testing.T) {
					testLane(t, newStack(t, rdb, script, redisPort, bin, proxy, lane, driver, serialization))
				})
			}
		}
	}
}

// stack is one running pair of apps and their shared stores.
type stack struct {
	lane, driver, serialization string
	// write goes through a proxy to a lane that writes sessions, read to one marked read_only_session
	write, read string
	db          *sql.DB
	sqlDriver   string
	rdb         *redis.Client
}

func newStack(t *testing.T, rdb *redis.Client, script, redisPort, laneBin, proxyBin, lane, driver, serialization string) *stack {
	dir := t.TempDir()
	on := databaseFor(t, dir)
	if err := rdb.FlushAll(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	phpEnv := []string{
		"STATE=" + dir, "SERIALIZATION=" + serialization, "APP_ENV=production", "APP_DEBUG=true", "APP_KEY=" + appKey,
		"APP_URL=http://" + host, "LOG_CHANNEL=stderr",
		"SESSION_DRIVER=" + driver, "SESSION_COOKIE=" + session, "SESSION_CONNECTION=default", "CACHE_STORE=array",
		"REDIS_CLIENT=predis", "REDIS_HOST=127.0.0.1", "REDIS_PORT=" + redisPort, "REDIS_DB=0",
		"REDIS_PREFIX=app-database-", "CACHE_PREFIX=app-cache-", "BCRYPT_ROUNDS=4", "PHP_CLI_SERVER_WORKERS=6",
	}
	if driver == "database" { // for redis it names the redis connection; for database it would name a database one
		phpEnv = slices.DeleteFunc(phpEnv, func(v string) bool { return v == "SESSION_CONNECTION=default" })
	}
	phpEnv = append(phpEnv, on.php...)
	run(t, dir, phpEnv, "php", script, "setup")
	phpPort := freePort(t)
	start(t, dir, phpPort, phpEnv, "php", "-S", "127.0.0.1:"+phpPort, script)

	s := &stack{lane: lane, driver: driver, serialization: serialization, rdb: rdb}
	db, err := sql.Open(on.driver, on.dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s.db, s.sqlDriver = db, on.driver

	for _, readOnly := range []bool{false, true} {
		lanePort, port := freePort(t), freePort(t)
		c := map[string]any{
			"lanes":    map[string]any{lane: map[string]any{"url": "http://127.0.0.1:" + lanePort, "read_only_session": readOnly}},
			"routes":   []any{map[string]any{"path": "/lane/*", "lane": lane}},
			"app":      map[string]any{"url": "http://" + host},
			"session":  map[string]any{"driver": driver, "cookie": session, "table": "sessions", "serialization": serialization, "lifetime": 120, "authenticate_session": true, "users": map[string]any{"table": "users", "id": "id", "password": "password", "remember_token": "remember_token", "deleted_at": "deleted_at"}},
			"redis":    map[string]any{"url": "redis://127.0.0.1:" + redisPort, "prefix": "app-database-", "session_db": 0},
			"cache":    map[string]any{"prefix": "app-cache-"},
			"database": map[string]any{"url": on.url},
		}
		c["app_key"] = appKey
		c["app"] = map[string]any{"url": "http://" + host, "key": appKey}
		raw, _ := json.Marshal(c)
		config := filepath.Join(dir, fmt.Sprintf("config-%t.json", readOnly))
		if err := os.WriteFile(config, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		env := []string{
			"APP_ENV=production", "APP_URL=http://" + host, "APP_KEY=" + appKey,
			"SESSION_DRIVER=" + driver, "SESSION_COOKIE=" + session, "SESSION_ENCRYPT=false",
			"SERVER_HOST=127.0.0.1", "SERVER_PORT=" + lanePort, "LANESHIFT_CONFIG=" + config,
			"LANE_DB_DRIVER=" + on.driver, "LANE_DB_DSN=" + on.dsn, "DATABASE_URL=" + on.url, "BCRYPT_ROUNDS=4",
		}
		if readOnly {
			env = append(env, "LANE_READ_ONLY=1")
		}
		start(t, dir, lanePort, env, laneBin, "serve")
		start(t, dir, port, nil, proxyBin, "-config", config, "-listen", "127.0.0.1:"+port, "-php", "http://127.0.0.1:"+phpPort, "-access-log", "off")
		if readOnly {
			s.read = "http://127.0.0.1:" + port
		} else {
			s.write = "http://127.0.0.1:" + port
		}
	}
	return s
}

// stored is what the store holds for a session id: serialize() or JSON, and whether it is there at all.
func (s *stack) stored(t *testing.T, id string) (string, bool) {
	t.Helper()
	if s.driver == "redis" {
		v, err := s.rdb.Get(context.Background(), "app-database-app-cache-"+id).Result()
		if err == redis.Nil {
			return "", false
		}
		if err != nil {
			t.Fatal(err)
		}
		return v, true
	}
	var v string
	placeholder := "?"
	if s.sqlDriver == "pgx" {
		placeholder = "$1"
	}
	err := s.db.QueryRow("select payload from sessions where id = "+placeholder, id).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// browser keeps cookies and the CSRF token it was last shown.
type browser struct {
	t       *testing.T
	base    string
	http    *http.Client
	token   string
	cookies []*http.Cookie // the Set-Cookie headers of the last response
}

func (s *stack) browser(t *testing.T) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, base: s.write, http: &http.Client{Jar: jar, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// The jar files cookies under the Host header the requests carry, not the proxy's address.
var site = &url.URL{Scheme: "http", Host: host, Path: "/"}

// copy is another browser holding this one's cookies as they are now (or only those whose name starts with prefix).
func (b *browser) copy(prefix string) *browser {
	jar, _ := cookiejar.New(nil)
	var kept []*http.Cookie
	for _, c := range b.http.Jar.Cookies(site) {
		if strings.HasPrefix(c.Name, prefix) {
			kept = append(kept, c)
		}
	}
	if len(kept) == 0 {
		b.t.Fatalf("no cookie starting with %q to copy", prefix)
	}
	jar.SetCookies(site, kept)
	h := *b.http
	h.Jar = jar
	return &browser{t: b.t, base: b.base, http: &h, token: b.token}
}

func (b *browser) send(method, path string, headers ...string) (int, map[string]any) {
	req, err := http.NewRequest(method, b.base+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	req.Host = host
	req.Header.Set("Accept", "application/json")
	if method != "GET" {
		req.Header.Set("X-CSRF-TOKEN", b.token)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Error(err) // not Fatal: some calls run in goroutines
		return 0, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	b.cookies = res.Cookies()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil && res.StatusCode != 302 {
		body = map[string]any{"body": fmt.Sprintf("%.600s", raw)}
		if res.StatusCode < 300 {
			b.t.Errorf("%s %s: not JSON: %v", method, path, body)
		}
	}
	return res.StatusCode, body
}

// get reads /whoami (PHP) or /lane/me (the lane) and remembers the token.
func (b *browser) get(path string) map[string]any {
	b.t.Helper()
	status, body := b.send("GET", path)
	if status == 401 { // AuthenticateSession just ended this login
		return map[string]any{}
	}
	if status != 200 {
		b.t.Errorf("GET %s = %d %v", path, status, body)
		return map[string]any{}
	}
	b.token, _ = body["token"].(string)
	return body
}

// post sends the token last seen; it must succeed (302 is PHP's redirect).
func (b *browser) post(path string) {
	b.t.Helper()
	if status, body := b.send("POST", path); status != 200 && status != 302 {
		b.t.Errorf("POST %s = %d %v", path, status, body)
	}
}

// user is who the app at path says this browser is: nil for a guest, else 1.
func (b *browser) user(path string) string {
	b.t.Helper()
	if u := b.get(path)["user"]; u != nil {
		return fmt.Sprint(u)
	}
	return ""
}

// login signs in as Ann on PHP ("/login") or on the lane ("/lane/login").
func (b *browser) login(path, password, extra string) {
	b.t.Helper()
	me := "/whoami"
	if strings.HasPrefix(path, "/lane/") {
		me = "/lane/me"
	}
	b.get(me)
	b.post(path + "?email=ann@example.com&password=" + password + extra)
	b.get(me)
}

func (b *browser) id() string {
	b.t.Helper()
	id, _ := b.get("/whoami")["id"].(string)
	return id
}

func want(t *testing.T, what string, got, expected any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(expected)
	if string(g) != string(w) {
		t.Errorf("%s: got %s, want %s", what, g, w)
	}
}

func data(body map[string]any) map[string]any {
	m, _ := body["session"].(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

// attributes of a Set-Cookie that decide where a browser sends it
func attributes(cookies []*http.Cookie, name string) string {
	for _, c := range cookies {
		if c.Name == name {
			return fmt.Sprintf("path=%s domain=%s secure=%t httponly=%t samesite=%d", c.Path, c.Domain, c.Secure, c.HttpOnly, c.SameSite)
		}
	}
	return "not set"
}

func testLane(t *testing.T, s *stack) {
	t.Run("fixation and id regeneration on login", func(t *testing.T) {
		victim := s.browser(t)
		planted := victim.id()
		attacker := victim.copy(session)
		oldToken := victim.token

		victim.login("/lane/login", "secret", "")
		want(t, "lane after login", victim.user("/lane/me"), "1")
		want(t, "PHP after lane login", victim.user("/whoami"), "1")
		if id := victim.id(); id == planted {
			t.Errorf("login kept the session id %s", id)
		}
		if _, ok := s.stored(t, planted); ok {
			t.Error("the session from before login is still stored")
		}
		want(t, "a browser holding the old cookie, on PHP", attacker.user("/whoami"), "")
		want(t, "a browser holding the old cookie, on the lane", attacker.user("/lane/me"), "")

		// CSRF rotation
		victim.get("/whoami")
		if victim.token == oldToken {
			t.Error("the CSRF token survived login")
		}
		fresh := victim.token
		victim.token = oldToken
		status, _ := victim.send("POST", "/put?key=k&value=v")
		want(t, "PHP POST with the token from before login", status, 419)
		victim.token = fresh
		victim.post("/put?key=k&value=v")
	})

	t.Run("cookies are PHP's", func(t *testing.T) {
		b := s.browser(t)
		b.get("/whoami")
		php := b.cookies
		b = s.browser(t)
		b.get("/lane/me")
		for _, name := range []string{session, "XSRF-TOKEN"} {
			want(t, name+" attributes", attributes(b.cookies, name), attributes(php, name))
		}
		// PHP accepts the lane's XSRF-TOKEN cookie as the header axios sends
		for _, c := range b.http.Jar.Cookies(site) {
			if c.Name == "XSRF-TOKEN" {
				value, _ := url.QueryUnescape(c.Value)
				b.token = ""
				status, body := b.send("POST", "/put?key=k&value=v", "X-XSRF-TOKEN", value)
				want(t, fmt.Sprintf("PHP POST with the lane's XSRF cookie %v", body["message"]), status, 200)
			}
		}
	})

	t.Run("logout on the lane", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "&remember=1")
		id := b.id()
		stolen, remembered := b.copy(""), b.copy("remember_web")
		b.get("/lane/me")
		b.post("/lane/logout")
		if _, ok := s.stored(t, id); ok {
			t.Error("the logged-out session is still stored")
		}
		want(t, "this browser, lane", b.user("/lane/me"), "")
		want(t, "this browser, PHP", b.user("/whoami"), "")
		want(t, "a copy of its cookies, PHP", stolen.user("/whoami"), "")
		want(t, "a copy of its cookies, lane", stolen.user("/lane/me"), "")
		want(t, "PHP's remember cookie after lane logout", remembered.user("/whoami"), "")
	})

	t.Run("logout on PHP", func(t *testing.T) {
		b := s.browser(t)
		b.login("/lane/login", "secret", "&remember=1")
		want(t, "PHP after lane login", b.user("/whoami"), "1")
		stolen, remembered := b.copy(session), b.copy("remember_web")
		b.get("/whoami")
		b.post("/logout")
		want(t, "this browser, lane", b.user("/lane/me"), "")
		want(t, "a copy of the session cookie, lane", stolen.user("/lane/me"), "")
		want(t, "the lane's remember cookie after PHP logout", remembered.user("/lane/me"), "")
	})

	// a lane that drops the login without invalidating the session
	t.Run("login forgotten on the lane", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "")
		b.get("/lane/me")
		b.post("/lane/forget?key=_auth")
		want(t, "lane", b.user("/lane/me"), "")
		want(t, "PHP", b.user("/whoami"), "")
	})

	t.Run("logout of the current device on PHP", func(t *testing.T) {
		b := s.browser(t)
		b.login("/lane/login", "secret", "&remember=1")
		b.get("/whoami")
		b.post("/logout-current")
		want(t, "this browser, PHP", b.user("/whoami"), "")
		want(t, "this browser, lane", b.user("/lane/me"), "")
	})

	t.Run("PHP logout during a slow lane request", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "")
		id := b.id()
		b.get("/lane/me")
		other := b.copy(session)
		var wg sync.WaitGroup
		wg.Add(1)
		slow := b.copy("")
		go func() { defer wg.Done(); slow.post("/lane/slow") }()
		time.Sleep(500 * time.Millisecond)
		other.get("/whoami")
		other.post("/logout")
		wg.Wait()
		if _, ok := s.stored(t, id); ok {
			t.Error("the slow request brought the logged-out session back")
		}
		want(t, "the slow browser afterwards", slow.user("/whoami"), "")
	})

	t.Run("overlapping writers", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "")
		b.get("/lane/me")
		var wg sync.WaitGroup
		for i := range 8 {
			path := fmt.Sprintf("/lane/put?key=l%d&value=1", i)
			if i%2 == 1 {
				path = fmt.Sprintf("/put?key=p%d&value=1", i)
			}
			c := b.copy("")
			wg.Add(1)
			go func() { defer wg.Done(); c.post(path) }()
		}
		wg.Wait()
		want(t, "still logged in on PHP", b.user("/whoami"), "1")
		want(t, "still logged in on the lane", b.user("/lane/me"), "1")
	})

	t.Run("values, flash and errors", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "")
		b.get("/lane/me")
		b.post("/lane/put?key=cart&value=apples")
		want(t, "PHP sees the lane's put", data(b.get("/whoami"))["cart"], "apples")
		b.post("/put?key=coupon&value=half")
		want(t, "lane sees PHP's put", data(b.get("/lane/me"))["coupon"], "half")
		b.post("/lane/forget?key=cart")
		want(t, "PHP after the lane forgot", data(b.get("/whoami"))["cart"], nil)

		b.post("/lane/flash")
		seen := b.get("/whoami")
		want(t, "PHP sees the lane's flash", data(seen)["status"], "from lane")
		want(t, "PHP sees the lane's errors", seen["errors"], map[string]any{"name": []string{"lane says no"}})
		seen = b.get("/whoami")
		want(t, "the flash is gone", data(seen)["status"], nil)
		want(t, "the errors are gone", seen["errors"], nil)

		b.post("/flash")
		seen = b.get("/lane/me")
		want(t, "lane sees PHP's flash", data(seen)["status"], "from php")
		want(t, "lane sees PHP's errors", strings.Contains(fmt.Sprint(seen["errors"]), "php says no"), true)
		seen = b.get("/lane/me")
		want(t, "PHP's flash is gone on the lane", data(seen)["status"], nil)
		want(t, "PHP's errors are gone on PHP", b.get("/whoami")["errors"], nil)
	})

	t.Run("PHP values survive a lane write and login", func(t *testing.T) {
		b := s.browser(t)
		b.get("/whoami")
		b.post("/objects")
		check := func(when string) {
			t.Helper()
			seen := b.get("/whoami")
			want(t, when+": number", seen["number"], "integer")
			if s.serialization == "php" {
				want(t, when+": object", seen["object"], "stdClass")
				want(t, when+": Carbon", seen["when"], `Illuminate\Support\Carbon`)
			}
		}
		check("before")
		b.get("/lane/me")
		b.post("/lane/put?key=cart&value=apples")
		check("after a lane write")
		b.login("/lane/login", "secret", "")
		check("after logging in on the lane")
	})

	// a lane route that lets a visitor choose a session key must not choose who PHP thinks they are
	t.Run("session writes cannot change the user", func(t *testing.T) {
		const login = "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"
		guest := s.browser(t)
		guest.get("/lane/me")
		guest.post("/lane/put?key=" + login + "&value=2")
		want(t, "guest who put PHP's login key", guest.user("/whoami"), "")

		b := s.browser(t)
		b.login("/login", "secret", "")
		b.get("/lane/me")
		b.post("/lane/forget?key=password_hash_web")
		b.post("/lane/put?key=" + login + "&value=2")
		want(t, "user 1 who put PHP's login key", b.user("/whoami"), "1")

		for _, key := range []string{"_auth.web.id", "_auth.web.fingerprint"} {
			b := s.browser(t)
			b.login("/login", "secret", "")
			b.get("/lane/me")
			b.send("POST", "/lane/put?key="+key+"&value=2")
			if u := b.user("/whoami"); u == "2" {
				t.Errorf("put %s made PHP see user %s", key, u)
			}
		}

		// forging what the adapter carries, in the request that changes the id
		forged := base64.StdEncoding.EncodeToString([]byte(`a:1:{s:6:"forged";s:3:"yes";}`))
		b = s.browser(t)
		b.get("/lane/me")
		b.send("POST", "/lane/put?key=_laneshift.raw&regenerate=1&value="+url.QueryEscape(forged))
		want(t, "forged carried payload", data(b.get("/whoami"))["forged"], nil)

		if s.lane == "go" { // the token is not part of Go's session data; in Rust it is, and put sets the lane's own
			b = s.browser(t)
			b.login("/login", "secret", "")
			b.get("/lane/me")
			b.post("/lane/put?key=_token&value=chosen")
			b.get("/whoami")
			if b.token == "chosen" {
				t.Error("a lane put chose PHP's CSRF token")
			}
		}
	})

	t.Run("read-only lane", func(t *testing.T) {
		b := s.browser(t)
		b.login("/login", "secret", "")
		id := b.id()
		before, _ := s.stored(t, id)
		ro := b.copy("")
		ro.base = s.read
		want(t, "read-only lane sees the login", ro.user("/lane/me"), "1")
		if slices.ContainsFunc(ro.cookies, func(c *http.Cookie) bool { return c.Name == session || c.Name == "XSRF-TOKEN" }) {
			t.Errorf("marked lane sent %v", ro.cookies)
		}
		ro.post("/lane/put?key=cart&value=apples")
		ro.post("/lane/logout")
		after, _ := s.stored(t, id)
		want(t, "stored session", after, before)
		want(t, "still logged in on PHP", b.user("/whoami"), "1")
	})

	testRememberAndPasswordless(t, s)

	// the last two change the password
	t.Run("AuthenticateSession: PHP logs out other devices", func(t *testing.T) {
		b, other := s.browser(t), s.browser(t)
		b.login("/lane/login", "secret", "")
		want(t, "PHP accepts the lane's login", b.user("/whoami"), "1")
		want(t, "and again", b.user("/whoami"), "1")
		other.login("/login", "secret", "")
		other.post("/logout-others?password=secret")
		want(t, "the lane's login after logoutOtherDevices, lane", b.user("/lane/me"), "")
		want(t, "the lane's login after logoutOtherDevices, PHP", b.user("/whoami"), "")
		want(t, "and stays so", b.user("/whoami"), "")
	})

	t.Run("AuthenticateSession: password changed on the lane", func(t *testing.T) {
		b, other := s.browser(t), s.browser(t)
		other.login("/login", "secret", "")
		b.login("/lane/login", "secret", "")
		b.post("/lane/password?password=changed-secret-1")
		want(t, "this device, lane", b.user("/lane/me"), "1")
		want(t, "this device, PHP", b.user("/whoami"), "1")
		want(t, "the other device, lane", other.user("/lane/me"), "")
		want(t, "the other device, PHP", other.user("/whoami"), "")
	})
}
