//go:build linux

package upstream

import (
	"syscall"
	"time"
)

// setUserTimeout sets the socket's TCP_USER_TIMEOUT to d (see userTimeout).
func setUserTimeout(c syscall.RawConn, d time.Duration) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_USER_TIMEOUT, int(d.Milliseconds()))
	}); err != nil {
		return err
	}
	return serr
}
