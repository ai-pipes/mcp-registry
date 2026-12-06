//go:build linux

package upstream

import (
	"syscall"
	"testing"
)

const setsSocketOption = true

// The option is really on the socket: read back with getsockopt, in milliseconds.
func TestADialedConnectionCarriesTheUserTimeout(t *testing.T) {
	rc, err := dialLocal(t).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got int
	var gerr error
	if err := rc.Control(func(fd uintptr) {
		got, gerr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_USER_TIMEOUT)
	}); err != nil {
		t.Fatal(err)
	}
	if gerr != nil {
		t.Fatal(gerr)
	}
	if want := int(userTimeout.Milliseconds()); got != want {
		t.Fatalf("TCP_USER_TIMEOUT = %d ms, want %d", got, want)
	}
}
