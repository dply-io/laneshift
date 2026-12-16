package laneshift

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Header names of the tracing contract (ARCHITECTURE.md §13).
const (
	// RequestIDHeader is set by the laneshift proxy on every request and echoed on every response.
	RequestIDHeader = "X-Laneshift-Request-Id"
	// TraceparentHeader is the W3C Trace Context header.
	TraceparentHeader = "traceparent"
	// TracestateHeader is passed through untouched.
	TracestateHeader = "tracestate"
)

// TraceContext is one span's identity in a W3C trace.
type TraceContext struct {
	TraceID      string // 32 lowercase hex, not all zero
	SpanID       string // 16 lowercase hex, not all zero
	ParentSpanID string // the caller's span, "" for a trace root
	Sampled      bool   // trace-flags bit 0
	Flags        byte   // the full trace-flags byte
	TraceState   string
	RequestID    string
}

// Traceparent renders `00-<trace>-<span>-<flags>`.
func (t TraceContext) Traceparent() string {
	return "00-" + t.TraceID + "-" + t.SpanID + "-" + hex.EncodeToString([]byte{t.Flags})
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func allZero(s string) bool { return strings.Trim(s, "0") == "" }

// ParseTraceparent parses a W3C traceparent header. Per the spec a version other than 00
// may carry extra fields; version ff and any malformed value are rejected.
func ParseTraceparent(h string) (TraceContext, bool) {
	p := strings.Split(strings.TrimSpace(h), "-")
	if len(p) < 4 || !isLowerHex(p[0], 2) || p[0] == "ff" {
		return TraceContext{}, false
	}
	if p[0] == "00" && len(p) != 4 {
		return TraceContext{}, false
	}
	if !isLowerHex(p[1], 32) || allZero(p[1]) || !isLowerHex(p[2], 16) || allZero(p[2]) || !isLowerHex(p[3], 2) {
		return TraceContext{}, false
	}
	f, _ := hex.DecodeString(p[3])
	return TraceContext{TraceID: p[1], SpanID: p[2], Flags: f[0], Sampled: f[0]&1 == 1}, true
}

func randHex(nBytes int) string {
	for {
		b := make([]byte, nBytes)
		rand.Read(b)
		s := hex.EncodeToString(b)
		if !allZero(s) {
			return s
		}
	}
}

// NewTraceID and NewSpanID generate W3C-valid ids.
func NewTraceID() string { return randHex(16) }

// NewSpanID generates a 16-hex span id.
func NewSpanID() string { return randHex(8) }

func validRequestID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

type traceCtxKey struct{}

// TraceFromContext returns the current span (zero value when tracing middleware did not run).
func TraceFromContext(ctx context.Context) TraceContext {
	t, _ := ctx.Value(traceCtxKey{}).(TraceContext)
	return t
}

// RequestIDFromContext returns the request id of the current request ("" if none).
func RequestIDFromContext(ctx context.Context) string { return TraceFromContext(ctx).RequestID }

// ContextWithTrace stores a span in a context (workers and tests; the middleware does this itself).
func ContextWithTrace(ctx context.Context, t TraceContext) context.Context {
	return context.WithValue(ctx, traceCtxKey{}, t)
}

// Inject writes the current span's headers into outgoing request headers so downstream
// services (PHP, other lanes) continue the same trace and request id.
func Inject(ctx context.Context, h http.Header) {
	t := TraceFromContext(ctx)
	if t.TraceID == "" {
		return
	}
	h.Set(TraceparentHeader, t.Traceparent())
	if t.TraceState != "" {
		h.Set(TracestateHeader, t.TraceState)
	}
	if t.RequestID != "" {
		h.Set(RequestIDHeader, t.RequestID)
	}
}

// ---- spans ----

// Span is a finished span handed to a SpanExporter.
type Span struct {
	TraceContext
	Name       string
	Kind       int // 2 = server, 3 = client (OTLP SpanKind)
	Start, End time.Time
	Attributes map[string]any
	Error      bool
}

// SpanExporter receives finished, sampled spans. Implementations must not block.
type SpanExporter interface {
	ExportSpan(Span)
}

// Tracing holds the request-id / traceparent middleware, the JSON logger and the optional exporter.
type Tracing struct {
	Lane     string
	Logger   *slog.Logger // JSON access log + request-scoped logs; nil disables logging
	Exporter SpanExporter // nil disables span export
	// SkipPaths are not logged or exported (the health probe by default).
	SkipPaths []string
}

// NewTracing builds the middleware for a lane with a JSON logger writing to logs.
func NewTracing(lane string, logs io.Writer, level slog.Leveler, exp SpanExporter) *Tracing {
	var lg *slog.Logger
	if logs != nil {
		lg = NewJSONLogger(logs, lane, level)
	}
	return &Tracing{Lane: lane, Logger: lg, Exporter: exp, SkipPaths: []string{HealthPath}}
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("laneshift: hijack unsupported")
}

// Begin resolves the request's trace context: continue an incoming valid traceparent as a child
// span, else start a new trace; keep the proxy's request id, else mint one.
func (t *Tracing) Begin(r *http.Request) TraceContext {
	tc := TraceContext{SpanID: NewSpanID(), Sampled: true, Flags: 1}
	if in, ok := ParseTraceparent(r.Header.Get(TraceparentHeader)); ok {
		tc.TraceID, tc.ParentSpanID, tc.Flags, tc.Sampled = in.TraceID, in.SpanID, in.Flags, in.Sampled
		tc.TraceState = r.Header.Get(TracestateHeader)
	} else {
		tc.TraceID = NewTraceID()
	}
	for _, h := range []string{RequestIDHeader, "X-Request-Id"} {
		if v := r.Header.Get(h); validRequestID(v) {
			tc.RequestID = v
			break
		}
	}
	if tc.RequestID == "" {
		tc.RequestID = uuid.NewString()
	}
	return tc
}

// Middleware stamps every request with a request id and a span, echoes both on the response
// (`X-Laneshift-Request-Id`, `traceparent`), writes one JSON access-log line and exports the span.
func (t *Tracing) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tc := t.Begin(r)
		start := time.Now()
		w.Header().Set(RequestIDHeader, tc.RequestID)
		w.Header().Set(TraceparentHeader, tc.Traceparent())
		sw := &statusWriter{ResponseWriter: w}
		ctx := ContextWithTrace(r.Context(), tc)
		if t.Logger != nil {
			ctx = ContextWithLogger(ctx, t.Logger)
		}
		next.ServeHTTP(sw, r.WithContext(ctx))
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		for _, p := range t.SkipPaths {
			if r.URL.Path == p {
				return
			}
		}
		dur := time.Since(start)
		if t.Logger != nil {
			lvl := slog.LevelInfo
			if sw.status >= 500 {
				lvl = slog.LevelError
			} else if sw.status >= 400 {
				lvl = slog.LevelWarn
			}
			t.Logger.LogAttrs(ctx, lvl, "request",
				slog.String("method", r.Method), slog.String("path", r.URL.Path), slog.Int("status", sw.status),
				slog.Float64("duration_ms", float64(dur.Microseconds())/1000), slog.Int64("bytes", sw.bytes),
				slog.String("remote_ip", ClientIP(r)))
		}
		if t.Exporter != nil && tc.Sampled {
			t.Exporter.ExportSpan(Span{
				TraceContext: tc, Name: r.Method + " " + r.URL.Path, Kind: 2, Start: start, End: start.Add(dur),
				Error: sw.status >= 500,
				Attributes: map[string]any{
					"http.request.method": r.Method, "url.path": r.URL.Path,
					"http.response.status_code": int64(sw.status), "laneshift.lane": t.Lane,
					"laneshift.request_id": tc.RequestID,
				},
			})
		}
	})
}

// RoundTripper returns an http.RoundTripper that propagates the caller's trace to outgoing
// requests as a client child span (traceparent + request id), and exports that span.
func (t *Tracing) RoundTripper(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		parent := TraceFromContext(req.Context())
		if parent.TraceID == "" {
			return base.RoundTrip(req)
		}
		child := parent
		child.ParentSpanID, child.SpanID = parent.SpanID, NewSpanID()
		req = req.Clone(req.Context())
		Inject(ContextWithTrace(req.Context(), child), req.Header)
		start := time.Now()
		res, err := base.RoundTrip(req)
		if t.Exporter != nil && child.Sampled {
			u := *req.URL
			u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", "" // may carry tokens
			sp := Span{TraceContext: child, Name: req.Method + " " + req.URL.Host, Kind: 3, Start: start, End: time.Now(),
				Attributes: map[string]any{"http.request.method": req.Method, "url.full": u.Redacted(), "laneshift.lane": t.Lane}}
			if err != nil {
				sp.Error = true
			} else {
				sp.Attributes["http.response.status_code"] = int64(res.StatusCode)
				sp.Error = res.StatusCode >= 500
			}
			t.Exporter.ExportSpan(sp)
		}
		return res, err
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// ---- JSON logging ----

type loggerCtxKey struct{}

// ContextWithLogger stores a logger for LoggerFromContext.
func ContextWithLogger(ctx context.Context, l *slog.Logger) context.Context {
	return context.WithValue(ctx, loggerCtxKey{}, l)
}

// LoggerFromContext returns the request logger (slog.Default() if none). Anything it logs with
// the *Context methods carries trace_id, span_id and request_id.
func LoggerFromContext(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(loggerCtxKey{}).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

type traceHandler struct{ slog.Handler }

func (h traceHandler) Handle(ctx context.Context, r slog.Record) error {
	if tc := TraceFromContext(ctx); tc.TraceID != "" {
		r.AddAttrs(slog.String("request_id", tc.RequestID), slog.String("trace_id", tc.TraceID), slog.String("span_id", tc.SpanID))
	}
	return h.Handler.Handle(ctx, r)
}

func (h traceHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return traceHandler{h.Handler.WithAttrs(a)}
}
func (h traceHandler) WithGroup(n string) slog.Handler { return traceHandler{h.Handler.WithGroup(n)} }

// NewJSONLogger is a slog JSON logger (one object per line: time, level, msg, lane, ...) that
// adds request_id / trace_id / span_id whenever the context carries a span.
func NewJSONLogger(w io.Writer, lane string, level slog.Leveler) *slog.Logger {
	if level == nil {
		level = slog.LevelInfo
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})
	return slog.New(traceHandler{h}).With("lane", lane)
}

// ParseLogLevel maps debug/info/warn/error (any case) to a slog level; unknown is info.
func ParseLogLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}
