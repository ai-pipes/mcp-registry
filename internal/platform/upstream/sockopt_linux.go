//go:build linux

package upstream

import (
	"syscall"
	"time"
)

// tcpUserTimeout is TCP_USER_TIMEOUT from linux/tcp.h, 18 on every Linux architecture.
// The syscall package defines it only for some of them (arm64, not amd64).
const tcpUserTimeout = 0x12

// setUserTimeout sets the socket's TCP_USER_TIMEOUT to d (see userTimeout).
func setUserTimeout(c syscall.RawConn, d time.Duration) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout, int(d.Milliseconds()))
	}); err != nil {
		return err
	}
	return serr
}
