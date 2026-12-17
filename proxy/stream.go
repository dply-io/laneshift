package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Timeouts bound the phases of a proxied exchange. Zero disables a limit.
//
//	Dial            connecting to a lane
//	ResponseHeader  lane must start answering within this (SSE included: headers first)
//	Handshake       WebSocket/Upgrade: lane must answer the upgrade within this
//	StreamIdle      SSE bodies and upgraded tunnels: no bytes for this long closes the stream
//
// There is deliberately no server Read/WriteTimeout: those are absolute and would
// kill long-lived streams. Slow-header clients are handled by ReadHeaderTimeout.
type Timeouts struct {
	Dial, ResponseHeader, Handshake, StreamIdle time.Duration
}

func DefaultTimeouts() Timeouts {
	return Timeouts{Dial: 5 * time.Second, ResponseHeader: 60 * time.Second, Handshake: 10 * time.Second, StreamIdle: 5 * time.Minute}
}

func newTransport(t Timeouts) *http.Transport {
	return &http.Transport{
		Proxy:                 nil, // lanes are local; never honour HTTP(S)_PROXY from the environment
		DialContext:           (&net.Dialer{Timeout: t.Dial, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          1024,
		MaxIdleConnsPerHost:   512, // the default of 2 caps throughput under load
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: t.ResponseHeader,
		DisableCompression:    true, // pass Content-Encoding through untouched
	}
}

// copyBuffers reuses ReverseProxy's 32 KiB copy buffers instead of allocating one per response.
var copyBuffers = &bufferPool{sync.Pool{New: func() any { return new([32 << 10]byte) }}}

type bufferPool struct{ p sync.Pool }

func (b *bufferPool) Get() []byte  { return b.p.Get().(*[32 << 10]byte)[:] }
func (b *bufferPool) Put(s []byte) { b.p.Put((*[32 << 10]byte)(s)) }

func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, p := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(p), token) {
				return true
			}
		}
	}
	return false
}

// isUpgrade reports a protocol-upgrade request (WebSocket and friends).
func isUpgrade(r *http.Request) bool {
	return r.Header.Get("Upgrade") != "" && headerHasToken(r.Header, "Connection", "upgrade")
}

func wantsSSE(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
}

func isEventStream(h http.Header) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.Get("Content-Type"))), "text/event-stream")
}

// idleBody ends a response body with a clean EOF when the lane sends nothing for
// `idle`. SSE clients treat that as a normal close and reconnect.
type idleBody struct {
	rc       io.ReadCloser
	idle     time.Duration
	timer    *time.Timer
	timedOut atomic.Bool
}

func newIdleBody(rc io.ReadCloser, idle time.Duration) *idleBody {
	b := &idleBody{rc: rc, idle: idle}
	b.timer = time.AfterFunc(idle, func() { b.timedOut.Store(true); rc.Close() })
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	if err != nil && b.timedOut.Load() {
		return n, io.EOF
	}
	return n, err
}

func (b *idleBody) Close() error { b.timer.Stop(); return b.rc.Close() }

// tunnelResult is what the access log needs to know about an upgraded connection.
type tunnelResult struct {
	status        int
	bytesToClient int64
	err           error
}

// tunnel proxies an Upgrade request (WebSocket) to the lane: it replays the
// handshake, relays a non-101 answer as a normal response, and otherwise hijacks
// the client connection and pipes bytes both ways with an idle timeout. The
// payload is never parsed, so ping/pong, fragmentation and close frames pass as-is.
func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, target *url.URL, mutate func(*httputil.ProxyRequest)) tunnelResult {
	to := p.timeouts
	// Only WebSocket is tunnelled. Anything else (h2c, "TLS/1.0", ...) would hand the
	// lane a raw byte pipe that bypasses routing and rate limits for later requests.
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") || len(r.Header.Values("Upgrade")) != 1 {
		http.Error(w, "laneshift: unsupported Upgrade protocol", http.StatusBadRequest)
		return tunnelResult{status: http.StatusBadRequest, err: errors.New("unsupported upgrade protocol")}
	}
	if r.ContentLength > 0 || len(r.TransferEncoding) > 0 { // a handshake has no body; refuse framing games
		http.Error(w, "laneshift: upgrade request must not have a body", http.StatusBadRequest)
		return tunnelResult{status: http.StatusBadRequest, err: errors.New("upgrade request with body")}
	}
	out := r.Clone(r.Context())
	out.URL = &url.URL{Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	if target.Path != "" && target.Path != "/" {
		out.URL.Path = strings.TrimRight(target.Path, "/") + r.URL.Path
		out.URL.RawPath = ""
	}
	out.RequestURI = ""
	out.Host = r.Host
	out.Close = false
	out.Header = r.Header.Clone()
	// Strip hop-by-hop headers (including every token the client listed in Connection),
	// then re-state the upgrade explicitly.
	for _, v := range r.Header.Values("Connection") {
		for _, tok := range strings.Split(v, ",") {
			if tok = strings.TrimSpace(tok); tok != "" {
				out.Header.Del(tok)
			}
		}
	}
	for _, h := range []string{"Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding"} {
		out.Header.Del(h)
	}
	out.Header.Set("Connection", "Upgrade")
	out.Header.Set("Upgrade", "websocket")
	mutate(&httputil.ProxyRequest{In: r, Out: out})

	addr := target.Host
	if target.Port() == "" {
		if target.Scheme == "https" {
			addr = net.JoinHostPort(target.Hostname(), "443")
		} else {
			addr = net.JoinHostPort(target.Hostname(), "80")
		}
	}
	d := &net.Dialer{Timeout: to.Dial}
	var lc net.Conn
	var err error
	if target.Scheme == "https" {
		lc, err = (&tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: target.Hostname()}}).DialContext(r.Context(), "tcp", addr)
	} else {
		lc, err = d.DialContext(r.Context(), "tcp", addr)
	}
	if err != nil {
		http.Error(w, "laneshift: lane unavailable", http.StatusBadGateway)
		return tunnelResult{status: http.StatusBadGateway, err: err}
	}
	defer lc.Close()

	if to.Handshake > 0 {
		_ = lc.SetDeadline(time.Now().Add(to.Handshake))
	}
	if err := out.Write(lc); err != nil {
		http.Error(w, "laneshift: lane unavailable", http.StatusBadGateway)
		return tunnelResult{status: http.StatusBadGateway, err: err}
	}
	lbr := bufio.NewReader(lc)
	resp, err := http.ReadResponse(lbr, out)
	if err != nil {
		code := http.StatusBadGateway
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			code = http.StatusGatewayTimeout
		}
		http.Error(w, "laneshift: lane did not complete the upgrade", code)
		return tunnelResult{status: code, err: err}
	}
	_ = lc.SetDeadline(time.Time{})
	dropSessionCookies(p.cfg.Load(), out.Header.Get("X-Laneshift-Lane"), resp.Header)

	if resp.StatusCode != http.StatusSwitchingProtocols { // lane refused (401, 404, 429 ...): ordinary response
		defer resp.Body.Close()
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		n, _ := io.Copy(w, resp.Body)
		return tunnelResult{status: resp.StatusCode, bytesToClient: n}
	}

	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Upgrade")), "websocket") || !headerHasToken(resp.Header, "Connection", "upgrade") {
		http.Error(w, "laneshift: lane answered 101 with an unexpected protocol", http.StatusBadGateway)
		return tunnelResult{status: http.StatusBadGateway, err: errors.New("lane 101 without websocket upgrade")}
	}
	cc, crw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "laneshift: upgrade not supported on this connection", http.StatusInternalServerError)
		return tunnelResult{status: http.StatusInternalServerError, err: err}
	}
	defer cc.Close()
	for k, vv := range w.Header() { // request id / lane headers set by the caller
		resp.Header[k] = vv
	}
	head := bufio.NewWriter(cc)
	head.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	_ = resp.Header.Write(head)
	head.WriteString("\r\n")
	// Bytes either side already buffered belong to the stream.
	if n := lbr.Buffered(); n > 0 {
		b, _ := lbr.Peek(n)
		head.Write(b)
		lbr.Discard(n)
	}
	if err := head.Flush(); err != nil {
		return tunnelResult{status: 101, err: err}
	}
	var cbuf []byte
	if n := crw.Reader.Buffered(); n > 0 {
		cbuf, _ = crw.Reader.Peek(n)
		cbuf = append([]byte(nil), cbuf...)
	}

	var toClient atomic.Int64
	idle := to.StreamIdle
	var once sync.Once
	closeBoth := func() { once.Do(func() { cc.Close(); lc.Close() }) }
	stop := context.AfterFunc(p.baseCtx(), closeBoth) // proxy shutdown closes tunnels
	defer stop()

	var wg sync.WaitGroup
	var firstErr atomic.Value
	pipe := func(dst, src net.Conn, pre []byte, count *atomic.Int64) {
		defer wg.Done()
		defer closeBoth() // a WebSocket is over once either direction ends
		if len(pre) > 0 {
			if _, err := dst.Write(pre); err != nil {
				return
			}
			if count != nil {
				count.Add(int64(len(pre)))
			}
		}
		buf := make([]byte, 32<<10)
		for {
			if idle > 0 {
				_ = src.SetReadDeadline(time.Now().Add(idle))
			}
			n, err := src.Read(buf)
			if n > 0 {
				if idle > 0 {
					_ = dst.SetWriteDeadline(time.Now().Add(idle))
				}
				if _, werr := dst.Write(buf[:n]); werr != nil {
					return
				}
				if count != nil {
					count.Add(int64(n))
				}
			}
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					firstErr.CompareAndSwap(nil, errors.New("tunnel idle timeout"))
				}
				return
			}
		}
	}
	wg.Add(2)
	go pipe(lc, cc, cbuf, nil)
	go pipe(cc, lc, nil, &toClient)
	wg.Wait()
	res := tunnelResult{status: 101, bytesToClient: toClient.Load()}
	if e, _ := firstErr.Load().(error); e != nil {
		res.err = e
	}
	return res
}
