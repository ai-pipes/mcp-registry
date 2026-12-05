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
	// remaining lock in seconds when it is not. lockedNow is true only for the hit that locked the
	// key (not for the hits refused while it stays locked).
	Hit(key string) (allowed bool, retryAfterSec int, lockedNow bool)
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

// UpsertedUser is what UserRepository.UpsertFromLogin stored: the row, and whether the upsert
// inserted it (false: it updated an existing person).
type UpsertedUser struct {
	User     domain.User
	Inserted bool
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

// AuditFor builds the audit records of a write from what the write stored (kernel.AuditFor: the
// repository calls it inside the write's transaction, after the write, and appends what it returns
// there with auditlog.Append; not called when nothing was stored).
type AuditFor[T any] = kernel.AuditFor[T]

// Every method below that changes state takes the audit records of the change (a slice, or an
// AuditFor when they name what the store assigns) and writes them in the transaction of the
// change; a failed audit insert rolls the change back and is the method's error. A use case that
// writes never calls kernel.AuditLog.Record for that write.

// UserRepository stores people and service accounts.
type UserRepository interface {
	FindByID(ctx context.Context, id string) (*domain.User, error)
	FindBySub(ctx context.Context, sub string) (*domain.User, error)
	// UpsertFromLogin creates the person or refreshes name, email, groups and role; it never
	// touches Disabled, and it never changes a service account: that sub is a
	// domain.CodeServiceAccount refusal. On insert CreatedAt and LastLoginAt both get At; on update LastLoginAt does.
	// It clears AccessSuspendedAt in the same statement, so a sign-in lifts a suspension with no window.
	// audit is called with the stored row and whether it was inserted (not for the
	// service_account refusal).
	UpsertFromLogin(ctx context.Context, in UpsertLogin, audit AuditFor[UpsertedUser]) (UpsertedUser, error)
	// CreateServiceAccount stores a service account (kind service, role member, last login null,
	// created at At). created is false, and nothing is written, when the sub is taken (by a person
	// or by another service account); audit is called with the stored row only when it was created.
	CreateServiceAccount(ctx context.Context, in NewServiceAccount, audit AuditFor[domain.User]) (u domain.User, created bool, err error)
	// SetGroups replaces the groups of a service account; found is false, and nothing is written,
	// when id is not a service account (a person's groups come from the identity provider), the
	// audit records included.
	SetGroups(ctx context.Context, id string, groups []string, audit []kernel.AuditEntry) (found bool, err error)
	// List returns everyone ordered by creation time, then name.
	List(ctx context.Context) ([]domain.User, error)
	// SetDisabled reports whether the person exists; the audit records are written only when they
	// do. Only enabling uses it; disabling is DisableTx.
	SetDisabled(ctx context.Context, id string, disabled bool, audit []kernel.AuditEntry) (bool, error)
	// DisableTx disables the person in ONE transaction: the flag, every session and pending login
	// link deleted, every live token revoked at now (earlier revocations keep their time), and the
	// event domain.UserDisabledEvent(id, by, at) appended to the outbox, at being the store's own
	// clock (Postgres: the transaction's now(), the clock connections.created_at is written with),
	// and the audit records written. found is false, and nothing is written, when the person does
	// not exist; an error (a failed audit insert included) rolls everything back.
	DisableTx(ctx context.Context, id string, by string, now time.Time, audit []kernel.AuditEntry) (found bool, err error)
	// TouchLastLogin records a sign-in time and clears AccessSuspendedAt in the same statement, with
	// the audit records in its transaction; everything else stays as it is.
	TouchLastLogin(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) error
	// SuspendAccess sets AccessSuspendedAt to at unless it is already set; changed is false, and
	// the audit records are not written, when the person is unknown or already suspended (the
	// earlier time is kept).
	SuspendAccess(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) (changed bool, err error)
}

// TokenRepository stores API tokens.
type TokenRepository interface {
	// Insert stores t only while its owner exists and is not disabled, locking the owner row in the
	// same statement: a concurrent disable either commits first (then nil, nothing stored) or waits
	// for the insert to commit (then its revoke of the person's tokens covers this one), so no live
	// token remains on a disabled account. nil when nothing was stored (and audit is not called).
	Insert(ctx context.Context, t NewToken, audit AuditFor[TokenRecord]) (*TokenRecord, error)
	// Rotate is one transaction: it locks the owner row (as Insert does) and the owner's live tokens
	// (not revoked, expires_at after in.Now) named in.New.Name, cuts each one's expiry to
	// domain.RotationDeadline(expiresAt, in.Now, in.Grace) and inserts in.New. No live token, and an
	// owner unknown or disabled (a disabled owner has no live tokens after DisableTx anyway), store
	// nothing and answer the zero RotatedTokens (Record nil). Two concurrent rotations of one name
	// can each insert a new token, leaving two new live tokens; neither old token is extended.
	// audit is called with what the rotation stored, only when it stored a token.
	Rotate(ctx context.Context, in RotateTokens, audit AuditFor[RotatedTokens]) (RotatedTokens, error)
	FindByHash(ctx context.Context, hash string) (*TokenRecord, error)
	FindByID(ctx context.Context, id string) (*TokenRecord, error)
	// ListByUser returns the person's tokens, newest first.
	ListByUser(ctx context.Context, userID string) ([]TokenRecord, error)
	// Revoke sets RevokedAt unless it is already set; the audit records are written only when it
	// set it (a token revoked meanwhile gets no second record).
	Revoke(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) error
	// RevokeAllByUser revokes only the person's tokens that are not revoked yet: RevokedAt of
	// earlier revocations is preserved (SQL: "and revoked_at is null").
	RevokeAllByUser(ctx context.Context, userID string, at time.Time) error
	Touch(ctx context.Context, id string, at time.Time) error
}

// SessionRepository stores web sessions.
type SessionRepository interface {
	// Insert stores a new session and its audit records (the sign-in's auth.login) in one
	// transaction.
	Insert(ctx context.Context, s SessionRecord, audit []kernel.AuditEntry) error
	FindByHash(ctx context.Context, idHash string) (*SessionRecord, error)
	Touch(ctx context.Context, idHash string, at time.Time) error
	// Delete removes one session; the audit records are written only when there was one.
	Delete(ctx context.Context, idHash string, audit []kernel.AuditEntry) error
	// LogoutAll deletes every session and every pending sign-in link of the person and writes the
	// audit records, in one transaction.
	LogoutAll(ctx context.Context, userID string, audit []kernel.AuditEntry) error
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
	// Issue stores l as the person's only link: their earlier links are deleted, l inserted and the
	// audit records written, in one transaction.
	Issue(ctx context.Context, l LoginLinkRecord, audit []kernel.AuditEntry) error
	// Consume atomically removes and returns the record; nil if unknown or already consumed.
	Consume(ctx context.Context, codeHash string) (*LoginLinkRecord, error)
	// DeleteExpired deletes links with ExpiresAt <= now and returns how many.
	DeleteExpired(ctx context.Context, now time.Time) (int, error)
}

// LocalGroup is a local group as stored, with its members (by name, then id).
type LocalGroup struct {
	ID        string
	Name      string
	CreatedAt time.Time
	Members   []GroupMember // never nil
}

// GroupMember is a member of a local group: a person or a service account.
type GroupMember struct {
	ID   string
	Name string
	Kind domain.Kind
}

// MembersReplaced is what a replacement of a group's members stored: the group's name and the ids
// it added and removed (domain.MembershipChange).
type MembersReplaced struct {
	Name    string
	Added   []string
	Removed []string
}

// MemberAdded is what GroupRepository.AddMember stored: the group (created now or not) and whether
// the person was not a member yet.
type MemberAdded struct {
	GroupID string
	Name    string
	Created bool
	Added   bool
}

// GroupRepository stores local groups (identity.local_groups) and their members
// (identity.local_group_members). A user's local groups are read with the user (UserRepository).
type GroupRepository interface {
	// Create stores a group named name (already domain.LocalGroupName) created at at; created is
	// false, and nothing is written, when the name is taken.
	Create(ctx context.Context, name string, at time.Time, audit AuditFor[LocalGroup]) (g LocalGroup, created bool, err error)
	// Delete removes the group and every membership of it; found is false, and nothing is written,
	// when there is no such group. audit is called with the deleted group (no members).
	Delete(ctx context.Context, id string, audit AuditFor[LocalGroup]) (found bool, err error)
	// List returns every group with its members, by name.
	List(ctx context.Context) ([]LocalGroup, error)
	// SetMembers replaces the group's members with userIDs (no repeats) in one transaction that
	// locks the group: an unknown group is the domain error not_found `group not found`, an id of
	// userIDs that is neither a person nor a service account the domain error invalid_input
	// `members: unknown user <id>` (the first one, in the order given); either writes nothing.
	// audit is called with what changed, also when nothing did.
	SetMembers(ctx context.Context, id string, userIDs []string, audit AuditFor[MembersReplaced]) (MembersReplaced, error)
	// AddMember adds userID to the group named name, creating the group (at at) when there is none,
	// in one transaction; a member already is left as they are. audit is called with what it stored.
	AddMember(ctx context.Context, name, userID string, at time.Time, audit AuditFor[MemberAdded]) (MemberAdded, error)
	// KnownGroups is every local group's name and every group of an enabled person or service
	// account (without the reserved local: names), sorted, without repeats, at most limit.
	KnownGroups(ctx context.Context, limit int) ([]string, error)
}

// Deps is everything the identity use cases need.
type Deps struct {
	Users UserRepository
	// Groups stores the local groups.
	Groups        GroupRepository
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
	// TokenLockAuditLimiter counts auth.token_ip_locked records over all addresses (one key): past
	// domain.TokenLockAuditLimit per window a lock is not recorded. Nil records every lock.
	TokenLockAuditLimiter RateLimiter
	// Metrics counts the refusals of the limiters above (token_auth, link_login, callback_audit). Nil
	// means kernel.NoMetrics.
	Metrics kernel.Metrics
	// Audit records only what goes with no write of the use case (auth.login_failed,
	// auth.token_ip_locked); every write
	// hands its records to the repository.
	Audit kernel.AuditLog
	Clock kernel.Clock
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
