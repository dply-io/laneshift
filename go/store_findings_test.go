package laneshift

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeHTTPNeverLetsTheBrowserSniff(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "upload"), []byte("<html><script>alert(1)</script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := NewStorage(&Config{Disks: map[string]DiskConfig{"p": {Driver: "local", Root: root, Visibility: "public"}}}).Disk("p")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	d.ServeHTTP(w, httptest.NewRequest("GET", "/storage/upload", nil))
	if ct, ns := w.Header().Get("Content-Type"), w.Header().Get("X-Content-Type-Options"); w.Code != 200 || ct != "application/octet-stream" || ns != "nosniff" {
		t.Fatalf("%d Content-Type %q, nosniff %q", w.Code, ct, ns)
	}
}

type countingBody struct {
	io.Reader
	reads int
}

func (b *countingBody) Read(p []byte) (int, error) { b.reads++; return b.Reader.Read(p) }

func TestVerifyCSRFLeavesTheBodyAloneWhenAHeaderMatches(t *testing.T) {
	// a type Laravel reads no `_token` from (a form or JSON body is read first, as input('_token') wins)
	body := &countingBody{Reader: strings.NewReader("_token=nope")}
	r := httptest.NewRequest(http.MethodPost, "/", body)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("X-CSRF-TOKEN", "tok")
	if !VerifyCSRF(nil, r, &Session{CSRFToken: "tok"}) {
		t.Fatal("header token refused")
	}
	if body.reads != 0 {
		t.Fatalf("body read %d times", body.reads)
	}
}
