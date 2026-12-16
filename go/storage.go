package laneshift

// Feature 28, storage: Laravel's Filesystem disks (local and s3) from Go.
//
//	st := laneshift.NewStorage(cfg)          // cfg.Disks comes from config/filesystems.php
//	d, _ := st.Disk("s3")
//	d.Put(ctx, "reports/a.pdf", data, nil)
//	url, _ := d.TemporaryURL(ctx, "reports/a.pdf", time.Now().Add(10*time.Minute))
//
// Path semantics are Flysystem's WhitespacePathNormalizer (root-relative, "." and "" dropped,
// ".." may not climb above the root, control characters rejected). Local `url()` and
// `temporary_url()` reproduce Laravel's FilesystemAdapter / LocalFilesystemAdapter output.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DiskConfig is one entry of config/filesystems.php `disks`, as exported by laneshift:export-config.
type DiskConfig struct {
	Driver               string `json:"driver"` // local | s3
	Root                 string `json:"root"`   // local: directory; s3: key prefix
	URL                  string `json:"url"`
	Visibility           string `json:"visibility"`
	Serve                bool   `json:"serve"` // local: Laravel serves it (signed URLs for private disks)
	Bucket               string `json:"bucket"`
	Region               string `json:"region"`
	Key                  string `json:"key"`
	Secret               string `json:"secret"`
	Endpoint             string `json:"endpoint"`
	UsePathStyleEndpoint bool   `json:"use_path_style_endpoint"`
}

// Errors returned by the storage API.
var (
	ErrPathTraversal = errors.New("laneshift: path traversal detected") // League\Flysystem\PathTraversalDetected
	ErrCorruptedPath = errors.New("laneshift: corrupted path detected") // League\Flysystem\CorruptedPathDetected
	ErrNotFound      = errors.New("laneshift: file not found")
	ErrNoTempURL     = errors.New("laneshift: this disk cannot create temporary URLs")
	ErrSignature     = errors.New("laneshift: invalid signature")
	ErrExpired       = errors.New("laneshift: signature expired")
)

// NormalizePath is Flysystem's WhitespacePathNormalizer.
func NormalizePath(p string) (string, error) {
	if !utf8.ValidString(p) {
		return "", ErrCorruptedPath
	}
	p = strings.ReplaceAll(p, `\`, "/")
	for _, r := range p {
		if unicode.In(r, unicode.C) { // \p{C}: controls, format (U+200B), surrogates, private use, unassigned
			return "", ErrCorruptedPath
		}
	}
	var parts []string
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(parts) == 0 {
				return "", ErrPathTraversal
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/"), nil
}

// PutOptions are the optional arguments of Disk.Put.
type PutOptions struct {
	ContentType string // default: guessed from the extension
	Visibility  string // "public" sets the S3 public-read ACL; local ignores it
	// MultipartThreshold: S3 bodies at least this big are sent with the multipart API
	// (CreateMultipartUpload/UploadPart/CompleteMultipartUpload). Default 16 MiB; <0 disables.
	MultipartThreshold int64
	PartSize           int64 // default 8 MiB, at least 5 MiB except for the last part
}

// Storage hands out the configured disks.
type Storage struct {
	cfg  *Config
	HTTP *http.Client
	// Now is the clock for signatures (tests pin it).
	Now func() time.Time
	// BaseURL is prepended to local temporary URLs (Laravel uses the request root); default $APP_URL.
	BaseURL string
}

// NewStorage returns the disk manager for cfg.Disks.
func NewStorage(cfg *Config) *Storage {
	return &Storage{cfg: cfg, HTTP: &http.Client{Timeout: 60 * time.Second}, Now: time.Now, BaseURL: os.Getenv("APP_URL")}
}

// Disk returns the named disk (Storage::disk(name)).
func (s *Storage) Disk(name string) (*Disk, error) {
	dc, ok := s.cfg.Disks[name]
	if !ok {
		return nil, fmt.Errorf("laneshift: disk %q is not configured", name)
	}
	d := &Disk{Name: name, Config: dc, st: s}
	switch dc.Driver {
	case "local", "":
		root, err := filepath.Abs(dc.Root)
		if err != nil {
			return nil, err
		}
		d.root = root
	case "s3":
		if dc.Bucket == "" || dc.Key == "" || dc.Secret == "" {
			return nil, fmt.Errorf("laneshift: s3 disk %q needs bucket, key and secret", name)
		}
		if dc.Region == "" {
			d.Config.Region = "us-east-1"
		}
		d.s3 = newS3(d.Config, s)
	default:
		return nil, fmt.Errorf("laneshift: disk %q: driver %q is not supported (local, s3)", name, dc.Driver)
	}
	return d, nil
}

// Disk is one Laravel filesystem disk.
type Disk struct {
	Name   string
	Config DiskConfig
	st     *Storage
	root   string
	s3     *s3Client
}

// IsS3 reports whether the disk is an S3 disk.
func (d *Disk) IsS3() bool { return d.s3 != nil }

func (d *Disk) local(p string) (string, string, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(d.root, filepath.FromSlash(n)), n, nil
}

// Put writes a file (parent directories are created, as Flysystem does).
func (d *Disk) Put(ctx context.Context, p string, data []byte, opts *PutOptions) error {
	n, err := NormalizePath(p)
	if err != nil {
		return err
	}
	if opts == nil {
		opts = &PutOptions{}
	}
	if d.s3 != nil {
		return d.s3.put(ctx, n, data, opts)
	}
	full := filepath.Join(d.root, filepath.FromSlash(n))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".laneshift-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	mode := os.FileMode(0o644) // Flysystem's default public file permission set; private is 0600
	if opts.Visibility == "private" || (opts.Visibility == "" && d.Config.Visibility == "private") {
		mode = 0o600
	}
	os.Chmod(tmp.Name(), mode)
	return os.Rename(tmp.Name(), full)
}

// Get reads a file; a missing file is ErrNotFound.
func (d *Disk) Get(ctx context.Context, p string) ([]byte, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return nil, err
	}
	if d.s3 != nil {
		return d.s3.get(ctx, n)
	}
	b, err := os.ReadFile(filepath.Join(d.root, filepath.FromSlash(n)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, err
}

// Exists reports whether a file exists (Storage::exists is true for files only here, like fileExists).
func (d *Disk) Exists(ctx context.Context, p string) (bool, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return false, err
	}
	if d.s3 != nil {
		_, err := d.s3.size(ctx, n)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	fi, err := os.Stat(filepath.Join(d.root, filepath.FromSlash(n)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && !fi.IsDir(), err
}

// Delete removes a file; a missing file is not an error (Flysystem semantics).
func (d *Disk) Delete(ctx context.Context, p string) error {
	n, err := NormalizePath(p)
	if err != nil {
		return err
	}
	if d.s3 != nil {
		return d.s3.delete(ctx, n)
	}
	err = os.Remove(filepath.Join(d.root, filepath.FromSlash(n)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Size returns the file size in bytes; missing is ErrNotFound.
func (d *Disk) Size(ctx context.Context, p string) (int64, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return 0, err
	}
	if d.s3 != nil {
		return d.s3.size(ctx, n)
	}
	fi, err := os.Stat(filepath.Join(d.root, filepath.FromSlash(n)))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && fi.IsDir()) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// List returns the files directly inside dir (Storage::files), as root-relative paths, sorted.
func (d *Disk) List(ctx context.Context, dir string) ([]string, error) {
	n, err := NormalizePath(dir)
	if err != nil {
		return nil, err
	}
	if d.s3 != nil {
		return d.s3.list(ctx, n)
	}
	ents, err := os.ReadDir(filepath.Join(d.root, filepath.FromSlash(n)))
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range ents {
		if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".laneshift-") {
			out = append(out, path.Join(n, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// URL is Storage::url(path). Local disks: `<url>/<path>` or `/storage/<path>`; s3: the object URL.
func (d *Disk) URL(p string) (string, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return "", err
	}
	if d.s3 != nil {
		return d.s3.objectURL(n), nil
	}
	_ = n
	if d.Config.URL != "" {
		return strings.TrimRight(d.Config.URL, "/") + "/" + strings.TrimLeft(p, "/"), nil
	}
	u := "/storage/" + p
	if strings.Contains(u, "/storage/public/") {
		u = strings.Replace(u, "/public/", "/", 1)
	}
	return u, nil
}

// servePrefix is the URI the disk's files are served under (Laravel: the path of `url`, else /storage).
func (d *Disk) servePrefix() string {
	if d.Config.URL != "" {
		if u, err := url.Parse(d.Config.URL); err == nil {
			return strings.TrimRight(u.Path, "/")
		}
	}
	return "/storage"
}

// laravelPathEncode is rawurlencode with the characters Laravel's RouteUrlGenerator leaves alone.
func laravelPathEncode(p string) string {
	const keep = "/@:;,=+!*|&"
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// signKey is config('app.key') as written ("base64:" and all): Laravel's URL signer does not decode it.
func (d *Disk) signKey() ([]byte, error) {
	if d.st.cfg.App.Key == "" {
		return nil, errors.New("laneshift: APP_KEY needed to sign local URLs")
	}
	return []byte(d.st.cfg.App.Key), nil
}

// TemporaryURL is Storage::temporaryUrl(path, expires). S3 disks get a SigV4 presigned GET URL; local
// disks a Laravel signed URL (feature 24, relative signature over `<prefix>/<path>?expires=<ts>`).
func (d *Disk) TemporaryURL(ctx context.Context, p string, expires time.Time) (string, error) {
	n, err := NormalizePath(p)
	if err != nil {
		return "", err
	}
	if d.s3 != nil {
		return d.s3.presignGet(n, d.st.Now(), expires.Sub(d.st.Now()))
	}
	key, err := d.signKey()
	if err != nil {
		return "", err
	}
	rel := d.servePrefix() + "/" + laravelPathEncode(p) + "?expires=" + strconv.FormatInt(expires.Unix(), 10)
	sig := hex.EncodeToString(hmacSHA256(key, rel))
	return strings.TrimRight(d.st.BaseURL, "/") + rel + "&signature=" + sig, nil
}

// VerifySigned checks a request to a signed local URL the way hasValidRelativeSignature does:
// current APP_KEY and APP_PREVIOUS_KEYS, `expires` honoured. requestURI is path + raw query.
func (d *Disk) VerifySigned(requestURI string) error {
	rawPath, rawQuery, _ := strings.Cut(requestURI, "?")
	var kept []string
	sig := ""
	for _, kv := range strings.Split(rawQuery, "&") {
		if kv == "" {
			continue
		}
		if k, v, _ := strings.Cut(kv, "="); k == "signature" {
			sig = v
			continue
		}
		kept = append(kept, kv)
	}
	orig := rawPath
	if len(kept) > 0 {
		orig += "?" + strings.Join(kept, "&")
	}
	keys := []string{d.st.cfg.App.Key}
	keys = append(keys, d.st.cfg.App.PreviousKeys...)
	ok := false
	for _, ks := range keys {
		if ks != "" && sig != "" && hmac.Equal([]byte(hex.EncodeToString(hmacSHA256([]byte(ks), orig))), []byte(sig)) {
			ok = true
		}
	}
	if !ok {
		return ErrSignature
	}
	q, _ := url.ParseQuery(rawQuery)
	if e := q.Get("expires"); e != "" {
		if ts, err := strconv.ParseInt(e, 10, 64); err != nil || d.st.Now().Unix() >= ts {
			return ErrExpired
		}
	}
	return nil
}

// ServeHTTP serves the disk's files under its serve prefix like Laravel's ServeFile: public disks are
// open, private disks need a valid unexpired signature. 403 bad/missing signature, 404 missing file.
func (d *Disk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := d.servePrefix()
	rel, ok := strings.CutPrefix(r.URL.Path, prefix+"/")
	if !ok || d.s3 != nil {
		http.NotFound(w, r)
		return
	}
	if d.Config.Visibility != "public" {
		if err := d.VerifySigned(r.URL.RequestURI()); err != nil {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}
	full, _, err := d.local(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fi, err := os.Stat(full)
	if err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	// Uploads are served here: never let ServeFile or the browser guess a type from the contents.
	ct := mime.TypeByExtension(path.Ext(full))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, full)
}

// hashName is Laravel's UploadedFile::hashName: 40 random characters plus the extension.
func hashName(ext string) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 40)
	rb := make([]byte, 40)
	rand.Read(rb)
	for i := range b {
		b[i] = alphabet[int(rb[i])%len(alphabet)]
	}
	if ext != "" {
		return string(b) + "." + ext
	}
	return string(b)
}
