package laneshift

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSignedMatchesLaravel(t *testing.T) {
	s, err := NewSigned(testAppKey, testPrevKey)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{testAppKey, testPrevKey}
	exp := time.Unix(1893456000, 0) // 2030
	cases := []struct {
		name     string
		id       string
		params   map[string]any
		expires  bool
		relative bool
	}{
		{"plain", "7", nil, false, false},
		{"query", "7", map[string]any{"b": "two words", "a": "x&y=z", "c": "é/ü"}, false, false},
		{"temporary", "42", map[string]any{"user": "9"}, true, false},
		{"relative", "7", map[string]any{"a": "1"}, false, true},
		{"relative temporary", "7", nil, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// PHP -> Go: Laravel makes, we verify
			cmd := map[string]any{"op": "signed_make", "keys": keys, "id": c.id, "params": c.params, "absolute": !c.relative}
			var want time.Time
			if c.expires {
				cmd["expires"] = exp.Unix()
				want = exp
			}
			u := php3(t, cmd)["url"].(string)
			full := u
			if c.relative {
				full = "http://shop.test" + u
			}
			var err error
			if c.relative {
				err = s.VerifyRelative(full, nil)
			} else {
				err = s.Verify(full, nil)
			}
			if err != nil {
				t.Fatalf("Go refused Laravel's URL %s: %v", u, err)
			}
			// Go -> PHP: byte-identical URL, and Laravel accepts ours
			var mine string
			base := "http://shop.test/dl/" + c.id
			if c.relative {
				mine = s.MakeRelative("/dl/"+c.id+queryOf(c.params), want)
			} else {
				mine = s.Make(base+queryOf(c.params), want)
			}
			if mine != u {
				t.Fatalf("URL differs\n go:  %s\n php: %s", mine, u)
			}
			chk := map[string]any{"op": "signed_check", "keys": keys, "url": mine, "relative": c.relative}
			if c.relative {
				chk["url"] = "http://shop.test" + mine
			}
			if r := php3(t, chk); r["valid"] != true {
				t.Fatalf("Laravel refused our URL %s: %v", mine, r)
			}
		})
	}
}

func queryOf(p map[string]any) string {
	// a stable hand-written query: Make takes the URL as given and sorts it
	if p == nil {
		return ""
	}
	q := "?"
	for _, k := range []string{"c", "a", "b", "user"} {
		if v, ok := p[k]; ok {
			if q != "?" {
				q += "&"
			}
			q += k + "=" + phpRawURLEncode(v.(string))
		}
	}
	return q
}

func TestSignedRejectsAndExpiry(t *testing.T) {
	s, _ := NewSigned(testAppKey, testPrevKey)
	now := time.Unix(1_800_000_000, 0)
	s.Now = func() time.Time { return now }
	u := s.Make("http://shop.test/dl/1?a=1", now.Add(time.Hour))

	for name, c := range map[string]struct {
		url  string
		want error
	}{
		"fine":         {u, nil},
		"tampered":     {flipLast(u), SignedInvalid},
		"extra param":  {u + "&x=1", SignedInvalid},
		"other host":   {"http://evil.test" + u[len("http://shop.test"):], SignedInvalid},
		"no signature": {"http://shop.test/dl/1?a=1", SignedInvalid},
		"trailing /":   {u[:len("http://shop.test/dl/1")] + "/" + u[len("http://shop.test/dl/1"):], nil},
	} {
		if err := s.Verify(c.url, nil); err != c.want {
			t.Errorf("%s: got %v want %v", name, err, c.want)
		}
	}
	now = now.Add(2 * time.Hour)
	if err := s.Verify(u, nil); err != SignedExpired {
		t.Fatalf("want expired, got %v", err)
	}
	// Laravel agrees it's expired but correctly signed
	r := php3(t, map[string]any{"op": "signed_check", "keys": []string{testAppKey}, "url": u, "now": now.Unix()})
	if r["valid"] != false || r["correct"] != true {
		t.Fatalf("laravel: %v", r)
	}
	// previous key signs fine, but a stranger's key does not
	old, _ := NewSigned(testPrevKey)
	if err := s.Verify(old.Make("http://shop.test/dl/1", time.Time{}), nil); err != nil {
		t.Fatalf("previous key: %v", err)
	}
	stranger, _ := NewSigned("base64:" + "c3RyYW5nZXItc3RyYW5nZXItc3RyYW5nZXItMTIzNDU=")
	if err := s.Verify(stranger.Make("http://shop.test/dl/1", time.Time{}), nil); err != SignedInvalid {
		t.Fatalf("stranger: %v", err)
	}
}

func TestSignedIgnoreParams(t *testing.T) {
	s, _ := NewSigned(testAppKey)
	u := s.Make("http://shop.test/dl/1?a=1", time.Time{})
	withTrack := u + "&utm=1"
	if s.Verify(withTrack, nil) != SignedInvalid {
		t.Fatal("unsigned param must invalidate")
	}
	if err := s.Verify(withTrack, []string{"utm"}); err != nil {
		t.Fatal(err)
	}
	r := php3(t, map[string]any{"op": "signed_check", "keys": []string{testAppKey}, "url": withTrack, "ignore": []string{"utm"}})
	if r["valid"] != true {
		t.Fatalf("laravel: %v", r)
	}
}

func TestSignedMiddleware(t *testing.T) {
	s, _ := NewSigned(testAppKey)
	h := s.Middleware()(okHandler)
	u := s.Make("http://shop.test/dl/1", time.Time{})
	req := httptest.NewRequest("GET", u, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("signed: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "http://shop.test/dl/1", nil))
	if rec.Code != 403 {
		t.Fatalf("unsigned: %d", rec.Code)
	}
	// behind the proxy: https via X-Forwarded-*
	su := s.Make("https://shop.test/dl/1?a=1", time.Time{})
	req = httptest.NewRequest("GET", "http://127.0.0.1:7002"+su[len("https://shop.test"):], nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "shop.test")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("forwarded: %d", rec.Code)
	}
}

func flipLast(u string) string {
	if u[len(u)-1] == 'a' {
		return u[:len(u)-1] + "b"
	}
	return u[:len(u)-1] + "a"
}

// A forwarded host carrying a path or query would move it inside the signed string: Laravel refuses such a host.
func TestRequestURLIgnoresAHostLaravelRefuses(t *testing.T) {
	for _, c := range []struct {
		host string
		ok   bool
	}{{"cdn.example:8443", true}, {"[::1]:8080", true}, {"a.test/private/f?x=", false}, {"a.test?x=", false}, {"a.test#x", false}, {"a b", false}, {"user@a.test", false}} {
		r := httptest.NewRequest("GET", "http://shop.test/dl?signature=x", nil)
		r.Header.Set("X-Forwarded-Host", c.host)
		want := "http://shop.test/dl?signature=x"
		if c.ok {
			want = "http://" + c.host + "/dl?signature=x"
		}
		if got := RequestURL(r); got != want {
			t.Errorf("%q: got %s, want %s", c.host, got, want)
		}
		t.Run("laravel "+c.host, func(t *testing.T) {
			code := `require getenv("V")."/autoload.php"; Illuminate\Http\Request::setTrustedProxies(["127.0.0.1"], Illuminate\Http\Request::HEADER_X_FORWARDED_HOST);
$r = Illuminate\Http\Request::create("http://shop.test/", server: ["REMOTE_ADDR" => "127.0.0.1", "HTTP_X_FORWARDED_HOST" => getenv("H")]);
try { $r->getHost(); echo "ok"; } catch (Throwable $e) { echo "refused"; }`
			cmd := exec.Command("php", "-r", code)
			cmd.Env = append(os.Environ(), "V="+laravelVendor(t), "H="+c.host)
			out, err := cmd.Output()
			if err != nil || (string(out) == "ok") != c.ok {
				t.Errorf("Laravel says %q (%v), this test expects ok=%v", out, err, c.ok)
			}
		})
	}
}
