package main

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"
)

//go:embed console.html
var consoleHTML []byte

const consolePrefix = "/__laneshift/"

func isConsolePath(path string) bool {
	switch path {
	case consolePrefix + "console", consolePrefix + "stats", consolePrefix + "stream", consolePrefix + "fallback":
		return true
	}
	return false
}

func isLoopback(r *http.Request) bool {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// isLocalRequest: a loopback peer that asked for a loopback Host, with no forwarding headers. A local TLS
// terminator or reverse proxy makes every visitor look like loopback (they add those headers), and a DNS-rebinding
// page reaches loopback under its own Host name.
func isLocalRequest(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return isLoopback(r) && (strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback())
}

func bearer(r *http.Request) string {
	a := r.Header.Get("Authorization")
	if len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return ""
}

// consoleAllowed implements §23 access. Without a token nobody gets in, unless `local` (--console-local, which
// laneshift:dev sets) lets local requests in: a plain `proxy_pass` also looks local. With
// `console.token` set the token is required from everyone (a local TLS terminator or reverse
// proxy makes every visitor look like loopback, so loopback alone must not bypass it). The HTML
// shell, which holds no data, also accepts ?token= so a browser can open it; the page then moves
// the token into sessionStorage and sends it as a bearer header.
func consoleAllowed(cfgToken string, local bool, r *http.Request) bool {
	if cfgToken == "" {
		return local && isLocalRequest(r)
	}
	ok := func(got string) bool {
		return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(cfgToken)) == 1
	}
	if ok(bearer(r)) {
		return true
	}
	return r.URL.Path == consolePrefix+"console" && ok(r.URL.Query().Get("token"))
}

func (p *Proxy) serveConsole(cfg *Config, w http.ResponseWriter, r *http.Request) {
	token := cfg.ConsoleToken
	if p.ConsoleToken != "" {
		token = p.ConsoleToken
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !consoleAllowed(token, p.ConsoleLocal, r) {
		if token != "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="laneshift console"`)
			http.Error(w, "laneshift console: a bearer token is required", http.StatusUnauthorized)
			return
		}
		http.Error(w, "laneshift console: closed without a token (set console.token, or start the proxy with --console-local for local use)", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case consolePrefix + "console":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(consoleHTML)
	case consolePrefix + "stats":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p.Stats())
	case consolePrefix + "stream":
		p.stream(w, r)
	case consolePrefix + "fallback":
		p.fallbackStatus(cfg, w, r)
	}
}

// stream is SSE: one stats JSON per second until the client leaves or the proxy shuts down.
func (p *Proxy) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func() bool {
		b, err := json.Marshal(p.Stats())
		if err != nil {
			return false
		}
		if _, err := w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	if !send() {
		return
	}
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-p.baseCtx().Done():
			return
		case <-t.C:
			if !send() {
				return
			}
		}
	}
}
