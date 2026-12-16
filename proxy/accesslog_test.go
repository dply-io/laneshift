package main

import (
	"os"
	"testing"
	"time"
)

// A buffered line reaches the file without further traffic (tail), and Close writes what is still buffered.
func TestAccessLogFlushes(t *testing.T) {
	path := t.TempDir() + "/a.jsonl"
	al, err := OpenAccessLog(path)
	if err != nil {
		t.Fatal(err)
	}
	size := func() int64 { s, _ := os.Stat(path); return s.Size() }
	al.Write(AccessEntry{Path: "/one"})
	for end := time.Now().Add(5 * time.Second); size() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("line never flushed")
		}
	}
	n := size()
	al.Write(AccessEntry{Path: "/two"})
	al.Close()
	if size() <= n {
		t.Fatal("Close did not flush")
	}
}
