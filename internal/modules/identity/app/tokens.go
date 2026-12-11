package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// TokenSummary is a token as listed to its owner; the hash never leaves the store.
type TokenSummary struct {
	ID         string
	Name       string
	Prefix     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
	ExpiresAt  time.Time
}

// CreatedToken is the one moment the full token value is known.
type CreatedToken struct {
	ID        string
	Token     kernel.Secret
	Prefix    string
	ExpiresAt time.Time
}

// CreateTokenInput is a token request: its name and its lifetime in days (0: TokenMaxDays).
type CreateTokenInput struct {
	Name string
	Days int
}

// CreateToken issues an sk_ token for the principal. Only its SHA-256 is stored.
func CreateToken(ctx context.Context, deps Deps, principal domain.Principal, in CreateTokenInput) (CreatedToken, error) {
	return createToken(ctx, deps, principal.UserID, principal.UserID, in, nil)
}

// createToken issues a token for ownerID with an ordinary insert and audits token.create (in the insert's transaction) with
// actorID as the actor. extraMeta is added to the audit meta (name, prefix and expiresAt are always
// there).
func createToken(ctx context.Context, deps Deps, ownerID, actorID string, in CreateTokenInput, extraMeta map[string]any) (CreatedToken, error) {
	store := func(ctx context.Context, t NewToken) (*TokenRecord, error) {
		return deps.Tokens.Insert(ctx, t, func(stored TokenRecord) []kernel.AuditEntry {
			meta := map[string]any{"name": in.Name, "prefix": t.Prefix, "expiresAt": isoMillis(t.ExpiresAt)}
			for k, v := range extraMeta {
				meta[k] = v
			}
			return []kernel.AuditEntry{{ActorID: ptr(actorID), Action: "token.create", Target: ptr(stored.ID), Meta: meta}}
		})
	}
	t, stored, err := issueToken(ctx, deps, ownerID, in, store)
	if err != nil {
		return CreatedToken{}, err
	}
	if !stored { // the owner was disabled (or removed) after the caller's checks
		return CreatedToken{}, domain.Err(domain.CodeForbidden, "account is disabled")
	}
	return t, nil
}

// issueToken is the one place a token is made: the expiry is decided, the value drawn and its hash
// handed to store for ownerID (Insert, or the rotation's transaction). stored is false when store
// wrote nothing (a nil record); the caller decides what that means and what to audit.
func issueToken(ctx context.Context, deps Deps, ownerID string, in CreateTokenInput,
	store func(context.Context, NewToken) (*TokenRecord, error),
) (t CreatedToken, stored bool, err error) {
	now := deps.Clock.Now()
	expiresAt, derr := domain.TokenExpiry(now, in.Days, deps.TokenMaxDays)
	if derr != nil {
		return CreatedToken{}, false, derr
	}
	random, err := deps.Random.Base64URL(32)
	if err != nil {
		return CreatedToken{}, false, err
	}
	token := domain.NewTokenValue(random)
	prefix := domain.TokenPrefix(token)
	record, err := store(ctx, NewToken{
		UserID:    ownerID,
		Name:      in.Name,
		Prefix:    prefix,
		Hash:      deps.Hasher.Hex(token),
		CreatedAt: now,
		ExpiresAt: expiresAt,
	})
	if err != nil || record == nil {
		return CreatedToken{}, false, err
	}
	return CreatedToken{ID: record.ID, Token: kernel.NewSecret(token), Prefix: prefix, ExpiresAt: expiresAt}, true, nil
}

// isoMillis is JavaScript's Date.toISOString: milliseconds and a Z.
func isoMillis(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ListTokens returns the principal's own tokens, newest first; never nil.
func ListTokens(ctx context.Context, deps Deps, principal domain.Principal) ([]TokenSummary, error) {
	return listTokensOf(ctx, deps, principal.UserID)
}

// ListUserTokens returns another person's tokens, as ListTokens lists one's own, for an admin;
// no person is not_found. Revoking goes through RevokeToken, which already lets an admin.
func ListUserTokens(ctx context.Context, deps Deps, principal domain.Principal, userID string) ([]TokenSummary, error) {
	if !domain.IsAdmin(principal) {
		return nil, domain.Err(domain.CodeForbidden, "admin only")
	}
	user, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, domain.Err(domain.CodeNotFound, "user not found")
	}
	return listTokensOf(ctx, deps, userID)
}

func listTokensOf(ctx context.Context, deps Deps, userID string) ([]TokenSummary, error) {
	rows, err := deps.Tokens.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]TokenSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, TokenSummary{
			ID: r.ID, Name: r.Name, Prefix: r.Prefix, CreatedAt: r.CreatedAt,
			LastUsedAt: r.LastUsedAt, RevokedAt: r.RevokedAt, ExpiresAt: r.ExpiresAt,
		})
	}
	return out, nil
}

// RevokeToken revokes a token of the principal, or of anyone for an admin; to a member another
// person's token is not_found, as an unknown one. Revoking a revoked token succeeds without a
// second audit record.
func RevokeToken(ctx context.Context, deps Deps, principal domain.Principal, id string) error {
	token, err := deps.Tokens.FindByID(ctx, id)
	if err != nil {
		return err
	}
	// Another person's token is answered as a missing one, so a member cannot probe token ids.
	if token == nil || !domain.CanRevokeToken(principal, token.UserID) {
		return domain.Err(domain.CodeNotFound, "token not found")
	}
	if token.RevokedAt != nil {
		return nil // idempotent: nothing changed, nothing to audit
	}
	return deps.Tokens.Revoke(ctx, token.ID, deps.Clock.Now(), []kernel.AuditEntry{{
		ActorID: ptr(principal.UserID),
		Action:  "token.revoke",
		Target:  ptr(token.ID),
	}})
}

// AuthenticateToken checks an sk_ token presented by client ip. Failures (wrong shape, unknown,
// compare mismatch, revoked, expired, owner gone or disabled, owner's access suspended, owner's
// last sign-in older than OIDC_MAX_LOGIN_AGE_DAYS) and only those are counted per ip: while the
// ip is within its budget the answer is invalid_token (or the refusal with its description),
// afterwards rate_limited with a retry delay. So an agent that keeps retrying a suspended or
// login-too-old token from one address uses up that address's budget too. A genuinely valid
// token is still accepted from a locked-out ip, since guessing 256 bits is not what the limiter
// protects against. An expired token, one the upgrade to 2.2 revoked, a suspended owner's and one
// whose owner's sign-in is too old are refused with a description (domain.RejectText,
// Error.Challenge); every other refusal is the generic invalid token. The failure that locks the
// ip out is recorded once, as auth.token_ip_locked (recordTokenIPLock).
func AuthenticateToken(ctx context.Context, deps Deps, token, ip string) (domain.Principal, error) {
	reject := func(challenge string) (domain.Principal, error) {
		return domain.Principal{}, rejectBearer(ctx, deps, ip, challenge)
	}

	if !domain.LooksLikeToken(token) {
		return reject("")
	}
	hash := deps.Hasher.Hex(token)
	record, err := deps.Tokens.FindByHash(ctx, hash)
	if err != nil {
		return domain.Principal{}, err
	}
	if record == nil || !deps.Hasher.Equal(record.Hash, hash) {
		return reject("")
	}
	// The owner first: a token of a disabled or deleted person is refused without a reason, so
	// the description never sends someone who cannot use the gateway to make a new token.
	user, err := deps.Users.FindByID(ctx, record.UserID)
	if err != nil {
		return domain.Principal{}, err
	}
	if user == nil || user.Disabled {
		return reject("")
	}
	now := deps.Clock.Now()
	state := domain.TokenState{RevokedAt: record.RevokedAt, RevokedReason: record.RevokedReason, ExpiresAt: record.ExpiresAt}
	if ok, reason := domain.TokenUsable(state, now); !ok {
		return reject(domain.RejectText(reason, deps.TokensURL))
	}
	// The sign-in rules hold only for people: a service account never signs in (domain.Exempt).
	if !domain.Exempt(*user) {
		if domain.IsAccessSuspended(user) {
			return reject(domain.RejectText(domain.RejectSuspended, deps.TokensURL))
		}
		if domain.LoginTooOld(user.LastLoginAt, now, deps.MaxLoginAge) {
			return reject(domain.RejectText(domain.RejectLoginTooOld, deps.TokensURL))
		}
	}
	if domain.ShouldTouchLastUsed(record.LastUsedAt, now) {
		if err := deps.Tokens.Touch(ctx, record.ID, now); err != nil {
			return domain.Principal{}, err
		}
	}
	return domain.PrincipalOf(*user, domain.ViaToken, record.ID), nil
}

// rejectBearer refuses a bearer token (sk_ or oat_) presented by ip and counts the failure with
// the TokenLimiter; challenge is the description the refusal carries ("" for the generic invalid
// token). Past the address's budget the answer is rate_limited with the delay.
func rejectBearer(ctx context.Context, deps Deps, ip, challenge string) error {
	allowed, retryAfter, lockedNow, err := deps.TokenLimiter.Hit(ctx, ip)
	if err != nil {
		return err
	}
	if lockedNow {
		if err := recordTokenIPLock(ctx, deps, ip, retryAfter); err != nil {
			return err
		}
	}
	if !allowed {
		kernel.MetricsOr(deps.Metrics).LimiterHit(kernel.LimiterTokenAuth)
		return domain.ErrRetryAfter(domain.CodeRateLimited, "too many failed attempts", retryAfter)
	}
	if challenge != "" {
		return domain.ErrTokenRefused(challenge)
	}
	return domain.Err(domain.CodeInvalidToken, "invalid token")
}

// recordTokenIPLock records that the token limiter has just locked ip out for retryAfterSec
// seconds: auth.token_ip_locked, no actor and no target (nobody is known), the address as the
// record's IP. Over all addresses at most domain.TokenLockAuditLimit locks per window are recorded
// (TokenLockAuditLimiter, one key); past that the lock applies unrecorded.
func recordTokenIPLock(ctx context.Context, deps Deps, ip string, retryAfterSec int) error {
	if deps.TokenLockAuditLimiter != nil {
		allowed, _, _, err := deps.TokenLockAuditLimiter.Hit(ctx, lockAuditKey)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
	}
	fact := domain.TokenIPLockedFact(retryAfterSec)
	return deps.Audit.Record(ctx, kernel.AuditEntry{Action: fact.Action, Meta: fact.Meta, IP: ip})
}

// lockAuditKey is the one key of TokenLockAuditLimiter: the budget is the process's.
const lockAuditKey = "lockouts"
