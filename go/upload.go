package laneshift

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"slices"
	"unicode/utf8"
)

// Upload stores files from a multipart/form-data request on a disk, the way
// `$request->file($field)->store($dir, $disk)` does (random 40-character name plus the extension guessed
// from the content).
type Upload struct {
	Disk *Disk
	Dir  string // directory on the disk, "" = root
	// MaxMemory is the multipart parse memory budget (rest spills to temp files). Default 32 MiB.
	MaxMemory int64
	// MaxSize rejects bigger uploads with ErrTooLarge. 0 = 2 MiB (PHP's upload_max_filesize default);
	// negative = unlimited.
	MaxSize int64
	// AllowedExtensions, when set, restricts uploads to these extensions (lower case, no dot, e.g. "png"),
	// as guessed from the content, not the client's file name.
	// An upload with any other extension is ErrExtensionNotAllowed.
	AllowedExtensions []string
}

// ErrExtensionNotAllowed is returned when the file's extension is not in Upload.AllowedExtensions.
var ErrExtensionNotAllowed = errors.New("laneshift: uploaded file type not allowed")

// ErrTooLarge is returned when the uploaded file exceeds Upload.MaxSize.
var ErrTooLarge = errors.New("laneshift: uploaded file too large")

func (u Upload) maxSize() int64 {
	if u.MaxSize == 0 {
		return 2 << 20
	}
	return u.MaxSize
}

// FromMultipart stores the file in form field `field` and returns its stored path (dir/hash.ext).
// A request with no such file is http.ErrMissingFile.
func (u Upload) FromMultipart(ctx context.Context, r *http.Request, field string) (string, error) {
	mem := u.MaxMemory
	if mem <= 0 {
		mem = 32 << 20
	}
	if m := u.maxSize(); m > 0 {
		// Cap the body before parsing, or an oversize upload is fully buffered/spooled to disk before the
		// size check below can reject it. The slack covers multipart framing and the other form fields.
		r.Body = http.MaxBytesReader(nil, r.Body, m+1<<20)
	}
	if err := r.ParseMultipartForm(mem); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return "", ErrTooLarge
		}
		return "", err
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	// The last file of a repeated field name, as PHP keeps it (FormFile gives the first).
	var files []*multipart.FileHeader
	if r.MultipartForm != nil {
		files = r.MultipartForm.File[field]
	}
	if len(files) == 0 {
		return "", http.ErrMissingFile
	}
	h := files[len(files)-1]
	f, err := h.Open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	return u.store(ctx, f, h)
}

func (u Upload) store(ctx context.Context, f multipart.File, h *multipart.FileHeader) (string, error) {
	if m := u.maxSize(); m > 0 && h.Size > m {
		return "", ErrTooLarge
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	// Nothing the client named is used: the extension and Content-Type both come from the bytes.
	ext, ct := guessExtension(data)
	if len(u.AllowedExtensions) > 0 && !slices.Contains(u.AllowedExtensions, ext) {
		return "", ErrExtensionNotAllowed
	}
	stored := path.Join(u.Dir, hashName(ext))
	if err := u.Disk.Put(ctx, stored, data, &PutOptions{ContentType: ct}); err != nil {
		return "", err
	}
	n, _ := NormalizePath(stored)
	return n, nil
}

// isMarkup: text that opens with a tag (HTML, SVG, XML) could run as a page if served; it is never kept as text.
func isMarkup(b []byte) bool {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	return bytes.HasPrefix(bytes.TrimLeft(b, " \t\n\f\r"), []byte("<"))
}

// guessExtension is UploadedFile::guessExtension() for the types that matter (the same table as the Rust
// lane): magic bytes, else txt for plain UTF-8 text, else none.
func guessExtension(b []byte) (ext, contentType string) {
	has := func(off int, magic string) bool {
		return len(b) >= off+len(magic) && string(b[off:off+len(magic)]) == magic
	}
	switch {
	case isMarkup(b):
	case has(0, "\x89PNG"):
		return "png", "image/png"
	case has(0, "\xff\xd8\xff"):
		return "jpg", "image/jpeg"
	case has(0, "GIF8"):
		return "gif", "image/gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "webp", "image/webp"
	case has(0, "%PDF"):
		return "pdf", "application/pdf"
	case has(0, "PK\x03\x04"):
		return "zip", "application/zip"
	case len(b) > 0 && bytes.IndexByte(b, 0) < 0 && utf8.Valid(b):
		return "txt", "text/plain; charset=utf-8"
	}
	return "", "application/octet-stream"
}
