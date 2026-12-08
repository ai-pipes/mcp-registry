// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

// Package eecrypto is the enterprise edition's cryptography behind its modules' ports (the
// modules import no crypto/*): the audit chain's HMAC-SHA256.
package eecrypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// fingerprintText is what the key's fingerprint is the HMAC of: a key is told apart by it, and
// the key never leaves the process.
const fingerprintText = "mcp-registry audit chain key v1"

// ChainMAC is the audit chain's keyed hash: HMAC-SHA256 with AUDIT_CHAIN_KEY (domain.MAC).
type ChainMAC struct {
	key kernel.SecretBytes
}

// NewChainMAC is the MAC of key.
func NewChainMAC(key kernel.SecretBytes) *ChainMAC { return &ChainMAC{key: key} }

// Sum is HMAC-SHA256(key, prev || data), 32 bytes.
func (m *ChainMAC) Sum(prev, data []byte) []byte {
	h := hmac.New(sha256.New, m.key.Reveal())
	h.Write(prev)
	h.Write(data)
	return h.Sum(nil)
}

// Fingerprint names the key without revealing it: the hex of the first 16 bytes of
// HMAC-SHA256(key, "mcp-registry audit chain key v1").
func (m *ChainMAC) Fingerprint() string {
	return hex.EncodeToString(m.Sum(nil, []byte(fingerprintText))[:16])
}
