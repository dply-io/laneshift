package main

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// AccessEntry is one JSON line of the access log.
type AccessEntry struct {
	TS          string  `json:"ts"`
	RequestID   string  `json:"request_id"`
	TraceID     string  `json:"trace_id"`
	SpanID      string  `json:"span_id"`
	ParentSpan  string  `json:"parent_span_id,omitempty"`
	Method      string  `json:"method"`
	Path        string  `json:"path"`
	Query       string  `json:"query,omitempty"`
	Status      int     `json:"status"`
	Bytes       int64   `json:"bytes"`
	DurationMS  float64 `json:"duration_ms"`
	Lane        string  `json:"lane"`
	Route       string  `json:"route,omitempty"`
	Remote      string  `json:"remote"`
	UserAgent   string  `json:"user_agent,omitempty"`
	Kind        string  `json:"kind"` // http | sse | websocket
	RateLimited bool    `json:"rate_limited,omitempty"`
	Shadow      bool    `json:"shadow,omitempty"`
	Error       string  `json:"error,omitempty"`
	Failover    string  `json:"failover,omitempty"` // lane that failed before PHP answered (§29)
}

// accessFlush bounds how long a line may sit in the buffer before a tailing reader sees it.
const (
	accessFlush  = 100 * time.Millisecond
	accessBuffer = 64 << 10
)

// AccessLog writes one JSON object per line, flushed within accessFlush and on Close. Safe for concurrent use.
type AccessLog struct {
	mu sync.Mutex
	w  *bufio.Writer
	c  interface{ Close() error }
}

// OpenAccessLog: "" or "off" disables, "-" is stdout, anything else is appended to.
func OpenAccessLog(path string) (*AccessLog, error) {
	switch path {
	case "", "off":
		return nil, nil
	case "-":
		return &AccessLog{w: bufio.NewWriterSize(os.Stdout, accessBuffer)}, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &AccessLog{w: bufio.NewWriterSize(f, accessBuffer), c: f}, nil
}

func (l *AccessLog) Write(e AccessEntry) {
	if l == nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.w.Available() <= len(b) {
		l.w.Flush() // only ever write whole lines, so a tailing reader never sees half of one
	}
	if l.w.Buffered() == 0 {
		time.AfterFunc(accessFlush, l.Flush)
	}
	l.w.Write(b)
	l.w.WriteByte('\n')
}

// Flush writes buffered lines out now.
func (l *AccessLog) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.w.Flush()
}

func (l *AccessLog) Close() {
	if l == nil {
		return
	}
	l.Flush()
	if l.c != nil {
		l.c.Close()
	}
}

// recorder wraps a ResponseWriter to learn status and bytes while keeping
// Flush and Hijack working (streaming needs both).
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	hijack bool
}

var quoteDesc = strings.NewReplacer(`\`, `\\`, `"`, `\"`) // built once: a Replacer is costly to build

// serverTiming mirrors the final X-Laneshift-* answer into Server-Timing, the one response header a page's own
// script can read (performance.getEntriesByType('navigation')[0].serverTiming). Lane timings are kept.
func serverTiming(h http.Header) {
	for _, m := range [][2]string{{"lane", "X-Laneshift-Lane"}, {"pin", "X-Laneshift-Pinned"}, {"failover", "X-Laneshift-Failover"}} {
		if v := h.Get(m[1]); v != "" {
			h.Add("Server-Timing", m[0]+`;desc="`+quoteDesc.Replace(v)+`"`)
		}
	}
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 && code >= 200 {
		serverTiming(r.Header())
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.hijack = true
	}
	return c, rw, err
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func nowStamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }
