package main

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestShadowBaselineBetweenAnyTwoLanes(t *testing.T) {
	c, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://r"},"go":{"url":"http://g"}},"routes":[
		{"path":"/a","lane":"rust","shadow":true,"canary":{"percent":5,"lane":"go"}},
		{"path":"/b","lane":"go","shadow":true},
		{"path":"/c","lane":"rust","shadow":true,"canary":{"percent":5,"lane":"php"}}]}`), "http://p")
	if err != nil {
		t.Fatal(err)
	}
	a, b, rev := c.Routes[0], c.Routes[1], c.Routes[2]
	for i, tc := range []struct {
		rt     Route
		canary bool
		want   string
	}{{a, true, "rust"}, {a, false, ""}, {b, false, "php"}, {rev, true, "rust"}, {rev, false, "php"}} {
		if got := shadowBaseline(c, tc.rt, tc.canary); got != tc.want {
			t.Errorf("case %d: baseline %q, want %q", i, got, tc.want)
		}
	}
}

func TestFailoverToNonPHPLane(t *testing.T) {
	up := func(name string, code int) *httptest.Server {
		s := answer(name, code)
		t.Cleanup(s.Close)
		return s
	}
	php, rust, golang := up("php", 200), up("rust", 500), up("go", 200)
	srv, _ := newProxyServer(t, "", map[string]string{"php": php.URL, "rust": rust.URL, "go": golang.URL},
		`,"fallback_lane":"rust","fallback_failover":"go"`, nil)
	resp, body := get(t, srv.URL+"/x")
	if got := fmt.Sprint(resp.StatusCode, " ", body, " ", resp.Header.Get("X-Laneshift-Failover")); got != "200 go GET rust" {
		t.Errorf("failover: %s", got)
	}
}
