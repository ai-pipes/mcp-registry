// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The SCIM bearer token: TokenPrefix followed by TokenRandomBytes random bytes as unpadded
// base64url. Only its SHA-256 (hex) is stored.
const (
	TokenPrefix      = "scim_"
	TokenRandomBytes = 32
	// TokenNameMax is the longest token name, in characters.
	TokenNameMax = 100
	// LastUsedGranularity is how often a token's last use is written at most.
	LastUsedGranularity = time.Minute
)

// The codes of the token use cases' refusals (kernel.DomainError, what the CLI prints).
const (
	CodeInvalidInput = "invalid_input"
	CodeTokenExists  = "scim_token_exists" //nolint:gosec // G101: an error code, not a credential
	CodeNotFound     = "not_found"
)

// TokenName is a token's name as stored: trimmed (JavaScript trim), 1 to TokenNameMax characters.
func TokenName(raw string) (string, error) {
	name := kernel.JSTrim(raw)
	if n := utf8.RuneCountInString(name); n == 0 || n > TokenNameMax {
		return "", kernel.NewDomainError(CodeInvalidInput, fmt.Sprintf("SCIM token name must be 1 to %d characters", TokenNameMax))
	}
	return name, nil
}

// NewTokenValue is the token for its random part.
func NewTokenValue(randomPart string) string { return TokenPrefix + randomPart }

// IsToken reports whether a bearer value has the SCIM token's prefix (the shape, not its validity).
func IsToken(value string) bool { return strings.HasPrefix(value, TokenPrefix) }

// ShouldTouchLastUsed reports whether a use at now is written as the token's last use: the first
// use, or one LastUsedGranularity or more after the stored one.
func ShouldTouchLastUsed(lastUsedAt *time.Time, now time.Time) bool {
	return lastUsedAt == nil || now.Sub(*lastUsedAt) >= LastUsedGranularity
}

// ErrTokenNameTaken refuses a new token whose name another token (live or revoked) has.
func ErrTokenNameTaken(name string) error {
	return kernel.NewDomainError(CodeTokenExists, fmt.Sprintf("a SCIM token named %q already exists", name))
}

// ErrNoLiveToken refuses to revoke a name that has no live token.
func ErrNoLiveToken(name string) error {
	return kernel.NewDomainError(CodeNotFound, fmt.Sprintf("no live SCIM token named %q", name))
}

// Unauthorized is the 401 of /scim/v2 for a missing or refused credential.
func Unauthorized(detail string) Error { return Error{Status: 401, Detail: detail} }

// TooManyAttempts is the 429 of a client address the failure limiter locked out, retrying after
// retryAfterSec seconds (at least one).
func TooManyAttempts(retryAfterSec int) Error {
	return Error{Status: 429, Detail: "too many failed attempts", RetryAfterSec: max(retryAfterSec, 1)}
}
