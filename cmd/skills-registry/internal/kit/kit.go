// Package kit holds the few helpers every package of the client CLI shares, so that none of them
// keeps a private copy that could drift: the TypeScript CLI's JSON bytes, the slug rule, zod's
// integer ceiling, the sha256 of a file, and the one write policy for files on the user's disk
// (fs.go). It imports nothing of the CLI, so any package may import it.
package kit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
)

// MaxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER: the largest integer zod's
// int().positive() accepted in the TypeScript CLI's files and limits.
const MaxSafeInteger = 1<<53 - 1

// slugPattern is the registry's slug rule (kebab-case; the length is the registry's to judge).
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// IsSlug reports whether s is a kebab-case slug, safe as a file or directory name.
func IsSlug(s string) bool { return slugPattern.MatchString(s) }

// SHA256Hex is the lower-case hex SHA-256 of b.
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// EncodeJSON is JSON.stringify(v, null, 2) + "\n": a 2-space indent and no HTML escaping, the
// TypeScript CLI's bytes.
func EncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
