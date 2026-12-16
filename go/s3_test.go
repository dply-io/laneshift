package laneshift

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type awsFixture struct {
	Credentials struct{ Key, Secret string } `json:"credentials"`
	Presign     []struct {
		Name      string `json:"name"`
		Region    string `json:"region"`
		Endpoint  string `json:"endpoint"`
		PathStyle bool   `json:"pathStyle"`
		Bucket    string `json:"bucket"`
		Key       string `json:"key"`
		TTL       int64  `json:"ttl"`
		Start     int64  `json:"start"`
		URL       string `json:"url"`
	} `json:"presign"`
	Signed []struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Body    string            `json:"body"`
		Headers map[string]string `json:"headers"`
	} `json:"signed"`
}

// Presigned URLs must be byte-identical to aws/aws-sdk-php's (what Laravel's temporaryUrl returns).
func TestS3PresignMatchesAwsSdk(t *testing.T) {
	var fx awsFixture
	r3fixture(t, "aws.json", &fx)
	for _, c := range fx.Presign {
		st := NewStorage(&Config{Disks: map[string]DiskConfig{"s3": {
			Driver: "s3", Bucket: c.Bucket, Region: c.Region, Key: fx.Credentials.Key, Secret: fx.Credentials.Secret,
			Endpoint: c.Endpoint, UsePathStyleEndpoint: c.PathStyle}}})
		st.Now = func() time.Time { return time.Unix(c.Start, 0) }
		d, err := st.Disk("s3")
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.TemporaryURL(context.Background(), c.Key, time.Unix(c.Start+c.TTL, 0))
		if err != nil || got != c.URL {
			t.Errorf("%s:\n got  %s (%v)\n want %s", c.Name, got, err, c.URL)
		}
	}
}

// Header-signed requests (Authorization) match the SDK's SignatureV4 for the same date.
func TestS3HeaderSigningMatchesAwsSdk(t *testing.T) {
	var fx awsFixture
	r3fixture(t, "aws.json", &fx)
	c := newS3(DiskConfig{Key: fx.Credentials.Key, Secret: fx.Credentials.Secret, Region: "us-east-1"}, nil)
	for _, s := range fx.Signed {
		req, _ := http.NewRequest(s.Method, s.URL, strings.NewReader(s.Body))
		if ct := s.Headers["content-type"]; ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		when, err := time.Parse("20060102T150405Z", s.Headers["x-amz-date"])
		if err != nil {
			t.Fatal(err)
		}
		c.sign(req, []byte(s.Body), when)
		if got := req.Header.Get("Authorization"); got != s.Headers["authorization"] {
			t.Errorf("%s %s\n got  %s\n want %s", s.Method, s.URL, got, s.Headers["authorization"])
		}
		if req.Header.Get("x-amz-content-sha256") != s.Headers["x-amz-content-sha256"] {
			t.Errorf("payload hash differs for %s", s.URL)
		}
	}
}

// fakeS3 is a protocol-faithful in-memory S3 (no MinIO was available): it re-derives every request's
// SigV4 signature from the bytes it received (header or query form) and rejects mismatches, and it
// implements the object, list (prefix/delimiter/continuation) and multipart calls.
type fakeS3 struct {
	t              *testing.T
	key, secret    string
	region, bucket string
	mu             sync.Mutex
	objects        map[string][]byte
	ctypes         map[string]string
	uploads        map[string]map[int][]byte
	aborted        int
	completed      int
	failPart       int // fail this part number with 500
	calls          []string
	pageSize       int
}

func newFakeS3(t *testing.T) (*fakeS3, *httptest.Server) {
	f := &fakeS3{t: t, key: "AKIDTEST", secret: "s3cr3t/key", region: "us-east-1", bucket: "laneshift",
		objects: map[string][]byte{}, ctypes: map[string]string{}, uploads: map[string]map[int][]byte{}, pageSize: 1000}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) verify(r *http.Request, body []byte) error {
	signed := func(canonQuery, signedHeaders, payload, amzDate, sig string) error {
		date := amzDate[:8]
		var ch strings.Builder
		for _, h := range strings.Split(signedHeaders, ";") {
			v := r.Header.Get(h)
			if h == "host" {
				v = r.Host
			}
			ch.WriteString(h + ":" + strings.TrimSpace(v) + "\n")
		}
		canon := strings.Join([]string{r.Method, r.URL.EscapedPath(), canonQuery, ch.String(), signedHeaders, payload}, "\n")
		scope := date + "/" + f.region + "/s3/aws4_request"
		sts := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + sha256Hex(canon)
		k := hmacBytes([]byte("AWS4"+f.secret), date)
		k = hmacBytes(hmacBytes(hmacBytes(k, f.region), "s3"), "aws4_request")
		if want := hex.EncodeToString(hmacBytes(k, sts)); want != sig {
			return fmt.Errorf("SignatureDoesNotMatch (canonical request %q)", canon)
		}
		return nil
	}
	q := r.URL.Query()
	if q.Get("X-Amz-Signature") != "" { // presigned
		var rest []s3kv
		for k, vs := range q {
			if k != "X-Amz-Signature" {
				rest = append(rest, s3kv{k, vs[0]})
			}
		}
		date := q.Get("X-Amz-Date")
		if exp, _ := strconv.Atoi(q.Get("X-Amz-Expires")); true {
			at, _ := time.Parse("20060102T150405Z", date)
			if time.Now().After(at.Add(time.Duration(exp) * time.Second)) {
				return fmt.Errorf("AccessDenied: Request has expired")
			}
		}
		return signed(canonicalQuery(rest), q.Get("X-Amz-SignedHeaders"), "UNSIGNED-PAYLOAD", date, q.Get("X-Amz-Signature"))
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 ") {
		return fmt.Errorf("AccessDenied: no credentials")
	}
	parts := map[string]string{}
	for _, p := range strings.Split(strings.TrimPrefix(auth, "AWS4-HMAC-SHA256 "), ", ") {
		k, v, _ := strings.Cut(p, "=")
		parts[k] = v
	}
	if !strings.HasPrefix(parts["Credential"], f.key+"/") {
		return fmt.Errorf("InvalidAccessKeyId")
	}
	if got := r.Header.Get("x-amz-content-sha256"); got != sha256Hex(string(body)) {
		return fmt.Errorf("XAmzContentSHA256Mismatch")
	}
	var rest []s3kv
	for k, vs := range q {
		rest = append(rest, s3kv{k, vs[0]})
	}
	return signed(canonicalQuery(rest), parts["SignedHeaders"], r.Header.Get("x-amz-content-sha256"), r.Header.Get("x-amz-date"), parts["Signature"])
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	fail := func(code int, c, msg string) {
		w.WriteHeader(code)
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, c, msg)
	}
	if err := f.verify(r, body); err != nil {
		fail(403, "SignatureDoesNotMatch", err.Error())
		return
	}
	// path-style: /bucket/key
	p := strings.TrimPrefix(r.URL.Path, "/")
	b, key, _ := strings.Cut(p, "/")
	if b != f.bucket {
		fail(404, "NoSuchBucket", b)
		return
	}
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	switch {
	case key == "" && r.Method == "GET": // ListObjectsV2
		prefix, delim := q.Get("prefix"), q.Get("delimiter")
		var keys []string
		for k := range f.objects {
			if !strings.HasPrefix(k, prefix) {
				continue
			}
			if delim != "" && strings.Contains(strings.TrimPrefix(k, prefix), delim) {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		start := 0
		if tok := q.Get("continuation-token"); tok != "" {
			start, _ = strconv.Atoi(tok)
		}
		end := min(start+f.pageSize, len(keys))
		var x strings.Builder
		x.WriteString(`<ListBucketResult><Name>` + f.bucket + `</Name>`)
		fmt.Fprintf(&x, `<IsTruncated>%v</IsTruncated>`, end < len(keys))
		if end < len(keys) {
			fmt.Fprintf(&x, `<NextContinuationToken>%d</NextContinuationToken>`, end)
		}
		for _, k := range keys[start:end] {
			x.WriteString("<Contents><Key>" + k + "</Key></Contents>")
		}
		x.WriteString(`</ListBucketResult>`)
		w.Write([]byte(x.String()))
	case r.Method == "POST" && q.Has("uploads"):
		id := "up-" + strconv.Itoa(len(f.uploads)+1)
		f.uploads[id] = map[int][]byte{}
		f.ctypes[key] = r.Header.Get("Content-Type")
		fmt.Fprintf(w, `<InitiateMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, f.bucket, key, id)
	case r.Method == "PUT" && q.Has("uploadId"):
		n, _ := strconv.Atoi(q.Get("partNumber"))
		if n == f.failPart {
			fail(500, "InternalError", "boom")
			return
		}
		f.uploads[q.Get("uploadId")][n] = body
		w.Header().Set("ETag", `"etag-`+strconv.Itoa(n)+`"`)
	case r.Method == "POST" && q.Has("uploadId"):
		var cm struct {
			Parts []struct {
				N    int    `xml:"PartNumber"`
				ETag string `xml:"ETag"`
			} `xml:"Part"`
		}
		if err := xml.Unmarshal(body, &cm); err != nil {
			fail(400, "MalformedXML", err.Error())
			return
		}
		var all []byte
		for i, p := range cm.Parts {
			if p.N != i+1 || p.ETag != `"etag-`+strconv.Itoa(p.N)+`"` {
				fail(400, "InvalidPart", "part list")
				return
			}
			part := f.uploads[q.Get("uploadId")][p.N]
			if len(part) < 5<<20 && i < len(cm.Parts)-1 {
				fail(400, "EntityTooSmall", "part too small")
				return
			}
			all = append(all, part...)
		}
		f.objects[key] = all
		f.completed++
		fmt.Fprintf(w, `<CompleteMultipartUploadResult><Key>%s</Key></CompleteMultipartUploadResult>`, key)
	case r.Method == "DELETE" && q.Has("uploadId"):
		delete(f.uploads, q.Get("uploadId"))
		f.aborted++
		w.WriteHeader(204)
	case r.Method == "PUT":
		f.objects[key], f.ctypes[key] = body, r.Header.Get("Content-Type")
		w.Header().Set("ETag", `"x"`)
	case r.Method == "GET" || r.Method == "HEAD":
		o, ok := f.objects[key]
		if !ok {
			fail(404, "NoSuchKey", key)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(o)))
		if r.Method == "GET" {
			w.Write(o)
		}
	case r.Method == "DELETE":
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		fail(400, "InvalidRequest", r.Method)
	}
}

func s3Disk(t *testing.T, root string) (*Disk, *fakeS3, *Storage) {
	f, srv := newFakeS3(t)
	st := NewStorage(&Config{Disks: map[string]DiskConfig{"s3": {Driver: "s3", Bucket: f.bucket, Region: f.region, Key: f.key,
		Secret: f.secret, Endpoint: srv.URL, UsePathStyleEndpoint: true, Root: root}}})
	d, err := st.Disk("s3")
	if err != nil {
		t.Fatal(err)
	}
	return d, f, st
}

func TestS3DiskOps(t *testing.T) {
	ctx := context.Background()
	d, f, _ := s3Disk(t, "tenant1")
	f.pageSize = 2 // force ListObjectsV2 continuation
	if err := d.Put(ctx, "docs/a b/ü.txt", []byte("hello"), nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"docs/1.txt", "docs/2.txt", "docs/3.txt", "other/x"} {
		if err := d.Put(ctx, n, []byte(n), &PutOptions{ContentType: "text/x-test"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := f.objects["tenant1/docs/a b/ü.txt"]; !ok {
		t.Fatalf("root prefix / key encoding wrong: %v", f.objects)
	}
	if ct := f.ctypes["tenant1/docs/1.txt"]; ct != "text/x-test" {
		t.Errorf("content type %q", ct)
	}
	if b, err := d.Get(ctx, "docs/a b/ü.txt"); err != nil || string(b) != "hello" {
		t.Errorf("get %q %v", b, err)
	}
	if n, err := d.Size(ctx, "docs/a b/ü.txt"); err != nil || n != 5 {
		t.Errorf("size %d %v", n, err)
	}
	if ok, err := d.Exists(ctx, "docs/1.txt"); !ok || err != nil {
		t.Errorf("exists %v %v", ok, err)
	}
	if ok, err := d.Exists(ctx, "docs/none"); ok || err != nil {
		t.Errorf("exists(missing) %v %v", ok, err)
	}
	l, err := d.List(ctx, "docs")
	if err != nil || strings.Join(l, ",") != "docs/1.txt,docs/2.txt,docs/3.txt" {
		t.Errorf("list %v %v", l, err)
	}
	if err := d.Delete(ctx, "docs/1.txt"); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, "docs/never-existed"); err != nil {
		t.Errorf("delete missing: %v", err)
	}
	if _, err := d.Get(ctx, "docs/1.txt"); err == nil || err != ErrNotFound {
		t.Errorf("get deleted: %v", err)
	}
	// a presigned URL from the disk is accepted by the signature-verifying server, and expires
	u, err := d.TemporaryURL(ctx, "docs/a b/ü.txt", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "hello" {
		t.Errorf("presigned GET: %d %s", resp.StatusCode, b)
	}
	resp, _ = http.Get(strings.Replace(u, "%C3%BC.txt", "x.txt", 1))
	if resp.StatusCode != 403 {
		t.Errorf("tampered presigned URL accepted: %d", resp.StatusCode)
	}
}

func TestS3RejectsBadCredentials(t *testing.T) {
	d, _, st := s3Disk(t, "")
	c := d.s3.cfg
	c.Secret = "wrong"
	bad := newS3(c, st)
	if err := bad.put(context.Background(), "x", []byte("1"), &PutOptions{}); err == nil || !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Errorf("wrong secret must fail with SignatureDoesNotMatch, got %v", err)
	}
}

func TestS3Multipart(t *testing.T) {
	ctx := context.Background()
	d, f, _ := s3Disk(t, "")
	big := make([]byte, 12<<20+123)
	rand.Read(big)
	err := d.Put(ctx, "big/file.bin", big, &PutOptions{MultipartThreshold: 5 << 20, PartSize: 5 << 20, ContentType: "application/x-big"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.objects["big/file.bin"], big) || f.completed != 1 {
		t.Fatalf("multipart object differs (completed=%d, %d bytes)", f.completed, len(f.objects["big/file.bin"]))
	}
	parts := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "PUT /laneshift/big/file.bin?partNumber=") {
			parts++
		}
	}
	if parts != 3 || f.ctypes["big/file.bin"] != "application/x-big" {
		t.Errorf("want 3 parts and the content type on CreateMultipartUpload; parts=%d ct=%q", parts, f.ctypes["big/file.bin"])
	}
	// below the threshold: a single PutObject
	f.calls = nil
	d.Put(ctx, "small.bin", big[:1000], &PutOptions{MultipartThreshold: 5 << 20})
	if len(f.calls) != 1 || !strings.HasPrefix(f.calls[0], "PUT /laneshift/small.bin") {
		t.Errorf("small body should be one PutObject: %v", f.calls)
	}
	// a failing part aborts the upload
	f.failPart = 2
	if err := d.Put(ctx, "bad.bin", big, &PutOptions{MultipartThreshold: 5 << 20, PartSize: 5 << 20}); err == nil {
		t.Fatal("expected failure")
	}
	if f.aborted != 1 || len(f.uploads) != 1 { // the earlier, completed upload id is still recorded
		t.Errorf("abort not called: aborted=%d uploads=%d", f.aborted, len(f.uploads))
	}
	if _, ok := f.objects["bad.bin"]; ok {
		t.Error("partial object visible")
	}
}

func multipartReq(t *testing.T, field, filename, ctype string, content []byte) *http.Request {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
	h.Set("Content-Type", ctype)
	pw, _ := mw.CreatePart(h)
	pw.Write(content)
	mw.WriteField("note", "x")
	mw.Close()
	r := httptest.NewRequest("POST", "/upload", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func TestUploadFromMultipart(t *testing.T) {
	ctx := context.Background()
	st := NewStorage(localCfg(t, "base64:"+strings.Repeat("QUFB", 11)+"QQ=="))
	d, _ := st.Disk("pub")
	u := Upload{Disk: d, Dir: "avatars"}
	p, err := u.FromMultipart(ctx, multipartReq(t, "avatar", "Me.PNG", "image/png", []byte("\x89PNGDATA")), "avatar")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, "avatars/") || !strings.HasSuffix(p, ".png") || len(p) != len("avatars/")+40+4 {
		t.Errorf("stored path %q, want avatars/<40 chars>.png", p)
	}
	if b, err := d.Get(ctx, p); err != nil || string(b) != "\x89PNGDATA" {
		t.Errorf("stored content %q %v", b, err)
	}
	if _, err := u.FromMultipart(ctx, multipartReq(t, "avatar", "a.png", "image/png", nil), "other"); err != http.ErrMissingFile {
		t.Errorf("missing field: %v", err)
	}
	u.MaxSize = 3
	if _, err := u.FromMultipart(ctx, multipartReq(t, "avatar", "a.png", "image/png", []byte("12345")), "avatar"); err != ErrTooLarge {
		t.Errorf("too large: %v", err)
	}
	// same through an S3 disk: a big upload goes out as multipart
	sd, f, _ := s3Disk(t, "")
	big := make([]byte, 17<<20) // over the 16MiB default multipart threshold
	rand.Read(big)
	p2, err := Upload{Disk: sd, Dir: "up", MaxSize: -1}.FromMultipart(ctx, multipartReq(t, "f", "big.bin", "application/octet-stream", big), "f")
	if err != nil || !bytes.Equal(f.objects[p2], big) || f.completed != 1 {
		t.Errorf("s3 upload: %v %q completed=%d", err, p2, f.completed)
	}
}

// The client's Content-Type must not reach the stored object: a spoofed text/html or an HTML body under a
// harmless name would otherwise be served as a page from a public bucket.
func TestUploadIgnoresClientContentType(t *testing.T) {
	ctx := context.Background()
	d, f, _ := s3Disk(t, "")
	cases := []struct{ name, claimed, body, want string }{
		{"evil.html", "text/html", "<script>alert(1)</script>", "application/octet-stream"},
		{"a.svg", "image/svg+xml", "<svg onload=alert(1)/>", "application/octet-stream"},
		{"pic.png", "text/html", "\x89PNG\r\n\x1a\n....", "image/png"},                         // claimed type is ignored, content decides
		{"notes.txt", "text/html", "<html><body>hi</body></html>", "application/octet-stream"}, // HTML bytes under a benign name
		{"data.bin", "image/png", "\x00\x01binary", "application/octet-stream"},
		{"feed.rss", "text/plain", "<rss/>", "application/octet-stream"}, // XML flavours are not on the allowlist
		{"x.xsl", "image/png", "<xsl:stylesheet/>", "application/octet-stream"},
		{"ok.csv", "text/html", "a,b\n1,2\n", "text/plain"},
	}
	for _, c := range cases {
		p, err := Upload{Disk: d, Dir: "u"}.FromMultipart(ctx, multipartReq(t, "f", c.name, c.claimed, []byte(c.body)), "f")
		if err != nil {
			t.Fatal(err)
		}
		got := f.ctypes[p]
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%s (claimed %s): stored as %q, want %q", c.name, c.claimed, got, c.want)
		}
	}
	allow := Upload{Disk: d, AllowedExtensions: []string{"png", "jpg"}}
	if _, err := allow.FromMultipart(ctx, multipartReq(t, "f", "x.html", "image/png", []byte("x")), "f"); err != ErrExtensionNotAllowed {
		t.Errorf("allowlist: %v", err)
	}
	if _, err := allow.FromMultipart(ctx, multipartReq(t, "f", "x.PNG", "image/png", []byte("\x89PNG")), "f"); err != nil {
		t.Errorf("allowlist (case-insensitive): %v", err)
	}
}

// An oversize body is cut off while being read, not after it was fully parsed.
func TestUploadMaxSizeCapsBody(t *testing.T) {
	st := NewStorage(localCfg(t, "base64:"+strings.Repeat("QUFB", 11)+"QQ=="))
	d, _ := st.Disk("pub")
	r := multipartReq(t, "f", "big.bin", "application/octet-stream", make([]byte, 5<<20))
	if _, err := (Upload{Disk: d, MaxSize: 1 << 20}).FromMultipart(context.Background(), r, "f"); err != ErrTooLarge {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
	if l, _ := d.List(context.Background(), ""); len(l) != 0 {
		t.Errorf("nothing should be stored: %v", l)
	}
}

// The stored extension comes from the bytes, never from the client's file name.
func TestUploadExtensionFromContent(t *testing.T) {
	d, _ := NewStorage(localCfg(t, "base64:"+strings.Repeat("QUFB", 11)+"QQ==")).Disk("pub")
	for _, c := range []struct{ name, body, ext string }{
		{"a.php", "<?php phpinfo();", ""},
		{"a.html", "<script>alert(1)</script>", ""},
		{"a.svg", "<svg onload=alert(1)/>", ""},
		{"b.php", "echo 1;", ".txt"},
		{"c.php", "\x89PNG\r\n", ".png"},
		{"d.html", "\x00\x01", ""},
	} {
		p, err := Upload{Disk: d, Dir: "u"}.FromMultipart(context.Background(), multipartReq(t, "f", c.name, "text/html", []byte(c.body)), "f")
		if err != nil || path.Ext(p) != c.ext {
			t.Errorf("%s: stored %q (%v), want extension %q", c.name, p, err, c.ext)
		}
	}
}

func TestUploadDefaultMaxSize(t *testing.T) {
	d, _ := NewStorage(localCfg(t, "base64:"+strings.Repeat("QUFB", 11)+"QQ==")).Disk("pub")
	r := multipartReq(t, "f", "big.bin", "application/octet-stream", make([]byte, 2<<20+1))
	if _, err := (Upload{Disk: d}).FromMultipart(context.Background(), r, "f"); err != ErrTooLarge {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
}
