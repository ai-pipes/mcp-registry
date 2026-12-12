// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build !linux

package infra

import "testing"

// Outside Linux there is no TCP_USER_TIMEOUT: the socket is left alone and still dials.
func TestTheSyslogUserTimeoutIsANoOpOutsideLinux(t *testing.T) {
	if err := setUserTimeout(nil, SyslogUserTimeout); err != nil {
		t.Fatal(err)
	}
	for _, plain := range []bool{true, false} {
		if dialSyslogLocal(t, plain) == nil {
			t.Fatal("no connection")
		}
	}
}
