// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strings"
	"testing"
	"time"
)

func sp(s string) *string { return &s }

// fakeMAC is a plain concatenation, enough to see what a hash depends on; the real HMAC is the
// infra's.
type fakeMAC struct{}

func (fakeMAC) Sum(prev, data []byte) []byte {
	return append(append([]byte("mac:"), prev...), data...)
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
