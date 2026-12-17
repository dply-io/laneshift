package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestReadOnlySessionLanes(t *testing.T) {
	var healthHost string
	lane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__laneshift/health" {
			healthHost = r.Host
			io.WriteString(w, `{"ok":true}`)
			return
		}
		for _, c := range []string{"my_session=x; path=/", "XSRF-TOKEN=y; path=/", "theme=dark"} {
			w.Header().Add("Set-Cookie", c)
		}
	}))
	defer lane.Close()

	cfg, err := ParseConfig(fmt.Appendf(nil, `{"lanes":{"marked":{"url":%q,"read_only_session":true},"writer":{"url":%[1]q}},
		"routes":[{"path":"/marked","lane":"marked"},{"path":"/writer","lane":"writer"}],
		"session":{"cookie":"my_session"},"app":{"url":"https://shop.example.com"}}`, lane.URL), lane.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(NewProxy(cfg))
	defer proxy.Close()

	cookies := func(path string) []string {
		res, err := http.Get(proxy.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header.Values("Set-Cookie")
	}
	if got := cookies("/marked"); !slices.Equal(got, []string{"theme=dark"}) {
		t.Errorf("marked lane: Set-Cookie = %q, want only theme", got)
	}
	if got := cookies("/writer"); len(got) != 3 {
		t.Errorf("unmarked lane: Set-Cookie = %q, want all three", got)
	}

	res, err := http.Get(proxy.URL + "/__laneshift/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if healthHost != "shop.example.com" {
		t.Errorf("health check Host = %q, want the app url's host", healthHost)
	}
}

func TestReadOnlySessionNeedsACookieName(t *testing.T) {
	_, err := ParseConfig([]byte(`{"lanes":{"go":{"url":"http://127.0.0.1:1","read_only_session":true}}}`), "http://127.0.0.1:2")
	if err == nil {
		t.Fatal("want an error: without session.cookie the proxy would not know which cookie to drop")
	}
}
