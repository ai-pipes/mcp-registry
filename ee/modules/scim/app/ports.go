// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Lookups return (nil, nil) when nothing matches; an error means the store failed.

// Hasher is SHA-256 behind a port (crypto lives in the edition's composition).
type Hasher interface {
	// Hex is the lower-case hex SHA-256 of a UTF-8 string.
	Hex(s string) string
	// Equal compares two strings in constant time.
	Equal(a, b string) bool
}

// Random is the source of secrets.
type Random interface {
	// Base64URL is n random bytes as an unpadded base64url string.
	Base64URL(n int) (string, error)
}

// FailureLimiter counts failed authentications per key (a client address).
type FailureLimiter interface {
	// Hit counts one failure and says whether the key is still allowed; retryAfterSec is the
	// remaining lock in seconds when it is not; lockedNow is true only for the hit that locked the
	// key. An error means nothing was counted.
	Hit(ctx context.Context, key string) (allowed bool, retryAfterSec int, lockedNow bool, err error)
}

// TokenRecord is a stored SCIM token: only the SHA-256 (hex) of its value is kept.
type TokenRecord struct {
	ID         string
	Name       string
	Hash       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// TokenStore keeps the SCIM tokens (ee_scim.tokens). The audit records of a write are built by
// audit from the stored row and written in the write's transaction; audit is not called when
// nothing was stored.
type TokenStore interface {
	// Insert stores a token by name and hash; a name already taken (by a live or revoked token)
	// stores nothing and returns (nil, nil).
	Insert(ctx context.Context, name, hash string, audit kernel.AuditFor[TokenRecord]) (*TokenRecord, error)
	// List is every token, live and revoked, by name.
	List(ctx context.Context) ([]TokenRecord, error)
	// Revoke marks the live token of name revoked at at; (nil, nil) when name has no live token.
	Revoke(ctx context.Context, name string, at time.Time, audit kernel.AuditFor[TokenRecord]) (*TokenRecord, error)
	// FindByHash is the token whose value hashes to hash, revoked or not.
	FindByHash(ctx context.Context, hash string) (*TokenRecord, error)
	// Touch writes a token's last use.
	Touch(ctx context.Context, id string, at time.Time) error
}

// Deps are the module's ports and settings.
type Deps struct {
	Tokens TokenStore
	Hasher Hasher
	Random Random
	// AuthLimiter counts the failed bearer checks of /scim/v2 per client address (scim_auth).
	AuthLimiter FailureLimiter
	Clock       kernel.Clock
	// Metrics may be nil (kernel.NoMetrics).
	Metrics kernel.Metrics
}
