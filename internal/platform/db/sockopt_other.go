//go:build !linux

package db

import (
	"syscall"
	"time"
)

// setUserTimeout does nothing: TCP_USER_TIMEOUT is Linux's (the image runs on Linux).
func setUserTimeout(syscall.RawConn, time.Duration) error { return nil }
