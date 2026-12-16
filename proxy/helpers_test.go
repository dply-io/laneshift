package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// newProxyServer starts the proxy in front of the given lanes. cfgExtra is
// spliced into the config JSON after "routes" (e.g. `,"rate_limit":{...}`).
func newProxyServer(t *testing.T, routes string, lanes map[string]string, extra string, mod func(*Proxy)) (*httptest.Server, *Proxy) {
	t.Helper()
	var ls []string
	for n, u := range lanes {
		ls = append(ls, fmt.Sprintf("%q:{\"url\":%q}", n, u))
	}
	php := lanes["php"]
	if php == "" {
		php = "http://127.0.0.1:1"
	}
	cfg, err := ParseConfig([]byte(fmt.Sprintf(`{"lanes":{%s},"routes":[%s]%s}`, strings.Join(ls, ","), routes, extra)), php)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProxy(cfg)
	p.logf = func(string, ...any) {}
	if mod != nil {
		mod(p)
	}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return srv, p
}

// startRedis runs a private redis-server on a free port, or skips the test.
func startRedis(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server not installed")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(bin, "--port", fmt.Sprint(port), "--bind", "127.0.0.1", "--save", "", "--appendonly", "no", "--dir", t.TempDir())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return "redis://" + addr + "/0"
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("redis did not start")
	return ""
}

// ---- minimal WebSocket (RFC 6455) server/client helpers, no dependencies ----

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func wsAccept(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func writeFrame(w io.Writer, op byte, payload []byte, mask bool) error {
	hdr := []byte{0x80 | op}
	n := len(payload)
	m := byte(0)
	if mask {
		m = 0x80
	}
	switch {
	case n < 126:
		hdr = append(hdr, m|byte(n))
	case n < 65536:
		hdr = append(hdr, m|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, m|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	body := payload
	if mask {
		key := make([]byte, 4)
		rand.Read(key)
		hdr = append(hdr, key...)
		body = make([]byte, n)
		for i := range payload {
			body[i] = payload[i] ^ key[i%4]
		}
	}
	_, err := w.Write(append(hdr, body...))
	return err
}

func readFrame(r io.Reader) (op byte, payload []byte, err error) {
	h := make([]byte, 2)
	if _, err = io.ReadFull(r, h); err != nil {
		return
	}
	op = h[0] & 0x0f
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		b := make([]byte, 2)
		if _, err = io.ReadFull(r, b); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b))
	case 127:
		b := make([]byte, 8)
		if _, err = io.ReadFull(r, b); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b)
	}
	var key []byte
	if masked {
		key = make([]byte, 4)
		if _, err = io.ReadFull(r, key); err != nil {
			return
		}
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(r, payload); err != nil {
		return
	}
	for i := range payload {
		if masked {
			payload[i] ^= key[i%4]
		}
	}
	return
}

// wsEchoHandler upgrades, records the handshake request, echoes text/binary
// frames, answers ping with pong and close with close. If hello != "" it sends
// that text frame immediately after the handshake (tests buffered-bytes handling).
func wsEchoHandler(seen chan<- *http.Request, hello string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "upgrade required", 426)
			return
		}
		if seen != nil {
			select {
			case seen <- r.Clone(r.Context()):
			default:
			}
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", wsAccept(r.Header.Get("Sec-WebSocket-Key")))
		rw.Flush()
		if hello != "" {
			writeFrame(conn, 1, []byte(hello), false)
		}
		for {
			op, p, err := readFrame(rw)
			if err != nil {
				return
			}
			switch op {
			case 8:
				writeFrame(conn, 8, p, false)
				return
			case 9:
				writeFrame(conn, 10, p, false)
			default:
				writeFrame(conn, op, p, false)
			}
		}
	}
}

type wsClient struct {
	conn net.Conn
	br   *bufio.Reader
	resp *http.Response
}

func wsDial(t *testing.T, base, path string, hdr ...string) *wsClient {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(base, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: example.test\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n", path, key)
	for i := 0; i+1 < len(hdr); i += 2 {
		req += hdr[i] + ": " + hdr[i+1] + "\r\n"
	}
	c.Write([]byte(req + "\r\n"))
	br := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return &wsClient{conn: c, br: br, resp: resp}
}

func (c *wsClient) send(t *testing.T, op byte, p []byte) {
	t.Helper()
	if err := writeFrame(c.conn, op, p, true); err != nil {
		t.Fatal(err)
	}
}

func (c *wsClient) recv(t *testing.T) (byte, []byte) {
	t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	op, p, err := readFrame(c.br)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return op, p
}

// safeBuf is a goroutine-safe bytes sink for log assertions.
type safeBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safeBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func tempAccessLog(t *testing.T) (*AccessLog, func() []AccessEntry) {
	t.Helper()
	path := t.TempDir() + "/access.jsonl"
	al, err := OpenAccessLog(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(al.Close)
	return al, func() []AccessEntry {
		al.Flush()
		b, _ := os.ReadFile(path)
		var out []AccessEntry
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l == "" {
				continue
			}
			var e AccessEntry
			if err := jsonUnmarshal([]byte(l), &e); err != nil {
				t.Fatalf("bad access log line %q: %v", l, err)
			}
			out = append(out, e)
		}
		return out
	}
}
