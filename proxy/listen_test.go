package main

import (
	"net"
	"strings"
	"testing"
)

func TestListenOnNamesTheAddressAndTheFix(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	addr := busy.Addr().String()

	ln, err := listenOn(addr)
	if err == nil {
		ln.Close()
		t.Fatal("listening on a taken address succeeded")
	}
	for _, want := range []string{addr, "address already in use", "-listen", "LANESHIFT_LISTEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}

	free, err := listenOn("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free.Close()
}
