package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Queries Go would normalise. Laravel's URL generator leaves `;` and `%` literal, so a signed URL can hold them.
var rawQueries = []string{
	"name=my%20report.txt",
	"name=a;%20b&signature=abc",
	"name=50%%20off&signature=abc", // Laravel's spelling of "50% off"
	"q=%zz&a=1+2&b=%20",
	"z=1&a=%2f%2F&&empty&=v",
	"q=caf\xc3\xa9|{}",
	"", // bare "?"
	strings.Repeat("a=%20&", 10001) + "a=%20", // over Go's parameter limit
}

// send writes the request target on the wire as given (http.Client would tidy it) and reads
// until the proxy closes the connection, so the handler has returned.
func send(t *testing.T, addr, target, headers string) int {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n%s\r\n", target, headers)
	raw, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(raw)), nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestQueryReachesLanesByteForByte(t *testing.T) {
	uris := make(chan string, 4)
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { uris <- r.RequestURI }))
	defer lane.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer bad.Close()

	lanes := map[string]string{"php": lane.URL, "rust": lane.URL, "bad": bad.URL}
	srv, p := newProxyServer(t, `{"method":"GET","path":"/lane","lane":"rust"},{"method":"GET","path":"/shadow","lane":"rust","shadow":true}`,
		lanes, `,"shadow":{"sample":1,"report":"`+t.TempDir()+`/shadow.jsonl"}`, nil)
	failover, _ := newProxyServer(t, "", lanes, `,"fallback_lane":"bad","fallback_failover":"php"`, nil)

	for name, c := range map[string]struct {
		addr, path, headers string
		hits                int
	}{
		"route":     {srv.Listener.Addr().String(), "/lane", "", 1},
		"php":       {srv.Listener.Addr().String(), "/other", "", 1},
		"shadow":    {srv.Listener.Addr().String(), "/shadow", "", 2},
		"failover":  {failover.Listener.Addr().String(), "/other", "", 1},
		"websocket": {srv.Listener.Addr().String(), "/lane", "Upgrade: websocket\r\n", 1},
	} {
		for _, q := range rawQueries {
			headers := c.headers
			if headers != "" {
				headers += "Connection: Upgrade\r\n"
			}
			want := c.path + "?" + q
			status := send(t, c.addr, want, headers)
			p.wg.Wait()
			if len(uris) != c.hits {
				t.Fatalf("%s %.40q: %d lane hits (status %d), want %d", name, q, len(uris), status, c.hits)
			}
			for len(uris) > 0 {
				if got := <-uris; got != want {
					t.Errorf("%s: lane got %.80q, want %.80q", name, got, want)
				}
			}
		}
	}
}

// A lane that checks signatures the way Laravel does: over the raw QUERY_STRING.
func TestSignedQueryThroughProxy(t *testing.T) {
	sign := func(s string) string {
		m := hmac.New(sha256.New, []byte("k"))
		m.Write([]byte(s))
		return hex.EncodeToString(m.Sum(nil))
	}
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, sig, _ := strings.Cut(r.URL.RawQuery, "&signature=")
		if sig != sign(r.URL.Path+"?"+q) {
			w.WriteHeader(403)
		}
	}))
	defer lane.Close()
	srv, _ := newProxyServer(t, "", map[string]string{"php": lane.URL}, "", nil)
	q := "name=a;%20b"
	signed := "/dl?" + q + "&signature=" + sign("/dl?"+q)
	for target, want := range map[string]int{signed: 200, strings.Replace(signed, "%20", "+", 1): 403} {
		if got := send(t, srv.Listener.Addr().String(), target, ""); got != want {
			t.Errorf("%s: status %d, want %d", target, got, want)
		}
	}
}

// Lanes see the raw query, so two spellings a lane can tell apart must not share a cache entry.
func TestCacheKeyUsesRawQuery(t *testing.T) {
	key := func(q string) string {
		r := httptest.NewRequest("GET", "/p", nil)
		r.URL.RawQuery = q
		return cacheKey("", "go", r, nil)
	}
	for _, p := range [][2]string{
		{"a=%20", "a=+"},
		{"a=1", "a=1&b=;x"},
		{"a=%zz", ""},
		{"a=1&%61=2", "%61=2&a=1"}, // same name, order decides which value wins
		{"a", "a="},
	} {
		if key(p[0]) == key(p[1]) {
			t.Errorf("%q and %q share a key", p[0], p[1])
		}
	}
	if key("b=2&a=1") != key("a=1&b=2") {
		t.Error("parameter order must not matter (documented: sorted query)")
	}
}
