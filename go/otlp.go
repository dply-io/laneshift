package laneshift

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OTLPConfig configures the optional OTLP/HTTP (JSON) trace exporter.
type OTLPConfig struct {
	// Endpoint is the collector base URL (OTEL_EXPORTER_OTLP_ENDPOINT, "/v1/traces" is appended) or,
	// if it already ends in /v1/traces, the full signal URL.
	Endpoint    string
	Headers     map[string]string
	ServiceName string
	Lane        string
	// BatchSize flushes when this many spans are queued (default 128); Interval flushes on a timer (default 2s).
	BatchSize int
	Interval  time.Duration
	// QueueSize bounds memory; when full new spans are dropped, never blocking requests (default 2048).
	QueueSize int
	Client    *http.Client
	// OnError receives export failures (default: slog.Warn).
	OnError func(error)
}

// OTLPExporter sends finished spans to an OpenTelemetry collector using the OTLP/HTTP JSON encoding
// (POST <endpoint>/v1/traces, Content-Type application/json), with no SDK dependency.
type OTLPExporter struct {
	cfg  OTLPConfig
	url  string
	ch   chan Span
	done chan struct{}
	wg   sync.WaitGroup
	once sync.Once
}

// NewOTLPExporter starts the background flusher. Call Shutdown to flush on exit.
func NewOTLPExporter(cfg OTLPConfig) (*OTLPExporter, error) {
	if cfg.Endpoint == "" {
		return nil, fmt.Errorf("laneshift: OTLP endpoint is empty")
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 128
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 2 * time.Second
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 2048
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if cfg.ServiceName == "" {
		cfg.ServiceName = "laneshift-" + cfg.Lane
	}
	if cfg.OnError == nil {
		cfg.OnError = func(err error) { slog.Warn("otlp export failed", "error", err) }
	}
	u := strings.TrimRight(cfg.Endpoint, "/")
	if !strings.HasSuffix(u, "/v1/traces") {
		u += "/v1/traces"
	}
	e := &OTLPExporter{cfg: cfg, url: u, ch: make(chan Span, cfg.QueueSize), done: make(chan struct{})}
	e.wg.Add(1)
	go e.loop()
	return e, nil
}

// ExportSpan queues a span; it drops it if the queue is full.
func (e *OTLPExporter) ExportSpan(s Span) {
	select {
	case e.ch <- s:
	default:
	}
}

func (e *OTLPExporter) loop() {
	defer e.wg.Done()
	tick := time.NewTicker(e.cfg.Interval)
	defer tick.Stop()
	var batch []Span
	flush := func() {
		if len(batch) > 0 {
			if err := e.send(batch); err != nil {
				e.cfg.OnError(err)
			}
			batch = batch[:0]
		}
	}
	for {
		select {
		case s := <-e.ch:
			batch = append(batch, s)
			if len(batch) >= e.cfg.BatchSize {
				flush()
			}
		case <-tick.C:
			flush()
		case <-e.done:
			for {
				select {
				case s := <-e.ch:
					batch = append(batch, s)
				default:
					flush()
					return
				}
			}
		}
	}
}

// Shutdown flushes queued spans and stops the exporter.
func (e *OTLPExporter) Shutdown(ctx context.Context) error {
	e.once.Do(func() { close(e.done) })
	ch := make(chan struct{})
	go func() { e.wg.Wait(); close(ch) }()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type kv = map[string]any

func otlpValue(v any) kv {
	switch x := v.(type) {
	case int64:
		return kv{"intValue": strconv.FormatInt(x, 10)}
	case int:
		return kv{"intValue": strconv.Itoa(x)}
	case bool:
		return kv{"boolValue": x}
	case float64:
		return kv{"doubleValue": x}
	}
	return kv{"stringValue": fmt.Sprint(v)}
}

func otlpAttrs(m map[string]any) []kv {
	out := make([]kv, 0, len(m))
	for k, v := range m {
		out = append(out, kv{"key": k, "value": otlpValue(v)})
	}
	return out
}

// payload builds the ExportTraceServiceRequest in its canonical JSON mapping (ids are hex strings,
// 64-bit integers are decimal strings).
func (e *OTLPExporter) payload(spans []Span) kv {
	out := make([]kv, 0, len(spans))
	for _, s := range spans {
		status := kv{"code": 0}
		if s.Error {
			status = kv{"code": 2}
		}
		sp := kv{
			"traceId": s.TraceID, "spanId": s.SpanID, "name": s.Name, "kind": s.Kind,
			"startTimeUnixNano": strconv.FormatInt(s.Start.UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(s.End.UnixNano(), 10),
			"attributes":        otlpAttrs(s.Attributes),
			"status":            status,
			"flags":             int(s.Flags),
		}
		if s.ParentSpanID != "" {
			sp["parentSpanId"] = s.ParentSpanID
		}
		if s.TraceState != "" {
			sp["traceState"] = s.TraceState
		}
		out = append(out, sp)
	}
	return kv{"resourceSpans": []kv{{
		"resource": kv{"attributes": otlpAttrs(map[string]any{"service.name": e.cfg.ServiceName, "laneshift.lane": e.cfg.Lane})},
		"scopeSpans": []kv{{
			"scope": kv{"name": "github.com/dply-io/laneshift/go"},
			"spans": out,
		}},
	}}}
}

func (e *OTLPExporter) send(spans []Span) error {
	body, err := json.Marshal(e.payload(spans))
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, e.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range e.cfg.Headers {
		req.Header.Set(k, v)
	}
	res, err := e.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("otlp collector answered %s", res.Status)
	}
	return nil
}

// ---- config ----

// TracingConfig is the optional "tracing" section of config.json. Every field falls back to the
// standard OpenTelemetry environment variable.
type TracingConfig struct {
	ServiceName  string            `json:"service_name"`  // OTEL_SERVICE_NAME, default laneshift-<lane>
	OTLPEndpoint string            `json:"otlp_endpoint"` // OTEL_EXPORTER_OTLP_TRACES_ENDPOINT / OTEL_EXPORTER_OTLP_ENDPOINT; empty = no export
	OTLPHeaders  map[string]string `json:"otlp_headers"`  // OTEL_EXPORTER_OTLP_HEADERS (k=v,k=v)
	LogLevel     string            `json:"log_level"`     // LANESHIFT_LOG_LEVEL: debug|info|warn|error
	SkipPaths    []string          `json:"skip_paths"`    // LANESHIFT_TRACE_SKIP_PATHS (comma-separated); added to the health probe
}

func (c *Config) applyTracingEnv() {
	t := &c.Tracing
	t.ServiceName = envOr(t.ServiceName, "OTEL_SERVICE_NAME")
	if t.OTLPEndpoint == "" {
		t.OTLPEndpoint = os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
		if t.OTLPEndpoint == "" {
			t.OTLPEndpoint = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
		}
	}
	if t.OTLPHeaders == nil {
		if h := os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"); h != "" {
			t.OTLPHeaders = map[string]string{}
			for _, p := range strings.Split(h, ",") {
				if k, v, ok := strings.Cut(p, "="); ok {
					t.OTLPHeaders[strings.TrimSpace(k)] = strings.TrimSpace(v)
				}
			}
		}
	}
	t.LogLevel = envOr(t.LogLevel, "LANESHIFT_LOG_LEVEL")
	if t.SkipPaths == nil {
		for _, p := range strings.Split(os.Getenv("LANESHIFT_TRACE_SKIP_PATHS"), ",") {
			if p = strings.TrimSpace(p); p != "" {
				t.SkipPaths = append(t.SkipPaths, p)
			}
		}
	}
}

// NewTracing builds the tracing middleware for a lane from config: JSON logs to logs (nil = no logs)
// and, when an OTLP endpoint is configured, a batching OTLP exporter. Shut the exporter down on exit:
//
//	tr, shutdown, err := laneshift.NewTracingFromConfig(cfg, "go", os.Stdout)
//	defer shutdown(ctx)
func NewTracingFromConfig(cfg *Config, lane string, logs io.Writer) (*Tracing, func(context.Context) error, error) {
	var exp SpanExporter
	shutdown := func(context.Context) error { return nil }
	if cfg.Tracing.OTLPEndpoint != "" {
		o, err := NewOTLPExporter(OTLPConfig{Endpoint: cfg.Tracing.OTLPEndpoint, Headers: cfg.Tracing.OTLPHeaders, ServiceName: cfg.Tracing.ServiceName, Lane: lane})
		if err != nil {
			return nil, nil, err
		}
		exp, shutdown = o, o.Shutdown
	}
	tr := NewTracing(lane, logs, ParseLogLevel(cfg.Tracing.LogLevel), exp)
	tr.SkipPaths = append(tr.SkipPaths, cfg.Tracing.SkipPaths...)
	return tr, shutdown, nil
}
