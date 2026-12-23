//go:build linux

package db

import (
	"context"
	"net"
	"syscall"
	"testing"
	"time"
)

// The options are really on the socket: read back with getsockopt.
func TestTheDatabaseSocketGivesUpADeadServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	c, err := dialer(time.Second).DialContext(context.Background(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	rc, err := c.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		name       string
		option, is int
	}{
		{"TCP_USER_TIMEOUT", tcpUserTimeout, 15000},
		{"TCP_KEEPIDLE", syscall.TCP_KEEPIDLE, 5},
		{"TCP_KEEPINTVL", syscall.TCP_KEEPINTVL, 5},
		{"TCP_KEEPCNT", syscall.TCP_KEEPCNT, 3},
	} {
		var got int
		var gerr error
		if err := rc.Control(func(fd uintptr) { got, gerr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, want.option) }); err != nil {
			t.Fatal(err)
		}
		if gerr != nil || got != want.is {
			t.Errorf("%s = %d (%v), want %d", want.name, got, gerr, want.is)
		}
	}
}
