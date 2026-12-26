//go:build integration

package pgtest

import (
	"net"
	"testing"
)

// Another program that holds a port on 127.0.0.1 alone would get the requests of a test whose
// server listens on the same port of every interface.
func TestPortHeldOnLoopbackIsNotFree(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	port := held.Addr().(*net.TCPAddr).Port
	if err := portFree(port); err == nil {
		t.Fatalf("port %d is held on 127.0.0.1 and was taken for free", port)
	}
}

func TestFreePortIsFreeOnBoth(t *testing.T) {
	port := FreePort(t)
	if err := portFree(port); err != nil {
		t.Fatalf("port %d: %v", port, err)
	}
}
