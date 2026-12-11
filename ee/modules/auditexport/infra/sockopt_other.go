// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build !linux

package infra

import (
	"syscall"
	"time"
)

// setUserTimeout does nothing: TCP_USER_TIMEOUT is Linux's (the image runs on Linux).
func setUserTimeout(syscall.RawConn, time.Duration) error { return nil }
