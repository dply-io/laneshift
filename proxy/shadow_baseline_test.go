package main

import "testing"

func TestShadowBaseline(t *testing.T) {
	c, err := ParseConfig([]byte(`{"lanes":{"rust":{"url":"http://r"},"go":{"url":"http://g"}},"routes":[
		{"path":"/a","lane":"php","shadow":true,"canary":{"percent":5,"lane":"go"}},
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
	}{{a, true, "php"}, {a, false, "php"}, {b, false, "php"}, {rev, true, "rust"}, {rev, false, "php"}} {
		if got := shadowBaseline(c, tc.rt, tc.canary); got != tc.want {
			t.Errorf("case %d: baseline %q, want %q", i, got, tc.want)
		}
	}
}
