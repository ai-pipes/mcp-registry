//go:build !linux

package upstream

import (
	"syscall"
	"time"
)

// setUserTimeout does nothing: TCP_USER_TIMEOUT is Linux's (the image runs on Linux). Elsewhere a
// request on a silently dropped connection is bounded only by the call's timeout.
func setUserTimeout(syscall.RawConn, time.Duration) error { return nil }
