// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The audit actions of the token use cases.
const (
	ActionTokenCreate = "scim.token_create" //nolint:gosec // G101: an audit action name, not a credential
	ActionTokenRevoke = "scim.token_revoke" //nolint:gosec // G101: an audit action name, not a credential
)

// TokenSummary is what an operator sees of a token: never its value or hash.
type TokenSummary struct {
	ID         string
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// Caller is the SCIM client a request authenticated as: the token's id and name.
type Caller struct {
	TokenID string
	Name    string
}

// tokenAudit is the record of a token write: no actor (the operator at the CLI), the token as the
// target and its name. The value never appears in it.
func tokenAudit(action string) kernel.AuditFor[TokenRecord] {
	return func(stored TokenRecord) []kernel.AuditEntry {
		id := stored.ID
		return []kernel.AuditEntry{{Action: action, Target: &id, Meta: map[string]any{"name": stored.Name}}}
	}
}

// CreateToken issues a SCIM token named name: scim_ followed by 32 random bytes as base64url. Only
// its SHA-256 is stored, with the audit record scim.token_create in the same transaction; the
// value is returned once and never kept. A name a live token has is refused (scim_token_exists);
// a revoked token's name may be used again.
func CreateToken(ctx context.Context, d Deps, name string) (kernel.Secret, error) {
	name, err := domain.TokenName(name)
	if err != nil {
		return kernel.Secret{}, err
	}
	random, err := d.Random.Base64URL(domain.TokenRandomBytes)
	if err != nil {
		return kernel.Secret{}, err
	}
	value := domain.NewTokenValue(random)
	stored, err := d.Tokens.Insert(ctx, name, d.Hasher.Hex(value), tokenAudit(ActionTokenCreate))
	if err != nil {
		return kernel.Secret{}, err
	}
	if stored == nil {
		return kernel.Secret{}, domain.ErrTokenNameTaken(name)
	}
	return kernel.NewSecret(value), nil
}

// ListTokens is every token, live and revoked, by name.
func ListTokens(ctx context.Context, d Deps) ([]TokenSummary, error) {
	rows, err := d.Tokens.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TokenSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, TokenSummary{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt})
	}
	return out, nil
}

// RevokeToken revokes the live token named name at once, with the audit record scim.token_revoke
// in the same transaction; a name with no live token is not_found and records nothing. The row is
// kept (revoked), and the name is free for a new token.
func RevokeToken(ctx context.Context, d Deps, name string) error {
	name, err := domain.TokenName(name)
	if err != nil {
		return err
	}
	revoked, err := d.Tokens.Revoke(ctx, name, d.Clock.Now(), tokenAudit(ActionTokenRevoke))
	if err != nil {
		return err
	}
	if revoked == nil {
		return domain.ErrNoLiveToken(name)
	}
	return nil
}

// Authenticate checks the bearer value a client presented to /scim/v2 from the address ip: a live
// SCIM token is the Caller (its last use written at most once a minute). Anything else (an unknown
// or revoked scim_ value, an sk_ or oat_ token) is counted against ip by the scim_auth limiter and
// refused with a 401 domain.Error, or a 429 once the address is locked out. A store or limiter
// failure is returned as it is.
func Authenticate(ctx context.Context, d Deps, token kernel.Secret, ip string) (Caller, error) {
	value := token.Reveal()
	var rec *TokenRecord
	if domain.IsToken(value) {
		hash := d.Hasher.Hex(value)
		found, err := d.Tokens.FindByHash(ctx, hash)
		if err != nil {
			return Caller{}, err
		}
		if found != nil && found.RevokedAt == nil {
			rec = found
		}
	}
	if rec == nil {
		return Caller{}, refuse(ctx, d, ip)
	}
	if now := d.Clock.Now(); domain.ShouldTouchLastUsed(rec.LastUsedAt, now) {
		if err := d.Tokens.Touch(ctx, rec.ID, now); err != nil {
			return Caller{}, err
		}
	}
	return Caller{TokenID: rec.ID, Name: rec.Name}, nil
}

// refuse counts one failed check from ip and says how it is answered.
func refuse(ctx context.Context, d Deps, ip string) error {
	allowed, retryAfter, lockedNow, err := d.AuthLimiter.Hit(ctx, ip)
	if err != nil {
		return err
	}
	if lockedNow {
		if err := recordLockout(ctx, d, ip, retryAfter); err != nil {
			return err
		}
	}
	if !allowed {
		kernel.MetricsOr(d.Metrics).LimiterHit(kernel.LimiterSCIMAuth)
		return domain.TooManyAttempts(retryAfter)
	}
	return domain.Unauthorized("invalid token")
}

// lockAuditKey is the one key of LockAuditLimiter: the budget is the process's.
const lockAuditKey = "lockouts"

// recordLockout records that the scim_auth limiter has just locked ip out for retryAfterSec
// seconds: scim.token_ip_locked, no actor and no target, the address as the record's IP (the trail
// a brute force against /mcp leaves too, auth.token_ip_locked). Over all addresses at most what
// LockAuditLimiter lets through is recorded; past that the lock applies unrecorded. Both run on a
// context the request's cancellation does not reach, bounded at recordBound.
func recordLockout(ctx context.Context, d Deps, ip string, retryAfterSec int) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordBound)
	defer cancel()
	if d.LockAuditLimiter != nil {
		allowed, _, _, err := d.LockAuditLimiter.Hit(ctx, lockAuditKey)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}
	action, meta := domain.TokenIPLockedFact(retryAfterSec)
	return d.Audit.Record(ctx, kernel.AuditEntry{Action: action, Meta: meta, IP: ip})
}
