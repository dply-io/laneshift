package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// raw sends bytes to the proxy and returns everything it answers, and whether it closed the connection.
func raw(t *testing.T, srv *httptest.Server, request string) (string, bool) {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() { _, _ = io.WriteString(c, request) }() // the proxy may answer before reading it all
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	got, err := io.ReadAll(c)
	ne, timeout := err.(net.Error)
	return string(got), !timeout || !ne.Timeout()
}

func TestRequestsThatNeverReachALane(t *testing.T) {
	reached := 0
	php := lane("php", func(w http.ResponseWriter, r *http.Request) { reached++; _, _ = io.Copy(io.Discard, r.Body) })
	defer php.Close()
	cfg, err := ParseConfig(cfgJSON(php.URL, php.URL, ""), "")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewProxy(cfg))
	defer srv.Close()

	big := strings.Repeat("a", 100<<10)
	half := strings.Repeat("a", 40<<10) // each under the limit, together over it
	for _, tc := range []struct{ name, request, status string }{
		{"CONNECT", "CONNECT evil.example:443 HTTP/1.1\r\nHost: evil.example\r\n\r\n", "405"},
		{"big header", "GET / HTTP/1.1\r\nHost: x\r\nX-Big: " + big + "\r\nConnection: close\r\n\r\n", "431"},
		{"big query", "GET /?q=" + big + " HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n", "414"},
		{"query and headers", "GET /?q=" + half + " HTTP/1.1\r\nHost: x\r\nX-Big: " + half + "\r\nConnection: close\r\n\r\n", "431"},
	} {
		if got, _ := raw(t, srv, tc.request); !strings.HasPrefix(got, "HTTP/1.1 "+tc.status) {
			t.Errorf("%s: want %s, got %.60q", tc.name, tc.status, got)
		}
	}
	if reached != 0 {
		t.Errorf("%d of them reached PHP", reached)
	}

	// Content-Length covers the second request: a front that framed by it saw one, so only one is answered.
	smuggled := "GET /other HTTP/1.1\r\nHost: x\r\n\r\n"
	got, closed := raw(t, srv, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 40\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n"+smuggled)
	if n := strings.Count(got, "HTTP/1.1 "); n != 1 || !closed || reached != 1 {
		t.Errorf("chunked with a length: %d answers, closed %v, %d reached PHP: %.200q", n, closed, reached, got)
	}
}
