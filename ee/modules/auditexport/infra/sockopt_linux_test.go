// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build linux

package infra

import (
	"syscall"
	"testing"
)

// The option is really on the syslog socket, tcp:// and tls:// alike: read back with getsockopt,
// in milliseconds.
func TestTheSyslogSocketCarriesTheUserTimeout(t *testing.T) {
	for _, plain := range []bool{true, false} {
		rc, err := dialSyslogLocal(t, plain).SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var got int
		var gerr error
		if err := rc.Control(func(fd uintptr) {
			got, gerr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout)
		}); err != nil {
			t.Fatal(err)
		}
		if gerr != nil || got != int(SyslogUserTimeout.Milliseconds()) {
			t.Fatalf("plain %v: TCP_USER_TIMEOUT = %d ms (%v)", plain, got, gerr)
		}
	}
}
