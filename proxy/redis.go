package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// A deliberately tiny RESP2 client: just enough for the rate limiter (EVAL,
// AUTH, SELECT) without pulling a dependency into the proxy module.

type redisConn struct {
	c net.Conn
	r *bufio.Reader
}

type RedisClient struct {
	addr     string
	user     string
	password string
	db       int
	timeout  time.Duration
	mu       sync.Mutex
	idle     []*redisConn
}

// ParseRedisURL accepts redis://[user:pass@]host[:port][/db] (or host:port).
func ParseRedisURL(raw string) (*RedisClient, error) {
	if !strings.Contains(raw, "://") {
		raw = "redis://" + raw
	}
	// Never echo raw in errors: it may carry a password and errors reach the logs.
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid redis url (unparseable)")
	}
	if u.Host == "" || (u.Scheme != "redis" && u.Scheme != "tcp") {
		return nil, fmt.Errorf("invalid redis url (want redis://host:port/db, got scheme %q, host %q)", u.Scheme, u.Host)
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "6379")
	}
	c := &RedisClient{addr: host, timeout: 500 * time.Millisecond}
	if u.User != nil {
		c.user = u.User.Username()
		c.password, _ = u.User.Password()
		if c.password == "" { // redis://:pass@ and redis://pass@ both mean password-only
			c.password, c.user = c.user, ""
		}
	}
	if p := strings.Trim(u.Path, "/"); p != "" {
		if c.db, err = strconv.Atoi(p); err != nil || c.db < 0 {
			return nil, fmt.Errorf("invalid redis db %q", p)
		}
	}
	return c, nil
}

func (c *RedisClient) dial(ctx context.Context) (*redisConn, error) {
	d := net.Dialer{Timeout: c.timeout}
	nc, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return nil, err
	}
	rc := &redisConn{c: nc, r: bufio.NewReader(nc)}
	if c.password != "" {
		args := []any{"AUTH"}
		if c.user != "" {
			args = append(args, c.user)
		}
		if _, err := rc.do(c.timeout, append(args, c.password)...); err != nil {
			nc.Close()
			return nil, err
		}
	}
	if c.db != 0 {
		if _, err := rc.do(c.timeout, "SELECT", c.db); err != nil {
			nc.Close()
			return nil, err
		}
	}
	return rc, nil
}

// Do runs one command. Replies: int64, string, nil, []any; error replies are errors.
func (c *RedisClient) Do(ctx context.Context, args ...any) (any, error) {
	var rc *redisConn
	c.mu.Lock()
	if n := len(c.idle); n > 0 {
		rc = c.idle[n-1]
		c.idle = c.idle[:n-1]
	}
	c.mu.Unlock()
	if rc == nil {
		var err error
		if rc, err = c.dial(ctx); err != nil {
			return nil, err
		}
	}
	v, err := rc.do(c.timeout, args...)
	var rerr redisError
	if err != nil && !errors.As(err, &rerr) { // transport error: drop the connection
		rc.c.Close()
		return nil, err
	}
	c.mu.Lock()
	if len(c.idle) < 64 {
		c.idle = append(c.idle, rc)
		rc = nil
	}
	c.mu.Unlock()
	if rc != nil {
		rc.c.Close()
	}
	return v, err
}

func (c *RedisClient) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rc := range c.idle {
		rc.c.Close()
	}
	c.idle = nil
}

type redisError string

func (e redisError) Error() string { return "redis: " + string(e) }

func (rc *redisConn) do(timeout time.Duration, args ...any) (any, error) {
	_ = rc.c.SetDeadline(time.Now().Add(timeout))
	size := 16
	for _, a := range args {
		if s, ok := a.(string); ok {
			size += len(s)
		}
		size += 32
	}
	b := make([]byte, 0, size)
	b = append(b, '*')
	b = strconv.AppendInt(b, int64(len(args)), 10)
	b = append(b, '\r', '\n')
	for _, a := range args {
		s, ok := a.(string) // Sprint would copy it
		if !ok {
			s = fmt.Sprint(a)
		}
		b = append(b, '$')
		b = strconv.AppendInt(b, int64(len(s)), 10)
		b = append(b, '\r', '\n')
		b = append(b, s...)
		b = append(b, '\r', '\n')
	}
	if _, err := rc.c.Write(b); err != nil {
		return nil, err
	}
	return readReply(rc.r)
}

func readReply(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if len(line) < 3 {
		return nil, errors.New("redis: short reply")
	}
	body := line[1 : len(line)-2]
	switch line[0] {
	case '+':
		return body, nil
	case '-':
		return nil, redisError(body)
	case ':':
		return strconv.ParseInt(body, 10, 64)
	case '$':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return unsafe.String(unsafe.SliceData(buf), n), nil // buf is ours and never written again
	case '*':
		n, err := strconv.Atoi(body)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		out := make([]any, n)
		for i := range out {
			if out[i], err = readReply(r); err != nil {
				var re redisError
				if !errors.As(err, &re) {
					return nil, err
				}
				out[i] = re
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("redis: bad reply %q", line)
}
