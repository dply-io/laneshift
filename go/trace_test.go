package laneshift

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseTraceparent(t *testing.T) {
	good := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	tc, ok := ParseTraceparent(good)
	if !ok || tc.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || tc.SpanID != "00f067aa0ba902b7" || !tc.Sampled {
		t.Fatalf("%+v %v", tc, ok)
	}
	for _, bad := range []string{
		"", "garbage", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7", // missing flags
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",       // zero trace
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",       // zero span
		"ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",       // forbidden version
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",       // uppercase
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra", // v00 has no extra fields
	} {
		if _, ok := ParseTraceparent(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

// A traceparent minted by PHP is continued as a child span; what Go emits PHP validates.
func TestTraceparentRoundTripWithPHP(t *testing.T) {
	tr := NewTracing("go", nil, nil, nil)
	var inner TraceContext
	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { inner = TraceFromContext(r.Context()) }))

	for _, flags := range []string{"01", "00"} {
		p := php(t, map[string]any{"op": "trace_make", "flags": flags})
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("traceparent", p["traceparent"].(string))
		req.Header.Set("tracestate", "vendor=1")
		req.Header.Set(RequestIDHeader, "req-from-proxy-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if inner.TraceID != p["trace_id"] || inner.ParentSpanID != p["span_id"] || inner.SpanID == p["span_id"] {
			t.Fatalf("not a child span: %+v vs %v", inner, p)
		}
		if inner.Sampled != (flags == "01") || inner.TraceState != "vendor=1" {
			t.Fatalf("flags/state not propagated: %+v", inner)
		}
		if rec.Header().Get(RequestIDHeader) != "req-from-proxy-1" {
			t.Fatalf("request id %q", rec.Header().Get(RequestIDHeader))
		}
		chk := php(t, map[string]any{"op": "trace_check", "traceparent": rec.Header().Get("traceparent")})
		if chk["valid"] != true || chk["trace_id"] != p["trace_id"] || chk["span_id"] != inner.SpanID || chk["flags"] != flags {
			t.Fatalf("php rejects go's traceparent %q: %v", rec.Header().Get("traceparent"), chk)
		}
	}
}

func TestNewTraceAndRequestIDWhenAbsentOrInvalid(t *testing.T) {
	tr := NewTracing("go", nil, nil, nil)
	h := tr.Middleware(http.NotFoundHandler())
	seen := map[string]bool{}
	for _, tp := range []string{"", "nonsense", "00-00000000000000000000000000000000-00f067aa0ba902b7-01"} {
		req := httptest.NewRequest("GET", "/x", nil)
		if tp != "" {
			req.Header.Set("traceparent", tp)
		}
		req.Header.Set(RequestIDHeader, "bad id with spaces\n")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		chk := php(t, map[string]any{"op": "trace_check", "traceparent": rec.Header().Get("traceparent")})
		if chk["valid"] != true {
			t.Fatalf("invalid emitted traceparent for %q: %v", tp, chk)
		}
		rid := rec.Header().Get(RequestIDHeader)
		if len(rid) != 36 || seen[rid] {
			t.Fatalf("request id %q", rid)
		}
		seen[rid] = true
	}
}

func TestJSONLogsCarryTraceFields(t *testing.T) {
	var buf bytes.Buffer
	tr := NewTracing("go", &buf, nil, nil)
	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		LoggerFromContext(r.Context()).InfoContext(r.Context(), "inside handler", "k", "v")
		w.WriteHeader(404)
		w.Write([]byte("nope"))
	}))
	p := php(t, map[string]any{"op": "trace_make"})
	req := httptest.NewRequest("POST", "/things?secret=1", nil)
	req.Header.Set("traceparent", p["traceparent"].(string))
	req.Header.Set(RequestIDHeader, "rid-42")
	h.ServeHTTP(httptest.NewRecorder(), req)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 log lines, got %d: %s", len(lines), buf.String())
	}
	var in, acc map[string]any
	json.Unmarshal([]byte(lines[0]), &in)
	json.Unmarshal([]byte(lines[1]), &acc)
	for _, l := range []map[string]any{in, acc} {
		if l["lane"] != "go" || l["request_id"] != "rid-42" || l["trace_id"] != p["trace_id"] || l["span_id"] == "" || l["time"] == nil {
			t.Fatalf("missing correlation fields: %v", l)
		}
	}
	if in["msg"] != "inside handler" || in["k"] != "v" {
		t.Fatalf("%v", in)
	}
	if acc["msg"] != "request" || acc["method"] != "POST" || acc["path"] != "/things" || acc["status"].(float64) != 404 || acc["level"] != "WARN" || acc["bytes"].(float64) != 4 {
		t.Fatalf("access log %v", acc)
	}
	if strings.Contains(lines[1], "secret") {
		t.Fatal("query string leaked into logs")
	}
}

func TestHealthProbeNotLogged(t *testing.T) {
	var buf bytes.Buffer
	h := NewTracing("go", &buf, nil, nil).Middleware(http.NotFoundHandler())
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", HealthPath, nil))
	if buf.Len() != 0 {
		t.Fatalf("health logged: %s", buf.String())
	}
}

func TestRoundTripperPropagates(t *testing.T) {
	var got http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer up.Close()
	exp := &memExporter{}
	tr := NewTracing("go", nil, nil, exp)
	client := &http.Client{Transport: tr.RoundTripper(nil)}
	var in TraceContext
	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in = TraceFromContext(r.Context())
		req, _ := http.NewRequestWithContext(r.Context(), "GET", up.URL+"/dep?token=s3cret", nil)
		res, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}))
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set(RequestIDHeader, "rid-9")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if got.Get(RequestIDHeader) != "rid-9" {
		t.Fatalf("request id not forwarded: %v", got)
	}
	c, ok := ParseTraceparent(got.Get("traceparent"))
	if !ok || c.TraceID != in.TraceID || c.SpanID == in.SpanID {
		t.Fatalf("outgoing traceparent %q vs %+v", got.Get("traceparent"), in)
	}
	spans := exp.all()
	if len(spans) != 2 {
		t.Fatalf("want client+server spans, got %d", len(spans))
	}
	if spans[0].Kind != 3 || spans[0].ParentSpanID != in.SpanID || spans[0].SpanID != c.SpanID {
		t.Fatalf("client span %+v", spans[0])
	}
}

type memExporter struct {
	mu sync.Mutex
	s  []Span
}

func (m *memExporter) ExportSpan(s Span) { m.mu.Lock(); m.s = append(m.s, s); m.mu.Unlock() }
func (m *memExporter) all() []Span {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Span(nil), m.s...)
}

func TestUnsampledSpansNotExported(t *testing.T) {
	exp := &memExporter{}
	h := NewTracing("go", nil, nil, exp).Middleware(http.NotFoundHandler())
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(exp.all()) != 0 {
		t.Fatal("unsampled span exported")
	}
}

// A fake OTLP collector receives the canonical JSON mapping.
func TestOTLPExporterPostsSpans(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var hdr http.Header
	var path string
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		mu.Lock()
		bodies, hdr, path = append(bodies, m), r.Header.Clone(), r.URL.Path
		mu.Unlock()
		w.Write([]byte("{}"))
	}))
	defer col.Close()
	exp, err := NewOTLPExporter(OTLPConfig{Endpoint: col.URL, Headers: map[string]string{"x-api-key": "k"}, Lane: "go", Interval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	tr := NewTracing("go", nil, nil, exp)
	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	p := php(t, map[string]any{"op": "trace_make"})
	req := httptest.NewRequest("GET", "/boom", nil)
	req.Header.Set("traceparent", p["traceparent"].(string))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if err := exp.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || path != "/v1/traces" || hdr.Get("Content-Type") != "application/json" || hdr.Get("x-api-key") != "k" {
		t.Fatalf("collector saw %d bodies path=%s hdr=%v", len(bodies), path, hdr)
	}
	rs := bodies[0]["resourceSpans"].([]any)[0].(map[string]any)
	res, _ := json.Marshal(rs["resource"])
	if !strings.Contains(string(res), "laneshift-go") || !strings.Contains(string(res), `"laneshift.lane"`) {
		t.Fatalf("resource %s", res)
	}
	sp := rs["scopeSpans"].([]any)[0].(map[string]any)["spans"].([]any)[0].(map[string]any)
	if sp["traceId"] != p["trace_id"] || sp["parentSpanId"] != p["span_id"] || len(sp["spanId"].(string)) != 16 || sp["name"] != "GET /boom" {
		t.Fatalf("span %v", sp)
	}
	if sp["kind"].(float64) != 2 || sp["status"].(map[string]any)["code"].(float64) != 2 {
		t.Fatalf("kind/status %v", sp)
	}
	if _, ok := sp["startTimeUnixNano"].(string); !ok {
		t.Fatalf("nanos must be strings: %v", sp["startTimeUnixNano"])
	}
}

func TestOTLPExporterReportsFailures(t *testing.T) {
	col := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 503) }))
	defer col.Close()
	errs := make(chan error, 1)
	exp, _ := NewOTLPExporter(OTLPConfig{Endpoint: col.URL + "/v1/traces", Lane: "go", OnError: func(e error) { errs <- e }})
	exp.ExportSpan(Span{TraceContext: TraceContext{TraceID: NewTraceID(), SpanID: NewSpanID()}, Name: "x", Start: time.Now(), End: time.Now()})
	exp.Shutdown(context.Background())
	select {
	case e := <-errs:
		if !strings.Contains(e.Error(), "503") {
			t.Fatal(e)
		}
	default:
		t.Fatal("failure not reported")
	}
}

func TestTracingConfigFromEnv(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector:4318")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "a=1, b=2")
	t.Setenv("OTEL_SERVICE_NAME", "svc")
	t.Setenv("LANESHIFT_LOG_LEVEL", "warn")
	var c Config
	c.applyTracingEnv()
	if c.Tracing.OTLPEndpoint != "http://collector:4318" || c.Tracing.OTLPHeaders["b"] != "2" || c.Tracing.ServiceName != "svc" || ParseLogLevel(c.Tracing.LogLevel) < 4 {
		t.Fatalf("%+v", c.Tracing)
	}
	c2 := Config{Tracing: TracingConfig{OTLPEndpoint: "http://explicit"}}
	c2.applyTracingEnv()
	if c2.Tracing.OTLPEndpoint != "http://explicit" {
		t.Fatal("env overrode explicit config")
	}
}

func TestSkipPathsFromConfigAndEnv(t *testing.T) {
	t.Setenv("LANESHIFT_TRACE_SKIP_PATHS", " /ping, ,/metrics")
	var c Config
	c.applyTracingEnv()
	var logs bytes.Buffer
	tr, _, err := NewTracingFromConfig(&c, "go", &logs)
	if err != nil {
		t.Fatal(err)
	}
	h := tr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for _, p := range []string{HealthPath, "/ping", "/metrics", "/real"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", p, nil))
	}
	if got := logs.String(); strings.Count(got, `"msg":"request"`) != 1 || !strings.Contains(got, "/real") {
		t.Fatalf("only /real should be logged:\n%s", got)
	}
}

func TestRoundTripperSpanDropsQuery(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer up.Close()
	exp := &memExporter{}
	tr := NewTracing("go", nil, nil, exp)
	ctx := ContextWithTrace(context.Background(), TraceContext{TraceID: NewTraceID(), SpanID: NewSpanID(), Sampled: true})
	req, _ := http.NewRequestWithContext(ctx, "GET", up.URL+"/dep?token=s3cret#f", nil)
	res, err := tr.RoundTripper(nil).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := exp.s[0].Attributes["url.full"]; got != up.URL+"/dep" {
		t.Fatalf("url.full = %v", got)
	}
}
