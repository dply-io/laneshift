package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

// CacheCfg is the route option from ARCHITECTURE.md §22:
//
//	"cache": {"ttl": 30, "vary": ["Accept-Language"], "tags": ["products"], "stale": 0}
//
// `stale` (seconds, optional, proxy extension) keeps an expired entry around so it can be served as
// STALE when the lane answers 5xx or is unreachable.
type CacheCfg struct {
	TTL   int      `json:"ttl"`
	Vary  []string `json:"vary"`
	Tags  []string `json:"tags"`
	Stale int      `json:"stale"`
}

func (c *CacheCfg) validate() error {
	if c.TTL <= 0 {
		return fmt.Errorf("ttl must be > 0 seconds")
	}
	if c.Stale < 0 {
		return fmt.Errorf("stale must be >= 0")
	}
	return nil
}

const (
	maxCacheBody  = 1 << 20
	cacheTagsHdr  = "X-Laneshift-Cache-Tags"
	cacheStateHdr = "X-Laneshift-Cache"
)

// cacheEntry is the stored JSON. status/headers/body_b64 are the contract; fresh_until (unix
// seconds) is only written when the route has `stale`.
type cacheEntry struct {
	Status     int         `json:"status"`
	Headers    http.Header `json:"headers"`
	Body       []byte      `json:"body_b64"` // base64 in the JSON: encoding/json does both directions
	FreshUntil int64       `json:"fresh_until,omitempty"`
}

// cacheKey is `<prefix>laneshift:rcache:<sha1(method|host|lane|escaped path|sorted query|vary values)>`.
func cacheKey(prefix, lane string, r *http.Request, vary []string) string {
	// Pairs stay as sent (the lane sees them that way); only their order is normalised, by
	// decoded name, keeping the order of repeats.
	qs := strings.Split(r.URL.RawQuery, "&")
	name := func(pair string) string {
		k, _, _ := strings.Cut(pair, "=")
		if d, err := url.QueryUnescape(k); err == nil {
			return d
		}
		return k
	}
	sort.SliceStable(qs, func(i, j int) bool { return name(qs[i]) < name(qs[j]) })
	names := make([]string, 0, len(vary))
	for _, v := range vary {
		names = append(names, strings.ToLower(strings.TrimSpace(v)))
	}
	sort.Strings(names)
	var vs []string
	for _, n := range names {
		vs = append(vs, n+":"+strings.Join(r.Header.Values(n), ","))
	}
	sum := sha1.Sum([]byte(strings.Join([]string{r.Method, r.Host, lane, r.URL.EscapedPath(), strings.Join(qs, "&"), strings.Join(vs, "\n"), fwdIdentity(r)}, "|")))
	return prefix + "laneshift:rcache:" + hex.EncodeToString(sum[:])
}

// fwdIdentity is the X-Forwarded-Proto/Host the lane will actually see (only a loopback peer's
// are honoured, see setForwarded). Lanes build absolute URLs from them, so they are part of the key.
func fwdIdentity(r *http.Request) string {
	if !isLoopback(r) {
		return ""
	}
	return r.Header.Get("X-Forwarded-Proto") + "," + r.Header.Get("X-Forwarded-Host")
}

// isSessionCookie matches Laravel's default names: <app>_session, and <app>-session on new Laravel 13 apps.
func isSessionCookie(name string) bool {
	return strings.HasSuffix(name, "_session") || strings.HasSuffix(name, "-session")
}

func tagKey(prefix, tag string) string { return prefix + "laneshift:rctag:" + tag }

func varies(vary []string, name string) bool {
	for _, v := range vary {
		if strings.EqualFold(strings.TrimSpace(v), name) {
			return true
		}
	}
	return false
}

// credentialHeader matches request header names that may carry who the visitor is.
var credentialHeader = regexp.MustCompile(`(?i)auth|token|key|secret|session|credential|cookie|signature|jwt|assertion|client-cert|(remote|forwarded)-(user|email)`)

// cacheableRequest: GET/HEAD without a body (Laravel reads input from a JSON body on GET, which is not in the key),
// and no cookie or credential-looking header (credentialHeader) unless the route varies on that header.
func cacheableRequest(r *http.Request, c *CacheCfg) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || r.ContentLength != 0 { // -1: chunked
		return false
	}
	for name := range r.Header {
		if credentialHeader.MatchString(name) && !varies(c.Vary, name) {
			return false
		}
	}
	if headerHasToken(r.Header, "Cache-Control", "no-cache") || headerHasToken(r.Header, "Cache-Control", "no-store") {
		return false
	}
	return !isUpgrade(r) && !wantsSSE(r)
}

// cacheableResponse: 200, no Set-Cookie, not encoded, not private/no-store, not a stream, bounded size.
func cacheableResponse(resp *http.Response, vary []string) bool {
	h := resp.Header
	if resp.StatusCode != http.StatusOK || len(h.Values("Set-Cookie")) > 0 || h.Get("Content-Encoding") != "" || isEventStream(h) {
		return false
	}
	if headerHasToken(h, "Cache-Control", "no-store") || headerHasToken(h, "Cache-Control", "private") {
		return false
	}
	// An upstream Vary must be covered by the route's vary list, or the entry could be served to the wrong visitor.
	for _, v := range h.Values("Vary") {
		for _, n := range strings.Split(v, ",") {
			n = strings.TrimSpace(n)
			if n == "*" || (n != "" && !strings.EqualFold(n, "Accept-Encoding") && !varies(vary, n)) {
				return false
			}
		}
	}
	return resp.ContentLength <= maxCacheBody
}

// parseTags reads and removes X-Laneshift-Cache-Tags (it never reaches the client).
func parseTags(h http.Header) []string {
	var out []string
	for _, v := range h.Values(cacheTagsHdr) {
		for _, t := range strings.Split(v, ",") {
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, t)
			}
		}
	}
	h.Del(cacheTagsHdr)
	return out
}

const storeScript = `
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
local ms = tonumber(ARGV[2]) * 1000
for i = 2, #KEYS do
  -- entries expire on their own: drop dead members a few per store, so a busy tag's set stays bounded
  for _, k in ipairs(redis.call('SRANDMEMBER', KEYS[i], 10)) do
    if redis.call('EXISTS', k) == 0 then redis.call('SREM', KEYS[i], k) end
  end
  local existed = redis.call('EXISTS', KEYS[i])
  redis.call('SADD', KEYS[i], KEYS[1])
  local pttl = redis.call('PTTL', KEYS[i])
  if existed == 0 or (pttl >= 0 and pttl < ms) then redis.call('PEXPIRE', KEYS[i], ms) end
end
return 1
`

// ForgetTagScript is the atomic invalidation of ARCHITECTURE.md §22 (what PHP, Rust and Go run).
const ForgetTagScript = `
local members = redis.call('SMEMBERS', KEYS[1])
for _, k in ipairs(members) do redis.call('DEL', k) end
redis.call('DEL', KEYS[1])
return #members
`

// ForgetTag drops every entry carrying tag; it returns how many entries the index held.
func (lm *Limiter) ForgetTag(ctx context.Context, tag string) (int64, error) {
	v, err := lm.rdb.Do(ctx, "EVAL", ForgetTagScript, 1, tagKey(lm.Prefix, tag))
	n, _ := v.(int64)
	return n, err
}

func (lm *Limiter) cacheLoad(ctx context.Context, key string) (*cacheEntry, error) {
	v, err := lm.rdb.Do(ctx, "GET", key)
	if err != nil || v == nil {
		return nil, err
	}
	s, _ := v.(string)
	var e cacheEntry
	if err := json.Unmarshal(unsafe.Slice(unsafe.StringData(s), len(s)), &e); err != nil || e.Status == 0 {
		return nil, nil // unreadable entry = miss
	}
	return &e, nil
}

func (lm *Limiter) cacheStore(ctx context.Context, key string, e *cacheEntry, ttl int, tags []string) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	args := []any{"EVAL", storeScript, 1 + len(tags), key}
	for _, t := range tags {
		args = append(args, tagKey(lm.Prefix, t))
	}
	args = append(args, string(raw), ttl)
	_, err = lm.rdb.Do(ctx, args...)
	return err
}

// hopHeaders never come from a stored entry.
var skipOnHit = map[string]bool{"Connection": true, "Keep-Alive": true, "Transfer-Encoding": true, "Upgrade": true,
	"Content-Length": true, "X-Laneshift-Request-Id": true, "X-Laneshift-Trace-Id": true, "X-Laneshift-Cache": true,
	"X-Laneshift-Canary": true, "X-Accel-Buffering": true, "Date": true}

// serve writes the stored response. state is HIT or STALE.
func (e *cacheEntry) serve(w http.ResponseWriter, r *http.Request, state string) {
	h := w.Header()
	for k, vs := range e.Headers {
		if skipOnHit[http.CanonicalHeaderKey(k)] {
			continue
		}
		h[http.CanonicalHeaderKey(k)] = append([]string(nil), vs...)
	}
	body := e.Body
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set(cacheStateHdr, state)
	w.WriteHeader(e.Status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// teeBody buffers up to maxCacheBody while the client reads, and stores the entry at a clean EOF.
type teeBody struct {
	rc       io.ReadCloser
	buf      bytes.Buffer
	over     bool
	done     bool
	onFinish func(body []byte)
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.rc.Read(p)
	if n > 0 && !t.over {
		if t.buf.Len()+n > maxCacheBody {
			t.over = true
			t.buf.Reset()
		} else {
			t.buf.Write(p[:n])
		}
	}
	if err == io.EOF && !t.done {
		t.done = true
		if !t.over {
			t.onFinish(t.buf.Bytes())
		}
	}
	return n, err
}

func (t *teeBody) Close() error { return t.rc.Close() }

// cacheCall carries one request's cache decision between the lookup and the response hooks.
type cacheCall struct {
	cfg      *CacheCfg
	lm       *Limiter
	key      string
	eligible bool        // request may be served from / stored in the cache
	stale    *cacheEntry // expired-but-kept entry, served if the lane fails
	lane     string
}

func (p *Proxy) cacheLookup(cfg *Config, rt Route, r *http.Request, lane string) (*cacheCall, *cacheEntry) {
	c := &cacheCall{cfg: rt.Cache, lane: lane}
	lm := p.limiter(cfg)
	if lm == nil || !cacheableRequest(r, rt.Cache) {
		return c, nil
	}
	c.lm, c.key, c.eligible = lm, cacheKey(lm.Prefix, lane, r, rt.Cache.Vary), true
	ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
	defer cancel()
	e, err := lm.cacheLoad(ctx, c.key)
	if err != nil {
		p.logf("response cache: %v (treating as a miss)", err)
		return c, nil
	}
	if e == nil {
		return c, nil
	}
	if e.FreshUntil > 0 && time.Now().Unix() >= e.FreshUntil {
		c.stale = e
		return c, nil
	}
	return c, e
}

// down reports maintenance mode (either driver). The app then decides every answer (except paths, the secret
// cookie, redirect, status), so the cache is neither read nor written.
func (p *Proxy) down(ctx context.Context, cfg *Config) bool {
	if p.DownFile != "" {
		if _, err := os.Stat(p.DownFile); err == nil {
			return true
		}
	}
	lm := p.limiter(cfg)
	if lm == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	v, err := lm.rdb.Do(ctx, "EXISTS", lm.Prefix+"illuminate:foundation:down")
	return err == nil && v == int64(1) // Redis unreachable: the lookup itself fails open to the lane
}

// onResponse is the ModifyResponse hook. It sets X-Laneshift-Cache and arranges the store.
func (p *Proxy) cacheOnResponse(c *cacheCall, rk string, resp *http.Response, tags []string) {
	count := func(state string) { p.metrics.cache(rk, state) }
	if c.stale != nil && resp.StatusCode >= 500 { // lane failed: serve what we kept
		body := c.stale.Body
		resp.StatusCode, resp.Status = c.stale.Status, strconv.Itoa(c.stale.Status)+" "+http.StatusText(c.stale.Status)
		resp.Header = http.Header{}
		for k, vs := range c.stale.Headers {
			if ck := http.CanonicalHeaderKey(k); !skipOnHit[ck] && ck != "X-Laneshift-Lane" {
				resp.Header[http.CanonicalHeaderKey(k)] = vs
			}
		}
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
		resp.Header.Set(cacheStateHdr, "STALE")
		resp.ContentLength = int64(len(body))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		count("STALE")
		return
	}
	if !c.eligible || !cacheableResponse(resp, c.cfg.Vary) {
		resp.Header.Set(cacheStateHdr, "BYPASS")
		count("BYPASS")
		return
	}
	resp.Header.Set(cacheStateHdr, "MISS")
	count("MISS")
	all := append(append([]string(nil), c.cfg.Tags...), tags...)
	seen := map[string]bool{}
	uniq := all[:0]
	for _, t := range all {
		if t = strings.TrimSpace(t); t != "" && !seen[t] {
			seen[t] = true
			uniq = append(uniq, t)
		}
	}
	status, lane := resp.StatusCode, c.lane
	hdr := resp.Header.Clone()
	hdr.Del(cacheStateHdr)
	hdr.Del("X-Laneshift-Request-Id")
	hdr.Del("X-Laneshift-Trace-Id")
	hdr.Del("X-Laneshift-Canary")
	hdr.Set("X-Laneshift-Lane", lane)
	if resp.Request != nil && resp.Request.Method == http.MethodHead {
		return // a HEAD has no body to store
	}
	resp.Body = &teeBody{rc: resp.Body, onFinish: func(body []byte) {
		if body == nil {
			body = []byte{} // nil would be stored as null, not ""
		}
		e := &cacheEntry{Status: status, Headers: hdr, Body: body}
		ttl := c.cfg.TTL
		if c.cfg.Stale > 0 {
			e.FreshUntil = time.Now().Unix() + int64(ttl)
			ttl += c.cfg.Stale
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := c.lm.cacheStore(ctx, c.key, e, ttl, uniq); err != nil {
				p.logf("response cache store: %v", err)
			}
		}()
	}}
}
