package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxCapture = 1 << 20 // bodies larger than 1MiB are not diffed

// capture wraps a ResponseWriter, recording status and (bounded) body.
type capture struct {
	http.ResponseWriter
	status    int
	buf       bytes.Buffer
	truncated bool
}

func (c *capture) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *capture) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if room := maxCapture - c.buf.Len(); len(p) > room {
		c.truncated = true
		c.buf.Write(p[:room])
	} else {
		c.buf.Write(p)
	}
	return c.ResponseWriter.Write(p)
}

func (c *capture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *capture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// normalizeBody decodes gzip if needed and, for JSON, re-encodes with sorted keys.
func normalizeBody(body []byte, contentEncoding string) string {
	if strings.EqualFold(contentEncoding, "gzip") {
		if zr, err := gzip.NewReader(bytes.NewReader(body)); err == nil {
			if d, err := io.ReadAll(zr); err == nil {
				body = d
			}
		}
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err == nil && !dec.More() {
		if out, err := json.Marshal(v); err == nil { // map keys are sorted by encoding/json
			return string(out)
		}
	}
	return strings.TrimSpace(string(body))
}

type side struct {
	Lane   string `json:"lane"`
	Status int    `json:"status"`
	MS     int64  `json:"ms"`
}

type Report struct {
	Time         string `json:"ts"`
	RequestID    string `json:"request_id"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Query        string `json:"query,omitempty"`
	Route        string `json:"route"`
	Primary      side   `json:"primary"`
	Shadow       side   `json:"shadow"`
	StatusMatch  bool   `json:"status_match"`
	BodyMatch    *bool  `json:"body_match"`       // nil when a body was too large or the shadow failed
	LatencyDelta int64  `json:"latency_delta_ms"` // primary - shadow
	Error        string `json:"error,omitempty"`
}

type Reporter struct {
	mu sync.Mutex
}

func (r *Reporter) Append(path string, rep Report) error {
	if path == "" {
		return nil
	}
	line, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

var shadowClient = &http.Client{
	Timeout:       30 * time.Second,
	Transport:     shadowTransport(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// shadowTransport is the default one, but keeps enough idle connections to reuse under concurrent replays.
func shadowTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 64
	return t
}

// shadowBaseline picks the lane a request is compared against ("" = do not replay).
// Canary-side requests are compared with the stable side, so max_diff_rate judges that pair.
func shadowBaseline(cfg *Config, route Route, canary bool) string {
	switch {
	case canary:
		return route.Lane
	}
	return "php"
}

// runShadow replays the request against the baseline lane and compares it to the primary result.
func (p *Proxy) runShadow(cfg *Config, route Route, lane, baseline string, req *http.Request, reqID string, hdr http.Header, cap *capture, primaryDur time.Duration, done func(diff bool)) {
	rep := Report{
		Time: time.Now().UTC().Format(time.RFC3339Nano), RequestID: reqID, Method: req.Method,
		Path: req.URL.Path, Query: redactQuery(req.URL.RawQuery), Route: route.Pattern,
		Primary: side{Lane: lane, Status: cap.status, MS: primaryDur.Milliseconds()},
		Shadow:  side{Lane: baseline},
	}
	target := *cfg.Lanes[baseline]
	sreq, err := buildShadowRequest(req, &target, baseline, hdr, reqID)
	if err == nil {
		start := time.Now()
		var resp *http.Response
		if resp, err = shadowClient.Do(sreq); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxCapture+1))
			resp.Body.Close()
			rep.Shadow.Status = resp.StatusCode
			rep.Shadow.MS = time.Since(start).Milliseconds()
			rep.StatusMatch = rep.Primary.Status == rep.Shadow.Status
			if !cap.truncated && len(body) <= maxCapture {
				m := normalizeBody(cap.buf.Bytes(), cap.Header().Get("Content-Encoding")) ==
					normalizeBody(body, resp.Header.Get("Content-Encoding"))
				rep.BodyMatch = &m
			}
		}
	}
	if err != nil {
		rep.Error = err.Error()
	}
	rep.LatencyDelta = rep.Primary.MS - rep.Shadow.MS
	if done != nil {
		done(err != nil || !rep.StatusMatch || (rep.BodyMatch != nil && !*rep.BodyMatch))
	}
	if err := p.reporter.Append(cfg.ShadowReport, rep); err != nil {
		p.logf("shadow report: %v", err)
	}
}

var hopByHop = []string{"Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Accept-Encoding"}

// buildShadowRequest mirrors the primary path: hop-by-hop and client-supplied
// forwarding headers are dropped, then X-Forwarded-* is set from the real peer.
func buildShadowRequest(in *http.Request, target *url.URL, lane string, hdr http.Header, reqID string) (*http.Request, error) {
	out, err := http.NewRequest(in.Method, "http://placeholder/", nil)
	if err != nil {
		return nil, err
	}
	out.Header = hdr.Clone()
	for _, h := range hopByHop {
		out.Header.Del(h)
	}
	for _, h := range []string{"Forwarded", "X-Real-Ip"} {
		out.Header.Del(h)
	}
	pr := &httputil.ProxyRequest{In: in, Out: out}
	pr.SetURL(target) // sets URL (path joined with target base) and Host
	out.URL.Path, out.URL.RawPath = in.URL.Path, ""
	if base := strings.TrimRight(target.Path, "/"); base != "" {
		out.URL.Path = base + in.URL.Path
	}
	out.Host = in.Host
	setForwarded(pr)
	out.Header.Set("X-Laneshift-Lane", lane)
	out.Header.Set("X-Laneshift-Request-Id", reqID)
	out.Header.Set("X-Laneshift-Shadow", "1")
	return out, nil
}

// redactQuery keeps parameter names but replaces values with a short hash, so
// reports stay comparable without persisting tokens or PII.
func redactQuery(raw string) string {
	if raw == "" {
		return ""
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return "redacted"
	}
	for k, vs := range vals {
		for i, v := range vs {
			sum := sha256.Sum256([]byte(v))
			vs[i] = hex.EncodeToString(sum[:4])
		}
		vals[k] = vs
	}
	return vals.Encode()
}

// setForwarded prepares what every outbound path (primary, failover, websocket,
// shadow) shares, so they stay identical: the client's query string exactly as
// sent, and X-Forwarded-For/Host/Proto from the real connection (every client-supplied
// forwarding header is discarded, we are the edge).
func setForwarded(pr *httputil.ProxyRequest) {
	// ReverseProxy re-encodes the query before Rewrite (%20 becomes +, pairs are reordered or
	// dropped), which breaks signed URLs. That guards proxies which decide on query values;
	// the only such use here is the cache key, built from the raw query.
	pr.Out.URL.RawQuery, pr.Out.URL.ForceQuery = pr.In.URL.RawQuery, pr.In.URL.ForceQuery
	proto, host := pr.In.Header.Get("X-Forwarded-Proto"), pr.In.Header.Get("X-Forwarded-Host")
	for k := range pr.Out.Header {
		// PHP reads X_Real_Ip as X-Real-Ip, so a name with `_` could stand in for any header set or removed
		// here: none is forwarded (nginx's default, underscores_in_headers off).
		if strings.Contains(k, "_") || strings.HasPrefix(strings.ToLower(k), "x-forwarded-") {
			delete(pr.Out.Header, k)
		}
	}
	pr.Out.Header.Del("Forwarded")
	pr.Out.Header.Del("X-Real-Ip")
	pr.Out.Header.Del("X-Laneshift-Trace-Id") // ours, on responses only; the generated configs strip it too
	pr.SetXForwarded()
	// A TLS-terminating front on this machine (Paddock, Caddy, a dev tunnel) is trusted for the
	// scheme and host the visitor used; anyone else's X-Forwarded-Proto/Host is still discarded.
	if isLoopback(pr.In) {
		pr.Out.Header.Set("X-Forwarded-For", clientIP(pr.In))
		if proto == "http" || proto == "https" {
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
		}
		if host != "" && !strings.ContainsAny(host, ", /\\@") { // one plain host[:port], never a list or a path
			pr.Out.Header.Set("X-Forwarded-Host", host)
		}
	}
}
