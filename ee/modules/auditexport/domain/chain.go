// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

// MAC is the keyed hash of the chain: HMAC-SHA256(key, prev || data), 32 bytes. The infra
// implements it; the domain holds no cryptography.
type MAC interface {
	Sum(prev []byte, data []byte) []byte
}

// ZeroHash is the predecessor of the first record of a chain.
var ZeroHash = make([]byte, 32)

// NextHash is the hash of r after prev.
func NextHash(m MAC, prev []byte, r Record) []byte {
	return m.Sum(prev, Canonical(r))
}
