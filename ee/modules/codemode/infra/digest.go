// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package infra holds the Code Mode module's port implementations.
package infra

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

// DigestJSON is the lower-case hex SHA-256 of domain.Canonical(raw): equal JSON documents have the
// same digest whatever their member order, spacing or number spelling.
func DigestJSON(raw []byte) (string, error) {
	c, err := domain.Canonical(raw)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c)
	return hex.EncodeToString(sum[:]), nil
}

// Digests is the app.Digester over the functions of this package.
type Digests struct{}

// DigestJSON is DigestJSON.
func (Digests) DigestJSON(raw []byte) (string, error) { return DigestJSON(raw) }

// DigestBytes is the lower-case hex SHA-256 of b as it is.
func (Digests) DigestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
