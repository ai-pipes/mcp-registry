// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
)

// The SCIM ports are the real SHA-256 and crypto/rand: a token's hash is the hex SHA-256 of its
// value, and 32 random bytes are 43 base64url characters.
func TestSCIMDepsUseSHA256AndCryptoRandom(t *testing.T) {
	d := scimDeps(app.Runtime{Clock: kernel.SystemClock{}, Metrics: kernel.NoMetrics}, newSCIMPool(config.Config{}, kernel.NoTracer))
	if got := d.Hasher.Hex("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("Hex = %s", got)
	}
	a, err := d.Random.Base64URL(32)
	b, _ := d.Random.Base64URL(32)
	if err != nil || len(a) != 43 || a == b {
		t.Errorf("Base64URL = %q %q %v", a, b, err)
	}
	if d.Tokens == nil || d.AuthLimiter == nil || d.LockAuditLimiter == nil || d.Clock == nil || d.Metrics == nil {
		t.Errorf("deps %+v", d)
	}
}
