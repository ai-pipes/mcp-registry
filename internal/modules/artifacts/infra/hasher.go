package infra

import (
	"crypto/sha256"
	"encoding/hex"
)

// SHA256Hasher implements app.Hasher with crypto/sha256.
type SHA256Hasher struct{}

// SHA256 returns the lowercase hex SHA-256 of b.
func (SHA256Hasher) SHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
