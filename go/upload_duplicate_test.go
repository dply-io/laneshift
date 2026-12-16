package laneshift

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

// PHP keeps the last of two files sent under one field name.
func TestUploadKeepsTheLastFileOfAField(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, content := range []string{"first", "last"} {
		f, _ := mw.CreateFormFile("doc", content+".txt")
		f.Write([]byte(content))
	}
	mw.Close()
	r := httptest.NewRequest("POST", "/", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	disk, err := NewStorage(&Config{Disks: map[string]DiskConfig{"l": {Driver: "local", Root: t.TempDir()}}}).Disk("l")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := Upload{Disk: disk, Dir: "up"}.FromMultipart(context.Background(), r, "doc")
	if err != nil {
		t.Fatal(err)
	}
	got, err := disk.Get(context.Background(), stored)
	if err != nil || string(got) != "last" {
		t.Fatalf("stored %q %v", got, err)
	}
}
