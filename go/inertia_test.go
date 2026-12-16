package laneshift

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

const fxOrigin = "http://localhost"

// ---- fixture spec DSL (ARCHITECTURE.md section 29) ----

func fxPairs(t *testing.T, raw json.RawMessage) (keys []string, vals []json.RawMessage) {
	t.Helper()
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.(string))
		vals = append(vals, v)
	}
	return
}

func fxPlain(t *testing.T, raw json.RawMessage) any {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func specProps(t *testing.T, raw json.RawMessage, calls *int) *InertiaProps {
	ks, vs := fxPairs(t, raw)
	p := NewInertiaProps()
	for i, k := range ks {
		p.Set(k, specProp(t, vs[i], calls))
	}
	return p
}

func fxStrs(v any) []string {
	var out []string
	for _, e := range v.([]any) {
		out = append(out, e.(string))
	}
	return out
}

func specProp(t *testing.T, raw json.RawMessage, calls *int) any {
	v := fxPlain(t, raw)
	m, ok := v.(map[string]any)
	if !ok || m["$"] == nil {
		return v
	}
	val := m["value"]
	fn := func() any { *calls++; return val }
	var p *InertiaProp
	switch m["$"] {
	case "lazy":
		p = InertiaLazy(fn)
	case "optional":
		p = InertiaOptional(fn)
	case "defer":
		g, _ := m["group"].(string)
		p = InertiaDefer(fn, g)
	case "always":
		p = InertiaAlways(val)
	case "once":
		p = InertiaOnce(fn)
		if as, ok := m["as"].(string); ok {
			p.As(as)
		}
	case "merge":
		p = InertiaMerge(val)
		if m["deep"] == true {
			p.DeepMerge()
		}
		if pr, ok := m["prepend"]; ok && pr != false && pr != nil {
			p.Prepend()
		}
		for _, a := range func() []any { l, _ := m["append"].([]any); return l }() {
			if s, ok := a.(string); ok {
				p.Append(s)
			} else {
				l := a.([]any)
				p.Append(l[0].(string), l[1].(string))
			}
		}
		if l, ok := m["prepend_paths"]; ok {
			p.Prepend(fxStrs(l)...)
		}
		if mo, ok := m["match_on"]; ok {
			p.MatchOn(fxStrs(mo)...)
		}
		if l, ok := m["prepend"].([]any); ok {
			p.Prepend(fxStrs(l)...)
		}
	case "scroll":
		sc := m["scroll"].(map[string]any)
		p = InertiaScroll(fn, func(any) InertiaScrollMeta {
			return InertiaScrollMeta{PageName: sc["page"].(string), Previous: sc["prev"], Next: sc["next"], Current: sc["current"]}
		})
		if w, ok := m["wrapper"].(string); ok {
			p.Wrapper(w)
		}
		if g, ok := m["defer"].(string); ok {
			p.Deferred(g)
		}
	case "live":
		p = InertiaLazy(fn)
	case "rescue":
		p = InertiaDeferRescue(func() (any, error) {
			if m["throws"] == true {
				return nil, errors.New("boom")
			}
			return val, nil
		}, "")
	case "object":
		_, pv := fxPairs(t, raw)
		ks, vs := fxPairs(t, raw)
		var inner json.RawMessage
		for i, k := range ks {
			if k == "props" {
				inner = pv[i]
				_ = vs
			}
		}
		p = InertiaObject(specProps(t, inner, calls))
	default:
		t.Fatalf("unknown spec kind %v", m["$"])
	}
	if _, ok := m["merge"]; ok && m["$"] != "merge" {
		p.Merge()
	}
	live, _ := m["live"].([]any)
	for _, e := range live {
		l := e.(map[string]any)
		name := l["channel"].(string)
		ch := InertiaPublicChannel(name)
		switch l["type"] {
		case "private":
			ch = InertiaPrivateChannel(name)
		case "presence":
			ch = InertiaPresenceChannel(name)
		case "encrypted-private":
			ch = InertiaEncryptedPrivateChannel(name)
		}
		p.Live(ch, fxStrs(l["on"])...)
		if n, ok := l["throttle"].(json.Number); ok {
			ms, _ := n.Int64()
			p.Throttle(int(ms))
		}
	}
	return p
}

type fixture struct {
	Name           string          `json:"name"`
	Component      string          `json:"component"`
	Version        string          `json:"version"`
	Shared         json.RawMessage `json:"shared"`
	Props          json.RawMessage `json:"props"`
	EncryptHistory bool            `json:"encrypt_history"`
	Config         struct {
		PreserveBigIntegers bool `json:"preserve_big_integers"`
		StorePreviousURL    bool `json:"store_previous_url"`
	} `json:"config"`
	SSR *struct {
		Status int             `json:"status"`
		Reply  json.RawMessage `json:"reply"`
		URL    string          `json:"url"`
		Sent   string          `json:"sent"`
	} `json:"ssr"`
	Previous json.RawMessage `json:"previous"` // absent unless the previous-url store is on
	Respond  *struct {
		Redirect string `json:"redirect"`
		Location string `json:"location"`
		Empty    bool   `json:"empty"`
	} `json:"respond"`
	Request struct {
		Method  string            `json:"method"`
		URI     string            `json:"uri"`
		Headers map[string]string `json:"headers"`
		Session *struct {
			Errors       map[string]map[string][]string `json:"errors"`
			Old          map[string]any                 `json:"old"`
			Flash        map[string]any                 `json:"flash"`
			ClearHistory bool                           `json:"clear_history"`
		} `json:"session"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"response"`
}

var pageScript = regexp.MustCompile(`(?s)<script data-page="app" type="application/json">(.*?)</script>`)

func dropOrigin(s string) string { return strings.ReplaceAll(s, fxOrigin, "") }

func fxParse(t *testing.T, s string) any {
	t.Helper()
	var v any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("bad json %q: %v", s, err)
	}
	return v
}

func TestInertiaFixtures(t *testing.T) {
	files, _ := filepath.Glob("../tests/Fixtures/inertia/*.json")
	if len(files) < 28 {
		t.Fatalf("expected 28 fixtures, found %d", len(files))
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var fx fixture
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber() // big integers in the session must stay exact
		if err := dec.Decode(&fx); err != nil {
			t.Fatal(err)
		}
		t.Run(fx.Name, func(t *testing.T) {
			var calls int
			cfg := InertiaConfig{Version: fx.Version, EncryptHistory: fx.EncryptHistory}
			if len(fx.Shared) > 0 {
				sh := specProps(t, fx.Shared, &calls)
				cfg.Share = func(*InertiaRequest, *Session) *InertiaProps { return sh }
			}
			cfg.PreserveBigIntegers, cfg.StorePreviousURL = fx.Config.PreserveBigIntegers, fx.Config.StorePreviousURL
			cfg.PublicDir = t.TempDir()
			if s := fx.SSR; s != nil {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					sent, _ := io.ReadAll(r.Body)
					if !strings.HasSuffix(s.URL, r.URL.Path) || !reflect.DeepEqual(fxParse(t, string(sent)), fxParse(t, s.Sent)) {
						t.Errorf("ssr got %s %s, want %s %s", r.URL.Path, sent, s.URL, s.Sent)
					}
					if s.Status != 0 {
						w.WriteHeader(s.Status)
					}
					_, _ = w.Write(s.Reply)
				}))
				defer srv.Close()
				cfg.SSRURL = srv.URL
			}
			i := NewInertia(cfg)
			req := NewInertiaRequestParts(fx.Request.Method, fx.Request.URI, fx.Request.Headers)
			req.Origin = fxOrigin
			req.RouteName = "fx"
			if s := fx.Request.Session; s != nil {
				req.WithSession(&SessionState{Errors: s.Errors, Old: s.Old, Flash: s.Flash, ClearHistory: s.ClearHistory})
			}
			var resp *InertiaResponse
			switch r := fx.Respond; {
			case r != nil && r.Redirect != "":
				resp = i.Redirect(req, r.Redirect)
			case r != nil && r.Location != "":
				resp = i.Location(r.Location, req)
			case r != nil:
				resp = &InertiaResponse{Status: 200, Headers: map[string][]string{}}
			default:
				resp = i.Render(req, fx.Component, specProps(t, fx.Props, &calls))
			}
			resp = i.Finish(req, resp)

			if len(fx.Previous) > 0 {
				var p *struct{ URL, Route string }
				if err := json.Unmarshal(fx.Previous, &p); err != nil {
					t.Fatal(err)
				}
				var url, route string
				if p != nil {
					url, route = p.URL, p.Route
				}
				if resp.PreviousURL != url || resp.PreviousRoute != route {
					t.Errorf("previous %q %q, want %q %q", resp.PreviousURL, resp.PreviousRoute, url, route)
				}
			}

			want := fx.Response
			if resp.Status != want.Status {
				t.Fatalf("status %d, want %d", resp.Status, want.Status)
			}
			for _, h := range []string{"content-type", "x-inertia", "vary", "x-inertia-location", "x-inertia-version", "x-inertia-redirect", "location"} {
				if got, w := dropOrigin(resp.Headers.Get(h)), dropOrigin(want.Headers[h]); got != w {
					t.Errorf("header %s = %q, want %q", h, got, w)
				}
			}
			switch {
			case strings.HasPrefix(want.Headers["content-type"], "application/json"):
				if g, w := fxParse(t, resp.Body), fxParse(t, want.Body); !reflect.DeepEqual(g, w) {
					t.Errorf("json body\n got %s\nwant %s", resp.Body, want.Body)
				}
			case strings.Contains(want.Body, "data-server-rendered"):
				if resp.Body != want.Body {
					t.Errorf("server-rendered html\n got %q\nwant %q", resp.Body, want.Body)
				}
			case pageScript.MatchString(want.Body):
				gm := pageScript.FindStringSubmatch(resp.Body)
				if gm == nil {
					t.Fatalf("no page script in %q", resp.Body)
				}
				wm := pageScript.FindStringSubmatch(want.Body)
				if g, w := fxParse(t, gm[1]), fxParse(t, wm[1]); !reflect.DeepEqual(g, w) {
					t.Errorf("page json\n got %s\nwant %s", gm[1], wm[1])
				}
				if g, w := pageScript.ReplaceAllString(resp.Body, "PAGE"), pageScript.ReplaceAllString(want.Body, "PAGE"); g != w {
					t.Errorf("shell\n got %q\nwant %q", g, w)
				}
				if strings.ContainsAny(gm[1], "<>") {
					t.Errorf("html page json must hex-escape tags: %s", gm[1])
				}
			default:
				if g, w := dropOrigin(resp.Body), dropOrigin(want.Body); g != w {
					t.Errorf("body\n got %q\nwant %q", g, w)
				}
			}
		})
	}
}

// ---- unit tests ----

func TestInertiaXXH128MatchesPHP(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php not installed")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"resources/js/app.js":{"file":"assets/app-4ed993c7.js","src":"resources/js/app.js","é":1}}` + "\n")
	mf := filepath.Join(dir, "build", "manifest.json")
	_ = os.WriteFile(mf, body, 0o644)
	out, err := exec.Command("php", "-r", `echo hash_file('xxh128', $argv[1]);`, mf).Output()
	if err != nil {
		t.Fatal(err)
	}
	i := NewInertia(InertiaConfig{PublicDir: dir})
	if got := i.Version(nil); got != string(out) || len(got) != 32 {
		t.Fatalf("version %q, php %q", got, out)
	}
	if got := NewInertia(InertiaConfig{PublicDir: dir, VersionAlgo: VersionMD5}).Version(nil); len(got) != 32 || got == string(out) {
		t.Fatalf("md5 version %q", got)
	}
	if NewInertia(InertiaConfig{PublicDir: t.TempDir()}).Version(nil) != "" {
		t.Fatal("no manifest should give empty version")
	}
}

func TestInertiaLazyNotCalledWhenExcluded(t *testing.T) {
	var lazy, opt, dfr int
	props := NewInertiaProps().
		Set("keep", 1).
		Set("lazy", InertiaLazy(func() any { lazy++; return 1 })).
		Set("opt", InertiaOptional(func() any { opt++; return 1 })).
		Set("dfr", InertiaDefer(func() any { dfr++; return 1 }, ""))
	i := NewInertia(InertiaConfig{Version: "v"})
	req := NewInertiaRequestParts("GET", "/x", map[string]string{"X-Inertia": "true", "X-Inertia-Version": "v",
		"X-Inertia-Partial-Component": "C", "X-Inertia-Partial-Data": "keep"})
	i.Render(req, "C", props)
	if lazy+opt+dfr != 0 {
		t.Fatalf("closures called: lazy=%d opt=%d defer=%d", lazy, opt, dfr)
	}
	// first load: lazy runs, optional and defer do not
	i.Render(NewInertiaRequestParts("GET", "/x", nil), "C", props)
	if lazy != 1 || opt != 0 || dfr != 0 {
		t.Fatalf("first load: lazy=%d opt=%d defer=%d", lazy, opt, dfr)
	}
}

func TestInertiaAttributeMode(t *testing.T) {
	i := NewInertia(InertiaConfig{Version: "v", PageMode: PageAttribute})
	resp := i.Render(NewInertiaRequestParts("GET", "/a?x=1", nil), "Home", NewInertiaProps().Set("name", `O'Brien "<b>"&`))
	m := regexp.MustCompile(`(?s)<div id="app" data-page="(.*?)"></div>`).FindStringSubmatch(resp.Body)
	if m == nil {
		t.Fatalf("no attribute div: %s", resp.Body)
	}
	if strings.ContainsAny(m[1], `<>"'`) {
		t.Fatalf("attribute not escaped: %s", m[1])
	}
	un := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#039;", "'", "&amp;", "&").Replace(m[1])
	pg := fxParse(t, un).(map[string]any)
	if pg["component"] != "Home" || pg["url"] != "/a?x=1" || pg["props"].(map[string]any)["name"] != `O'Brien "<b>"&` {
		t.Fatalf("page %v", pg)
	}
	if strings.Contains(resp.Body, "<script") {
		t.Fatal("attribute mode must not emit a script")
	}
}

func TestInertiaJSONEncoding(t *testing.T) {
	got := EncodePHPJSON(map[string]any{"a": "x/y<\u00e9\U0001F600\n\x01"}, true)
	if want := `{"a":"x\/y\u003C\u00e9\ud83d\ude00\n\u0001"}`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
	got = EncodePHPJSON([]any{1.0, 1.5, 1e25, 1.5e-7, int64(3)}, false)
	if want := `[1,1.5,1.0e+25,1.5e-7,3]`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

// ---- session ----

func testSessionManager(rdb redis.Cmdable) *SessionManager {
	return &SessionManager{Cfg: SessionConfig{Driver: "redis"}, Redis: rdb, Prefix: "laneshift-cache-"}
}

func TestInertiaSessionFlashPayload(t *testing.T) {
	// pure round trip: write flash into a payload, then read and age it back
	payload := &Array{}
	payload.Set("_token", "tok")
	if err := applyFlash(payload, SessionFlash{
		Errors: ErrorBags{"default": {"name": {"The name field is required."}}},
		Old:    map[string]any{"name": ""},
		Flash:  map[string]any{"toast": map[string]any{"type": "ok", "n": int64(2)}},
	}, false); err != nil {
		t.Fatal(err)
	}
	b, err := encodeSession(payload, false, true)
	if err != nil {
		t.Fatal(err)
	}
	m := testSessionManager(nil)
	inner, double := unwrapPayload(b)
	if !double {
		t.Fatal("double serialization not detected")
	}
	a, isJSON, err := m.parseSession(inner)
	if err != nil || isJSON {
		t.Fatal(err, isJSON)
	}
	st, changed := stateFromArray(a)
	if !changed || st.Errors["default"]["name"][0] != "The name field is required." || st.Old["name"] != "" ||
		st.Flash["toast"].(map[string]any)["type"] != "ok" {
		t.Fatalf("state %+v", st)
	}
	// aged: flashed keys gone, lists emptied
	if _, ok := a.Get("errors"); ok {
		t.Fatal("errors should be aged out")
	}
	if _, ok := dotGet(a, "inertia.flash_data"); ok {
		t.Fatal("flash_data should be aged out")
	}
	if _, ok := a.Get("_token"); !ok {
		t.Fatal("token lost")
	}
}

func TestInertiaViewErrorBagPHPCanRead(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php not installed")
	}
	autoload, _ := filepath.Abs("../demo/vendor/autoload.php")
	if _, err := os.Stat(autoload); err != nil {
		t.Skip("demo/vendor not installed")
	}
	a := &Array{}
	if err := applyFlash(a, SessionFlash{
		Errors: ErrorBags{"default": {"name": {"Required."}}, "other": {"x": {"y"}}},
		Old:    map[string]any{"name": "Ann"}, Flash: map[string]any{"toast": "hi"},
	}, false); err != nil {
		t.Fatal(err)
	}
	b, err := encodeSession(a, false, true)
	if err != nil {
		t.Fatal(err)
	}
	// aged round trip must also keep re-mangling right: read, re-encode, give PHP the result
	inner, _ := unwrapPayload(b)
	back, _, _ := testSessionManager(nil).parseSession(inner)
	b2, err := encodeSession(back, false, true)
	if err != nil {
		t.Fatal(err)
	}
	script := `require $argv[1]; $s = unserialize(unserialize(file_get_contents('php://stdin')));
$e = $s['errors'];
if (!($e instanceof Illuminate\Support\ViewErrorBag)) { fwrite(STDERR, "not a ViewErrorBag"); exit(1); }
echo $e->getBag('default')->first('name'), '|', $e->getBag('other')->first('x'), '|', $s['_old_input']['name'], '|', $s['inertia']['flash_data']['toast'], '|', implode(',', $s['_flash']['old']);`
	for name, payload := range map[string][]byte{"written": b, "rewritten": b2} {
		cmd := exec.Command("php", "-r", script, autoload)
		cmd.Stdin = bytes.NewReader(payload)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: php: %v\n%s", name, err, out)
		}
		if string(out) != "Required.|y|Ann|hi|errors,_old_input,inertia.flash_data" {
			t.Fatalf("%s: php read %q", name, out)
		}
	}
}

func TestInertiaSessionRedisRoundTrip(t *testing.T) {
	ctx := context.Background()
	rdb := testRDB // the package TestMain redis-server
	if url := os.Getenv("REDIS_URL"); url != "" {
		opt, err := redis.ParseURL(url)
		if err != nil {
			t.Skip("bad REDIS_URL: ", err)
		}
		rdb = redis.NewClient(opt)
	}
	if rdb == nil {
		t.Skip("no redis (set REDIS_URL or install redis-server)")
	}
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skip("no redis reachable (set REDIS_URL or run redis-server): ", err)
	}
	m := testSessionManager(rdb)
	id := "inertia-test-session"
	seed := &Array{}
	seed.Set("_token", "tok")
	b, _ := encodeSession(seed, false, true)
	if err := rdb.Set(ctx, m.Prefix+id, b, 0).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, m.Prefix+id) })

	if err := WriteFlash(ctx, m, id, SessionFlash{Errors: ErrorBags{"default": {"a": {"b"}}}, Flash: map[string]any{"k": "v"}}); err != nil {
		t.Fatal(err)
	}
	st, err := ReadSessionStateByID(ctx, m, id)
	if err != nil || st.Errors["default"]["a"][0] != "b" || st.Flash["k"] != "v" {
		t.Fatalf("read %+v %v", st, err)
	}
	// second request: aged out
	st2, _ := ReadSessionStateByID(ctx, m, id)
	if len(st2.Errors) != 0 || len(st2.Flash) != 0 {
		t.Fatalf("not aged: %+v", st2)
	}
	// reflash through Commit
	resp := &InertiaResponse{Reflash: true, Headers: map[string][]string{}}
	if err := st.Commit(ctx, m, resp); err != nil {
		t.Fatal(err)
	}
	st3, _ := ReadSessionStateByID(ctx, m, id)
	if st3.Flash["k"] != "v" {
		t.Fatalf("reflash lost: %+v", st3)
	}
	// the previous-url store
	if err := st3.Commit(ctx, m, &InertiaResponse{PreviousURL: "http://localhost/u?a=1", Headers: map[string][]string{}}); err != nil {
		t.Fatal(err)
	}
	a, _, _, err := m.loadAny(ctx, nil, id)
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := dotGet(a, "_previous.url"); u != "http://localhost/u?a=1" {
		t.Fatalf("previous url %v", u)
	}
	_ = httptest.NewRecorder
}

func TestInertiaRawMessageCannotBreakOutOfTheScript(t *testing.T) {
	got := EncodePHPJSON(map[string]any{"a": json.RawMessage(`{"x":"</script><b>"}`), "bad": json.RawMessage(`{nope`)}, true)
	if strings.Contains(got, "<") || strings.Contains(got, ">") || !strings.Contains(got, `"bad":null`) {
		t.Fatalf("unsafe: %s", got)
	}
}

func TestInertiaSSRFailureDoesNotLogTheBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "secret-prop-value", http.StatusInternalServerError)
	}))
	defer srv.Close()
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	i := &Inertia{Config: InertiaConfig{SSRURL: srv.URL, SSRTimeout: time.Second}}
	if _, _, ok := i.ssr(&InertiaRequest{}, map[string]any{}); ok {
		t.Fatal("a 500 must fall back to client rendering")
	}
	if !strings.Contains(out.String(), "HTTP 500") || strings.Contains(out.String(), "secret-prop-value") {
		t.Fatalf("log: %q", out.String())
	}
}
