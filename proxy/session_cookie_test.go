package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestSessionCookieNames(t *testing.T) {
	for name, want := range map[string]bool{"laravel_session": true, "laravel-session": true, "remember_web_x": true, "theme": false} {
		r, _ := http.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: name, Value: "v"})
		if got := isSessionCookie(name) || strings.HasPrefix(name, "remember_"); got != want {
			t.Errorf("%s: hasSessionCookie = %v, want %v", name, got, want)
		}
		if name != "remember_web_x" && want && stickyKey(r, &Canary{Sticky: "session"}) != "v" {
			t.Errorf("%s: canary does not stick to it", name)
		}
	}
}
