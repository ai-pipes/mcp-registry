package app

import (
	"context"
	"net/url"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// Lookups return (nil, nil) when nothing matches; an error means the store failed.

// OIDCAuthorizationInput is what the provider needs to build an authorization URL (Code + PKCE S256).
// State and nonce are secrets of the attempt (kernel.Secret); the challenge is public.
type OIDCAuthorizationInput struct {
	State         kernel.Secret
	CodeChallenge string
	Nonce         kernel.Secret
}

// OIDCExchangeInput is a callback's code with the secrets of the attempt it belongs to, each a
// kernel.Secret.
type OIDCExchangeInput struct {
	Code         kernel.Secret
	CodeVerifier kernel.Secret
	Nonce        kernel.Secret
	// Iss is the iss parameter of the callback when the provider sent one (RFC 9207); nil otherwise.
	Iss *string
}

// OIDCProvider talks to the identity provider: Authorization Code + PKCE. Both methods return a
// *domain.Error with code idp_unavailable while the provider cannot be reached; the server itself,
// /mcp and token auth never wait for it. Any other error means the exchange was rejected.
type OIDCProvider interface {
	AuthorizationURL(ctx context.Context, in OIDCAuthorizationInput) (*url.URL, error)
	// Exchange trades the code for tokens, checks the ID token (signature, nonce) and returns the claims.
	Exchange(ctx context.Context, in OIDCExchangeInput) (domain.OIDCClaims, error)
}

// RateLimiter counts failures per key (a client IP).
type RateLimiter interface {
	// Hit counts one failure and says whether the key is still allowed; retryAfterSec is the
	// remaining lock in seconds when it is not.
	Hit(key string) (allowed bool, retryAfterSec int)
	// Check does not count: is the key currently locked out?
	Check(key string) (allowed bool, retryAfterSec int)
}

// Hasher is SHA-256 behind a port (crypto lives in infrastructure).
type Hasher interface {
	// Hex is the lower-case hex SHA-256 of a UTF-8 string.
	Hex(s string) string
	// Base64URL is the unpadded base64url SHA-256 of a UTF-8 string (the PKCE S256 challenge).
	Base64URL(s string) string
	// Equal compares two strings in constant time.
	Equal(a, b string) bool
}

// Random is the source of secrets.
type Random interface {
	// Base64URL is nBytes random bytes as an unpadded base64url string.
	Base64URL(nBytes int) (string, error)
}

// TokenRecord is a stored API token; only its hash is kept.
type TokenRecord struct {
	ID         string
	UserID     string
	Name       string
	Prefix     string
	Hash       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
	// RevokedReason is "upgrade" for a token the upgrade to 2.2 revoked, else nil.
	RevokedReason *string
	ExpiresAt     time.Time
}

// NewToken is a token about to be stored.
type NewToken struct {
	UserID    string
	Name      string
	Prefix    string
	Hash      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// RotateTokens is a rotation: the new token (its owner and name select the tokens it replaces),
// the time the rotation runs at and the window the replaced tokens keep working.
type RotateTokens struct {
	New   NewToken
	Now   time.Time
	Grace time.Duration
}

// RotatedTokens is what a rotation stored: the new token (nil: nothing stored), how many tokens it
// replaced and the latest time one of them stops working.
type RotatedTokens struct {
	Record   *TokenRecord
	Replaced int
	OldUntil time.Time
}

// SessionRecord is a stored web session, keyed by the SHA-256 of its id.
type SessionRecord struct {
	IDHash     string
	UserID     string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// PendingLogin is a started, not yet completed OIDC login. One-time: Consume removes it. Its state,
// verifier and nonce are kernel.Secret.
type PendingLogin struct {
	State        kernel.Secret
	CodeVerifier kernel.Secret
	Nonce        kernel.Secret
	ReturnTo     string
	ExpiresAt    time.Time
}

// LoginLinkRecord is a one-time sign-in link. Only the SHA-256 of the code is stored.
type LoginLinkRecord struct {
	CodeHash  string
	UserID    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// UpsertLogin is the input of UserRepository.UpsertFromLogin.
type UpsertLogin struct {
	Claims domain.OIDCClaims
	Role   domain.Role
	At     time.Time
}

// NewServiceAccount is a service account about to be stored: role member, never signed in.
type NewServiceAccount struct {
	Sub    string
	Name   string
	Groups []string
	// OwnerID is the admin who creates it in the web UI; nil from the CLI.
	OwnerID *string
	At      time.Time
}

// UserRepository stores people and service accounts.
type UserRepository interface {
	FindByID(ctx context.Context, id string) (*domain.User, error)
	FindBySub(ctx context.Context, sub string) (*domain.User, error)
	// UpsertFromLogin creates the person or refreshes name, email, groups and role; it never
	// touches Disabled, and it never changes a service account: that sub is a
	// domain.CodeServiceAccount refusal. On insert CreatedAt and LastLoginAt both get At; on update LastLoginAt does.
	// It clears AccessSuspendedAt in the same statement, so a sign-in lifts a suspension with no window.
	UpsertFromLogin(ctx context.Context, in UpsertLogin) (domain.User, error)
	// CreateServiceAccount stores a service account (kind service, role member, last login null,
	// created at At). created is false, and nothing is written, when the sub is taken (by a person
	// or by another service account).
	CreateServiceAccount(ctx context.Context, in NewServiceAccount) (u domain.User, created bool, err error)
	// SetGroups replaces the groups of a service account; found is false, and nothing is written,
	// when id is not a service account (a person's groups come from the identity provider).
	SetGroups(ctx context.Context, id string, groups []string) (found bool, err error)
	// List returns everyone ordered by creation time, then name.
	List(ctx context.Context) ([]domain.User, error)
	// SetDisabled reports whether the person exists. Only enabling uses it; disabling is DisableTx.
	SetDisabled(ctx context.Context, id string, disabled bool) (bool, error)
	// DisableTx disables the person in ONE transaction: the flag, every session and pending login
	// link deleted, every live token revoked at now (earlier revocations keep their time), and the
	// event domain.UserDisabledEvent(id, by, at) appended to the outbox, at being the store's own
	// clock (Postgres: the transaction's now(), the clock connections.created_at is written with). found is false, and
	// nothing is written, when the person does not exist; an error rolls everything back.
	DisableTx(ctx context.Context, id string, by string, now time.Time) (found bool, err error)
	// TouchLastLogin records a sign-in time and clears AccessSuspendedAt in the same statement;
	// everything else stays as it is.
	TouchLastLogin(ctx context.Context, id string, at time.Time) error
	// SuspendAccess sets AccessSuspendedAt to at unless it is already set; changed is false when the
	// person is unknown or already suspended (the earlier time is kept).
	SuspendAccess(ctx context.Context, id string, at time.Time) (changed bool, err error)
}

// TokenRepository stores API tokens.
type TokenRepository interface {
	// Insert stores t only while its owner exists and is not disabled, locking the owner row in the
	// same statement: a concurrent disable either commits first (then nil, nothing stored) or waits
	// for the insert to commit (then its revoke of the person's tokens covers this one), so no live
	// token remains on a disabled account. nil when nothing was stored.
	Insert(ctx context.Context, t NewToken) (*TokenRecord, error)
	// Rotate is one transaction: it locks the owner row (as Insert does) and the owner's live tokens
	// (not revoked, expires_at after in.Now) named in.New.Name, cuts each one's expiry to
	// domain.RotationDeadline(expiresAt, in.Now, in.Grace) and inserts in.New. No live token, and an
	// owner unknown or disabled (a disabled owner has no live tokens after DisableTx anyway), store
	// nothing and answer the zero RotatedTokens (Record nil). Two concurrent rotations of one name
	// can each insert a new token, leaving two new live tokens; neither old token is extended.
	Rotate(ctx context.Context, in RotateTokens) (RotatedTokens, error)
	FindByHash(ctx context.Context, hash string) (*TokenRecord, error)
	FindByID(ctx context.Context, id string) (*TokenRecord, error)
	// ListByUser returns the person's tokens, newest first.
	ListByUser(ctx context.Context, userID string) ([]TokenRecord, error)
	// Revoke sets RevokedAt unless it is already set.
	Revoke(ctx context.Context, id string, at time.Time) error
	// RevokeAllByUser revokes only the person's tokens that are not revoked yet: RevokedAt of
	// earlier revocations is preserved (SQL: "and revoked_at is null").
	RevokeAllByUser(ctx context.Context, userID string, at time.Time) error
	Touch(ctx context.Context, id string, at time.Time) error
}

// SessionRepository stores web sessions.
type SessionRepository interface {
	Insert(ctx context.Context, s SessionRecord) error
	FindByHash(ctx context.Context, idHash string) (*SessionRecord, error)
	Touch(ctx context.Context, idHash string, at time.Time) error
	Delete(ctx context.Context, idHash string) error
	DeleteByUser(ctx context.Context, userID string) error
	// DeleteDead deletes every session past either cutoff and returns how many.
	DeleteDead(ctx context.Context, c domain.SessionCutoffs) (int, error)
}

// PendingLoginRepository stores started OIDC logins.
type PendingLoginRepository interface {
	Insert(ctx context.Context, p PendingLogin) error
	// Consume atomically removes and returns the record; nil if unknown or already consumed.
	Consume(ctx context.Context, state string) (*PendingLogin, error)
}

// LoginLinkRepository stores one-time sign-in links.
type LoginLinkRepository interface {
	Insert(ctx context.Context, l LoginLinkRecord) error
	// Consume atomically removes and returns the record; nil if unknown or already consumed.
	Consume(ctx context.Context, codeHash string) (*LoginLinkRecord, error)
	DeleteByUser(ctx context.Context, userID string) error
	// DeleteExpired deletes links with ExpiresAt <= now and returns how many.
	DeleteExpired(ctx context.Context, now time.Time) (int, error)
}

// Deps is everything the identity use cases need.
type Deps struct {
	Users         UserRepository
	Tokens        TokenRepository
	Sessions      SessionRepository
	PendingLogins PendingLoginRepository
	LoginLinks    LoginLinkRepository
	OIDC          OIDCProvider
	Policy        domain.GroupPolicy
	Hasher        Hasher
	Random        Random
	TokenLimiter  RateLimiter
	LinkLimiter   RateLimiter
	// CallbackLimiter counts failed OIDC code exchanges per client IP; it only decides whether to audit one.
	CallbackLimiter RateLimiter
	Audit           kernel.AuditLog
	Clock           kernel.Clock
	// TokenMaxDays is the longest lifetime of a new API token (API_TOKEN_MAX_DAYS) and the default one.
	TokenMaxDays int
	// MaxLoginAge is OIDC_MAX_LOGIN_AGE_DAYS as a duration: tokens of a person whose last sign-in is
	// older are refused. 0 switches the rule off.
	MaxLoginAge time.Duration
	// TokensURL is the web page where people create tokens (<PUBLIC_URL>/tokens), named in refusals.
	TokensURL string
	// LinksDisabled is LOGIN_LINKS=off: no link is issued or redeemed.
	LinksDisabled bool
	// SessionPolicy is the session lifetime; the zero value means domain.DefaultSessionPolicy.
	SessionPolicy domain.SessionPolicy
}

// sessionPolicy is the policy in force: the configured one, or the default when either limit is
// unset (a zero limit would end every session at once).
func (d Deps) sessionPolicy() domain.SessionPolicy {
	if d.SessionPolicy.Idle <= 0 || d.SessionPolicy.Absolute <= 0 {
		return domain.DefaultSessionPolicy
	}
	return d.SessionPolicy
}

func ptr[T any](v T) *T { return &v }
