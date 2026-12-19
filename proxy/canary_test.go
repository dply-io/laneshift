package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type phpFixtures struct {
	Buckets []struct {
		Key    string `json:"key"`
		Bucket int    `json:"bucket"`
	} `json:"buckets"`
	RouteKeys []struct {
		Methods []string `json:"methods"`
		Path    string   `json:"path"`
		Key     string   `json:"key"`
	} `json:"route_keys"`
}

func loadFixtures(t *testing.T) phpFixtures {
	t.Helper()
	b, err := os.ReadFile("testdata/php_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f phpFixtures
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// The bucket must be PHP's crc32($key) % 100 for every kind of sticky key.
func TestCanaryBucketMatchesPHP(t *testing.T) {
	f := loadFixtures(t)
	if len(f.Buckets) < 40 {
		t.Fatal("fixtures missing")
	}
	for _, b := range f.Buckets {
		if got := canaryBucket(b.Key); got != b.Bucket {
			t.Errorf("bucket(%q) = %d, PHP says %d", b.Key, got, b.Bucket)
		}
	}
}

// route-key = md5("<METHODS>|<path>"); the fixtures come from PHP's md5().
func TestRouteKeyMatchesPHP(t *testing.T) {
	f := loadFixtures(t)
	for _, rk := range f.RouteKeys {
		ms, _ := json.Marshal(rk.Methods)
		cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"rust":{"url":"http://127.0.0.1:1"}},"routes":[{"path":%q,"lane":"rust","methods":%s}]}`, rk.Path, ms)), "http://127.0.0.1:1")
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Routes[0].Key; got != rk.Key {
			t.Errorf("route key %v %s = %s, PHP %s", rk.Methods, rk.Path, got, rk.Key)
		}
	}
}

func TestCanaryConfigValidation(t *testing.T) {
	bad := map[string]string{
		`{"percent":101,"lane":"rust"}`:                                "out of range",
		`{"percent":10,"lane":"nope"}`:                                 "unknown lane",
		`{"percent":10,"lane":"php"}`:                                  "own lane",
		`{"percent":10,"lane":"rust","sticky":"cookie"}`:               "sticky",
		`{"percent":10,"lane":"rust","sticky":"header:"}`:              "header:<Name>",
		`{"percent":10,"lane":"rust","sticky":"header:X Tenant"}`:      "header:<Name>",
		`{"percent":10,"lane":"rust","sticky":"cookie:a;b"}`:           "cookie:<name>",
		`{"percent":10,"lane":"rust","sticky":"user"}`:                 "sticky",
		`{"percent":10,"lane":"rust","rollback":{"max_error_rate":5}}`: "fraction",
	}
	for c, want := range bad {
		_, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://127.0.0.1:1"}},"routes":[{"path":"/x*","lane":"php","canary":`+c+`}]}`), "http://127.0.0.1:1")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", c, err, want)
		}
	}
}

type canaryEnv struct {
	url       string
	p         *Proxy
	php, rust atomic.Int64
	rdb       *RedisClient
	redisURL  string
	routeKey  string
}

// canaryFixture: route /c/* is php (stable) with `canary` as its option; rust is the canary lane.
func canaryFixture(t *testing.T, canary, extra string, withRedis bool, rustStatus func() int) *canaryEnv {
	t.Helper()
	env := &canaryEnv{}
	phpL := lane("php", func(w http.ResponseWriter, r *http.Request) { env.php.Add(1); fmt.Fprint(w, "php") })
	rustL := lane("rust", func(w http.ResponseWriter, r *http.Request) {
		env.rust.Add(1)
		if rustStatus != nil {
			w.WriteHeader(rustStatus())
		}
		fmt.Fprint(w, "rust")
	})
	t.Cleanup(phpL.Close)
	t.Cleanup(rustL.Close)
	if withRedis {
		env.redisURL = startRedis(t)
		env.rdb, _ = ParseRedisURL(env.redisURL)
		extra += `,"rate_limit":{"redis":"` + env.redisURL + `","prefix":"cn_"}`
	}
	srv, p := newProxyServer(t, `{"path":"/c/*","lane":"php","canary":`+canary+`}`,
		map[string]string{"php": phpL.URL, "rust": rustL.URL}, extra, nil)
	env.url, env.p = srv.URL, p
	env.routeKey = p.cfg.Load().Routes[0].Key
	return env
}

func laneOf(t *testing.T, env *canaryEnv, hdr ...string) (lane, canary string) {
	t.Helper()
	resp, _ := get(t, env.url+"/c/x", hdr...)
	return resp.Header.Get("X-Laneshift-Lane"), resp.Header.Get("X-Laneshift-Canary")
}

func TestCanarySplitWithoutStickiness(t *testing.T) {
	env := canaryFixture(t, `{"percent":30,"lane":"rust","sticky":"none"}`, "", false, nil)
	var i atomic.Int64
	env.p.Rand = func() float64 { return float64(i.Add(1)%100) / 100 } // exactly uniform
	counts := map[string]int{}
	for n := 0; n < 100; n++ {
		l, c := laneOf(t, env)
		counts[l+"/"+c]++
	}
	if counts["rust/canary"] != 30 || counts["php/stable"] != 70 {
		t.Errorf("split = %v, want 30 canary rust / 70 stable php", counts)
	}
}

func TestCanaryStickySessionMatchesPHPBuckets(t *testing.T) {
	f := loadFixtures(t)
	env := canaryFixture(t, `{"percent":50,"lane":"rust","sticky":"session"}`, "", false, nil)
	checked := 0
	for _, b := range f.Buckets {
		if b.Key == "" || strings.ContainsAny(b.Key, " ;,\"\\") || len(b.Key) > 200 || strings.ContainsFunc(b.Key, func(r rune) bool { return r > 126 }) {
			continue
		}
		want := "php"
		if b.Bucket < 50 {
			want = "rust"
		}
		for i := 0; i < 2; i++ { // sticky: same answer every time
			if l, _ := laneOf(t, env, "Cookie", "laravel_session="+b.Key); l != want {
				t.Fatalf("cookie %q (bucket %d): served by %s, want %s", b.Key, b.Bucket, l, want)
			}
		}
		checked++
	}
	if checked < 30 {
		t.Fatalf("only %d keys checked", checked)
	}
	// an app-specific cookie name (SESSION_COOKIE=laneshift_demo_session) sticks too
	a, _ := laneOf(t, env, "Cookie", "laneshift_demo_session=abc")
	b, _ := laneOf(t, env, "Cookie", "laneshift_demo_session=abc")
	if a != b {
		t.Error("custom-named session cookie is not sticky")
	}
}

func TestCanaryStickyIP(t *testing.T) {
	// 127.0.0.1 has PHP bucket 32
	for pct, want := range map[int]string{33: "rust", 32: "php"} {
		env := canaryFixture(t, fmt.Sprintf(`{"percent":%d,"lane":"rust","sticky":"ip"}`, pct), "", false, nil)
		if l, _ := laneOf(t, env); l != want {
			t.Errorf("percent %d: %s, want %s", pct, l, want)
		}
	}
}

// sticky "header:X-Tenant-Id" / "cookie:tenant": the value picks the lane, so percent is a share of tenants.
func TestCanaryStickyByRequestValue(t *testing.T) {
	for _, tc := range []struct{ sticky, by string }{{"header:X-Tenant-Id", "header"}, {"cookie:tenant", "cookie"}} {
		env := canaryFixture(t, fmt.Sprintf(`{"percent":30,"lane":"rust","sticky":%q}`, tc.sticky), "", false, nil)
		req := func(v string) []string {
			if tc.by == "header" {
				return []string{"X-Tenant-Id", v}
			}
			return []string{"Cookie", "laravel_session=other; tenant=" + v}
		}
		canaryTenants := 0
		const n = 1000
		for i := 0; i < n; i++ {
			v := fmt.Sprintf("tenant-%d", i)
			first, _ := laneOf(t, env, req(v)...)
			if i < 50 { // same value, same lane, every time
				for j := 0; j < 3; j++ {
					if again, _ := laneOf(t, env, req(v)...); again != first {
						t.Fatalf("%s %s flipped %s -> %s", tc.sticky, v, first, again)
					}
				}
			}
			if want := canaryBucket(v) < 30; (first == "rust") != want {
				t.Fatalf("%s %s: lane %s, bucket %d", tc.sticky, v, first, canaryBucket(v))
			}
			if first == "rust" {
				canaryTenants++
			}
		}
		if canaryTenants < 240 || canaryTenants > 360 {
			t.Errorf("%s: %d of %d tenants in the canary, want about 30%%", tc.sticky, canaryTenants, n)
		}
	}
}

// Without the header or cookie the route behaves as sticky "session".
func TestCanaryStickyByValueFallsBackToSession(t *testing.T) {
	for _, sticky := range []string{"header:X-Tenant-Id", "cookie:tenant"} {
		env := canaryFixture(t, fmt.Sprintf(`{"percent":50,"lane":"rust","sticky":%q}`, sticky), "", false, nil)
		ref := canaryFixture(t, `{"percent":50,"lane":"rust","sticky":"session"}`, "", false, nil)
		for i := 0; i < 40; i++ {
			c := fmt.Sprintf("laravel_session=s%d", i)
			a, _ := laneOf(t, env, "Cookie", c)
			b, _ := laneOf(t, ref, "Cookie", c)
			if a != b {
				t.Fatalf("%s: session %d went %s, plain session sticky says %s", sticky, i, a, b)
			}
		}
		// an empty value counts as missing
		a, _ := laneOf(t, env, "X-Tenant-Id", "", "Cookie", "laravel_session=s1; tenant=")
		b, _ := laneOf(t, ref, "Cookie", "laravel_session=s1")
		if a != b {
			t.Errorf("%s: empty value did not fall back", sticky)
		}
	}
}

func TestCanaryZeroAndHundred(t *testing.T) {
	for pct, want := range map[int]string{0: "php", 100: "rust"} {
		env := canaryFixture(t, fmt.Sprintf(`{"percent":%d,"lane":"rust","sticky":"none"}`, pct), "", false, nil)
		for i := 0; i < 20; i++ {
			if l, _ := laneOf(t, env); l != want {
				t.Fatalf("percent %d went to %s", pct, l)
			}
		}
	}
}

func redisHash(t *testing.T, rdb *RedisClient, key string) map[string]string {
	t.Helper()
	v, err := rdb.Do(context.Background(), "HGETALL", key)
	if err != nil {
		t.Fatal(err)
	}
	h := map[string]string{}
	if arr, ok := v.([]any); ok {
		for i := 0; i+1 < len(arr); i += 2 {
			h[arr[i].(string)], _ = arr[i+1].(string)
		}
	}
	return h
}

func TestCanaryAutoRollbackOnErrorsPersistsToRedis(t *testing.T) {
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none","rollback":{"max_error_rate":0.2,"min_requests":5,"window_seconds":30}}`,
		"", true, func() int { return 500 })
	for i := 0; i < 4; i++ { // below min_requests: no judgement yet
		if l, c := laneOf(t, env); l != "rust" || c != "canary" {
			t.Fatalf("req %d: %s/%s", i, l, c)
		}
	}
	if l, _ := laneOf(t, env); l != "rust" { // the 5th trips it, but is itself served by the canary
		t.Fatal(l)
	}
	for i := 0; i < 5; i++ { // from now on everything is stable
		if l, c := laneOf(t, env); l != "php" || c != "stable" {
			t.Fatalf("after rollback: %s/%s", l, c)
		}
	}
	var h map[string]string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if h = redisHash(t, env.rdb, "cn_laneshift:canary:"+env.routeKey); h["percent"] != "" {
			break
		}
	}
	if h["percent"] != "0" || h["rolled_back_at"] == "" || !strings.Contains(h["reason"], "5xx rate") || h["updated_at"] == "" {
		t.Fatalf("redis state = %v", h)
	}
	if _, err := time.Parse(time.RFC3339, h["rolled_back_at"]); err != nil {
		t.Errorf("rolled_back_at %q: %v", h["rolled_back_at"], err)
	}
	st := env.p.Stats()
	cv := st.Routes[0].Canary
	if cv == nil || !cv.RolledBack || cv.Percent != 0 || cv.Reason == "" {
		t.Errorf("stats canary = %+v", cv)
	}
	if len(st.Events) != 1 || st.Events[0].Type != "rollback" {
		t.Errorf("events = %+v", st.Events)
	}
}

func TestCanaryDoesNotRollBackBelowThreshold(t *testing.T) {
	var n atomic.Int64
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none","rollback":{"max_error_rate":0.5,"min_requests":10,"window_seconds":30}}`,
		"", false, func() int { // 3 of 10 fail: 30% < 50%
			if n.Add(1)%10 < 3 {
				return 500
			}
			return 200
		})
	for i := 0; i < 30; i++ {
		if l, _ := laneOf(t, env); l != "rust" {
			t.Fatalf("rolled back at request %d though only 30%% fail", i)
		}
	}
}

func TestCanaryTransportFailureCountsAsError(t *testing.T) {
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none","rollback":{"max_error_rate":0.1,"min_requests":3,"window_seconds":30}}`, "", false, nil)
	env.p.cfg.Load().Lanes["rust"].Host = "127.0.0.1:1" // the canary lane is down: the proxy answers 502
	for i := 0; i < 3; i++ {
		if r, _ := get(t, env.url+"/c/x"); r.StatusCode != 502 {
			t.Fatalf("status %d", r.StatusCode)
		}
	}
	if l, _ := laneOf(t, env); l != "php" {
		t.Fatalf("not rolled back after 3 refused connections: %s", l)
	}
}

func TestCanaryLiveRedisPercentWinsOverConfig(t *testing.T) {
	old := canaryRefresh
	canaryRefresh = 30 * time.Millisecond
	t.Cleanup(func() { canaryRefresh = old })
	env := canaryFixture(t, `{"percent":0,"lane":"rust","sticky":"none"}`, "", true, nil)
	if l, _ := laneOf(t, env); l != "php" {
		t.Fatal("config 0% must serve php")
	}
	key := "cn_laneshift:canary:" + env.routeKey
	waitLane := func(want string) {
		t.Helper()
		var got string
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			if got, _ = laneOf(t, env); got == want {
				return
			}
		}
		t.Fatalf("lane never became %s (last %s)", want, got)
	}
	env.rdb.Do(context.Background(), "HSET", key, "percent", 100, "updated_at", "now")
	waitLane("rust")
	env.rdb.Do(context.Background(), "HSET", key, "percent", 0)
	waitLane("php")
	env.rdb.Do(context.Background(), "HSET", key, "percent", 100)
	waitLane("rust")
	env.rdb.Do(context.Background(), "DEL", key) // no live state: back to the config (0%)
	waitLane("php")
}

func TestCanaryRedisZeroBeatsConfigAndShowsReason(t *testing.T) {
	old := canaryRefresh
	canaryRefresh = 30 * time.Millisecond
	t.Cleanup(func() { canaryRefresh = old })
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none"}`, "", true, nil)
	env.rdb.Do(context.Background(), "HSET", "cn_laneshift:canary:"+env.routeKey, "percent", 0, "rolled_back_at", "2026-01-01T00:00:00Z", "reason", "manual")
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		if l, _ := laneOf(t, env); l == "php" {
			break
		}
	}
	if l, _ := laneOf(t, env); l != "php" {
		t.Fatal("redis percent=0 must beat config 100")
	}
	cv := env.p.Stats().Routes[0].Canary
	if !cv.RolledBack || cv.Reason != "manual" || cv.RolledBackAt != "2026-01-01T00:00:00Z" {
		t.Errorf("view = %+v", cv)
	}
}

func TestCanaryRollbackWithoutRedisAndConfigEditResets(t *testing.T) {
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none","rollback":{"max_error_rate":0.1,"min_requests":3,"window_seconds":30}}`,
		"", false, func() int { return 500 })
	for i := 0; i < 3; i++ {
		laneOf(t, env)
	}
	if l, _ := laneOf(t, env); l != "php" {
		t.Fatal("no local rollback without redis")
	}
	// an operator edits the config (new percent) and reloads: that wins over the stale local rollback
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{"rust":{"url":%q},"php":{"url":%q}},"routes":[{"path":"/c/*","lane":"php","canary":{"percent":90,"lane":"rust","sticky":"none"}}]}`,
		env.p.cfg.Load().Lanes["rust"].String(), env.p.cfg.Load().Lanes["php"].String())), "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	env.p.SetConfig(cfg)
	env.p.Rand = func() float64 { return 0.1 }
	if l, _ := laneOf(t, env); l != "rust" {
		t.Fatalf("edited config ignored: %s", l)
	}
}

func TestCanaryRollbackOnShadowDiffRate(t *testing.T) {
	dir := t.TempDir()
	// php (stable) answers "php"; the canary lane answers "rust", so every shadow diff differs.
	env := canaryFixture(t, `{"percent":100,"lane":"rust","sticky":"none","rollback":{"max_diff_rate":0.3,"min_requests":4,"window_seconds":30}}`,
		`,"shadow":{"sample":1,"report":"`+dir+`/shadow.jsonl"}`, false, nil)
	env.p.cfg.Load().Routes[0].Shadow = true
	for i := 0; i < 4; i++ {
		get(t, env.url+"/c/x")
		env.p.wg.Wait()
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && env.p.Stats().Routes[0].Canary.Percent != 0; time.Sleep(10 * time.Millisecond) {
	}
	cv := env.p.Stats().Routes[0].Canary
	if cv.Percent != 0 || !cv.RolledBack || !strings.Contains(cv.Reason, "shadow diff rate") {
		t.Fatalf("canary = %+v", cv)
	}
	if rate := env.p.Stats().Routes[0].ShadowDiffRate; rate == nil || *rate != 1 {
		t.Errorf("shadow diff rate = %v", rate)
	}
	if l, _ := laneOf(t, env); l != "php" {
		t.Errorf("served by %s after diff rollback", l)
	}
}

// What `php artisan laneshift:canary set` writes (through Laravel's own Redis connection) steers the
// proxy, and PHP can read the state the proxy writes on rollback.
func TestCanaryRedisInteropWithLaravel(t *testing.T) {
	old := canaryRefresh
	canaryRefresh = 30 * time.Millisecond
	t.Cleanup(func() { canaryRefresh = old })
	env := canaryFixture(t, `{"percent":0,"lane":"rust","sticky":"none"}`, "", true, nil)
	php := laravelRedis(t, env.redisURL)
	php("canary-set", "cn_", env.routeKey, "100")
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		if l, _ := laneOf(t, env); l == "rust" {
			break
		}
	}
	if l, _ := laneOf(t, env); l != "rust" {
		t.Fatal("percent written by Laravel's Redis connection was not picked up")
	}
	env.p.rolledBack(env.p.cfg.Load(), env.p.cfg.Load().Routes[0], "unit test reason")
	time.Sleep(150 * time.Millisecond)
	var got map[string]string
	if err := json.Unmarshal(php("canary-get", "cn_", env.routeKey), &got); err != nil {
		t.Fatal(err)
	}
	if got["percent"] != "0" || got["reason"] != "unit test reason" || got["rolled_back_at"] == "" {
		t.Errorf("PHP reads %v", got)
	}
}

// laravelRedis returns a runner for testdata/laravel_interop.php against redisURL, or skips.
func laravelRedis(t *testing.T, redisURL string) func(args ...string) []byte {
	t.Helper()
	demo := "../demo"
	if _, err := os.Stat(demo + "/vendor/autoload.php"); err != nil {
		t.Skip("demo/vendor not installed (composer install in demo/)")
	}
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php not installed")
	}
	port := redisURL[strings.LastIndex(redisURL, ":")+1 : strings.LastIndex(redisURL, "/")]
	return func(args ...string) []byte {
		t.Helper()
		out, err := exec.Command("php", append([]string{"testdata/laravel_interop.php", demo, port}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("php %v: %v\n%s", args, err, out)
		}
		return out
	}
}

// A Redis read that started before a rollback was decided must not bring the old percent back.
func TestCanaryStaleFetchCannotUndoRollback(t *testing.T) {
	ct := &canaryTracker{key: "k"}
	ct.apply(map[string]string{"percent": "50"}, ct.seq())
	stale := ct.seq() // a fetch starts here...
	ct.mu.Lock()
	ct.percent, ct.localRB = 0, true // ...the rollback lands...
	ct.rbSeq++
	ct.mu.Unlock()
	ct.apply(map[string]string{"percent": "50"}, stale) // ...then the old answer arrives
	if ct.effective() != 0 {
		t.Fatalf("percent = %d, stale fetch undid the rollback", ct.effective())
	}
	ct.persisted()
	ct.apply(map[string]string{"percent": "0", "rolled_back_at": "now"}, stale) // still stale after persist
	ct.apply(map[string]string{"percent": "30"}, ct.seq())                      // an operator's new percent is honoured
	if ct.effective() != 30 {
		t.Fatalf("percent = %d, want 30", ct.effective())
	}
}
