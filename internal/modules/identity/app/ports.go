package app

import (
	"context"
	"errors"
	"fmt"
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
	// FreshLogin asks the provider to sign the person in again (max_age=0 and prompt=login).
	FreshLogin bool
}

// OIDCIdentity is a finished sign-in with what the bridge needs of it. IDToken is exchanged once and
// never kept. AuthTime is the ID token's auth_time: the zero time when it has none (never Unix 0).
// IssuedAt is its iat. AuthTimeUnreadable is that the token has an auth_time that is not a number
// (AuthTime is zero then).
type OIDCIdentity struct {
	Claims             domain.OIDCClaims
	IDToken            kernel.Secret
	AuthTime           time.Time
	AuthTimeUnreadable bool
	IssuedAt           time.Time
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

// OIDCProvider talks to the identity provider: Authorization Code + PKCE. All methods return a
// *domain.Error with code idp_unavailable while the provider cannot be reached; the server itself,
// /mcp and token auth never wait for it. Any other error means the exchange was rejected.
type OIDCProvider interface {
	AuthorizationURL(ctx context.Context, in OIDCAuthorizationInput) (*url.URL, error)
	// Exchange trades the code for tokens, checks the ID token (signature, nonce) and returns the claims.
	Exchange(ctx context.Context, in OIDCExchangeInput) (domain.OIDCClaims, error)
	// ExchangeIdentity is Exchange that also hands out the ID token and when the person signed in.
	ExchangeIdentity(ctx context.Context, in OIDCExchangeInput) (OIDCIdentity, error)
}

// RateLimiter counts failures per key (a client IP) by domain.LimiterRule.
type RateLimiter interface {
	// Hit counts one failure and says whether the key is still allowed; retryAfterSec is the
	// remaining lock in seconds when it is not. lockedNow is true only for the hit that locked the
	// key (not for the hits refused while it stays locked). An error means nothing was counted (a
	// shared limiter's store failed): the use case returns it.
	Hit(ctx context.Context, key string) (allowed bool, retryAfterSec int, lockedNow bool, err error)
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
	// Role is written for a person the provider's claim decides. The role of a person whose groups
	// the directory owns (domain.DirectoryOwnsGroups, with DirectoryMode) is decided by the store from their groups
	// as stored at the write (admin when AdminGroup is among them, else member:
	// domain.DirectoryRole), never from a read the caller made earlier.
	Role       domain.Role
	AdminGroup string
	At         time.Time
	// DirectoryMode is the directory mode (domain.IDPOwns): off, a directory-managed person is
	// upserted as anyone else.
	DirectoryMode bool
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

// NewManagedAgent is the service account an agent's first call token creates. Groups carry the
// ar: prefix and are sorted.
type NewManagedAgent struct {
	Sub    string
	Name   string
	Groups []string
	At     time.Time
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
	// FindByIDs reads the users of ids in one read, in no particular order; unknown ids (and ids
	// that are not UUIDs) are left out, a repeated id is read once.
	FindByIDs(ctx context.Context, ids []string) ([]domain.User, error)
	FindBySub(ctx context.Context, sub string) (*domain.User, error)
	// UpsertFromLogin creates the person or refreshes name, email, groups and role (with
	// in.DirectoryMode a directory-managed person keeps name and email, and once the directory has
	// set their groups (domain.DirectoryOwnsGroups) also groups and AccessSuspendedAt: the
	// directory's; their role is then domain.DirectoryRole of the stored groups under in.AdminGroup,
	// decided in the write); it never touches Disabled, and it never changes a service account: that
	// sub is a domain.CodeServiceAccount refusal. On insert CreatedAt and LastLoginAt both get At; on
	// update LastLoginAt does. It clears AccessSuspendedAt (not that of a person the directory owns
	// under in.DirectoryMode) in the same statement, so a sign-in lifts a suspension with no window.
	// audit is called with the stored row and whether it was inserted (not for the
	// service_account refusal).
	UpsertFromLogin(ctx context.Context, in UpsertLogin, audit AuditFor[UpsertedUser]) (UpsertedUser, error)
	// CreateServiceAccount stores a service account (kind service, role member, last login null,
	// created at At). created is false, and nothing is written, when the sub is taken (by a person
	// or by another service account); audit is called with the stored row only when it was created.
	CreateServiceAccount(ctx context.Context, in NewServiceAccount, audit AuditFor[domain.User]) (u domain.User, created bool, err error)
	// CreateManagedAgent stores a service account the agents registry manages: as
	// CreateServiceAccount with no owner and no groups of its own, EcosystemManaged and in.Groups
	// as EcosystemGroups. created is false, and nothing is written or recorded, when the sub is
	// taken.
	CreateManagedAgent(ctx context.Context, in NewManagedAgent, audit AuditFor[domain.User]) (u domain.User, created bool, err error)
	// SetEcosystemGroups marks an enabled service account managed and replaces its
	// EcosystemGroups; its own Groups stay. It returns the stored account after a write, or nil,
	// with nothing written or recorded, when there is nothing to write: id is not an enabled
	// service account, or it is already managed with these groups (another request wrote them
	// first). The caller reads the account to tell which.
	SetEcosystemGroups(ctx context.Context, id string, groups []string, audit []kernel.AuditEntry) (*domain.User, error)
	// SetGroups replaces the groups of a service account; found is false, and nothing is written,
	// when id is not a service account (a person's groups come from the identity provider), the
	// audit records included.
	SetGroups(ctx context.Context, id string, groups []string, audit []kernel.AuditEntry) (found bool, err error)
	// Rekey changes the sub of the person (kind person) whose sub is from to to, and writes the
	// audit records, in one transaction; the row id stays, so sessions, tokens and memberships
	// follow. found is false, and nothing is written, when no person holds from; a to that any row
	// holds (the unique oidc_sub) is ErrSubTaken, decided by the write itself.
	Rekey(ctx context.Context, from, to string, audit []kernel.AuditEntry) (found bool, err error)
	// List returns everyone ordered by creation time, then name.
	List(ctx context.Context) ([]domain.User, error)
	// CountEnabledPeople counts the users domain.TakesASeat counts: enabled people who
	// signed in at least once, service accounts left out.
	CountEnabledPeople(ctx context.Context) (int, error)
	// SetDisabled reports whether the person exists; the audit records are written only when they
	// do. Only enabling uses it; disabling is DisableTx. A directory-managed person gets the flag as
	// their block with directoryMode (Disabled as domain.EffectiveDisabled); without it the flag is
	// the plain one, and enabling also clears the directory's deactivation (DirectoryActive true,
	// Blocked false).
	SetDisabled(ctx context.Context, id string, disabled, directoryMode bool, audit []kernel.AuditEntry) (bool, error)
	// DisableTx disables the person in ONE transaction: the flag, every session and pending login
	// link deleted, every live token revoked at now (earlier revocations keep their time), and the
	// event domain.UserDisabledEvent(id, by, at) appended to the outbox, at being the store's own
	// clock (Postgres: the transaction's now(), the clock connections.created_at is written with),
	// and the audit records written. found is false, and nothing is written, when the person does
	// not exist; an error (a failed audit insert included) rolls everything back.
	DisableTx(ctx context.Context, id string, by string, now time.Time, audit []kernel.AuditEntry) (found bool, err error)
	// TouchLastLogin records a sign-in time and clears AccessSuspendedAt (not a directory-managed
	// person's with directoryMode: the directory lifts those) in the same statement, with the audit
	// records in its transaction; everything else stays as it is.
	TouchLastLogin(ctx context.Context, id string, at time.Time, directoryMode bool, audit []kernel.AuditEntry) error
	// SuspendAccess sets AccessSuspendedAt to at unless it is already set; changed is false, and
	// the audit records are not written, when the person is unknown or already suspended (the
	// earlier time is kept).
	SuspendAccess(ctx context.Context, id string, at time.Time, audit []kernel.AuditEntry) (changed bool, err error)
}

// ErrSubTaken is what UserRepository.Rekey answers when the new sub belongs to another row.
var ErrSubTaken = errors.New("sub taken")

// NewDirectoryPerson is a person the directory provisions (DirectoryRepository.Provision).
type NewDirectoryPerson struct {
	Sub    string
	Name   string
	Email  *string
	Active bool
	At     time.Time
}

// ProvisionedPerson is what DirectoryRepository.Provision stored: the row, and whether it created
// the person (Created) or took over an existing one not linked yet (Linked; Disabled when the
// directory's inactive flag disabled them in that write); neither when the person was linked
// already (nothing written).
type ProvisionedPerson struct {
	User     domain.User
	Created  bool
	Linked   bool
	Disabled bool
}

// DirectoryWrite is one person as a directory change leaves them: the store writes the
// directory-owned fields of After (name, email, groups, role, access_suspended_at,
// directory_active, disabled, directory_groups_set) and, when Change is domain.ActiveDisables, the rest of a disable.
type DirectoryWrite struct {
	After  domain.User
	Change domain.ActiveChange
}

// DirectoryPlan decides a directory change on the rows DirectoryRepository.Change locked: the
// writes and their audit records. An error writes nothing and is Change's error.
type DirectoryPlan func(locked []domain.User) ([]DirectoryWrite, []kernel.AuditEntry, error)

// DirectoryRepository stores the changes an identity provider makes through SCIM. Each method is
// one transaction with its audit records.
type DirectoryRepository interface {
	// Provision creates the person with in.Sub (kind person, role member, groups {}, last login
	// null, directory-managed, directory_active and disabled from in.Active, groups marked as the
	// directory's: DirectoryGroupsSet) or links the existing
	// person with that exact sub by domain.PlanDirectoryLink (directory-managed; a disabled person
	// becomes blocked, so the directory never lifts what an admin did; in.Active applied, and a link
	// that disables runs the whole disable, as Change does, under the last-admin guard: the person
	// and every active admin locked in id order, domain.CodeLastAdmin when it would leave none); a
	// person linked already is returned as stored. A service account's sub is a
	// domain.CodeServiceAccount refusal. audit is called with what was stored when it created or linked.
	Provision(ctx context.Context, in NewDirectoryPerson, audit AuditFor[ProvisionedPerson]) (ProvisionedPerson, error)
	// Change locks, in id order and for no key update, the people of ids (persons only; unknown ids and
	// service accounts are not among them) and, with guard, every active admin (enabled, unblocked,
	// not suspended), so two concurrent changes judge the last-admin guard one after the other;
	// then it calls plan with the locked rows and writes what plan returns, with its audit
	// records. A disable's tokens are revoked at now; its identity.user_disabled event has no by.
	Change(ctx context.Context, ids []string, guard bool, now time.Time, plan DirectoryPlan) error
	// SetBlocked sets or lifts an admin's block on the directory-managed person id by
	// domain.PlanBlock, with the person's row locked: a block that disables runs the whole disable
	// (sessions, links, tokens revoked at now, OAuth grants, the identity.user_disabled event with
	// by), lifting it leaves a person the directory deactivated disabled. The audit records are
	// written in the same transaction. found is false, and nothing is written, when id is not a
	// directory-managed person.
	SetBlocked(ctx context.Context, id string, blocked bool, by string, now time.Time, audit []kernel.AuditEntry) (found bool, err error)
	// Unlink drops the directory's mark of the person id in one statement: not directory-managed,
	// not blocked, directory_active true, DirectoryGroupsSet false, Disabled as it is (the state folds into the ordinary
	// flag), with the audit records in its transaction. found is false, and nothing is written, when
	// id is not a directory-managed person.
	Unlink(ctx context.Context, id string, audit []kernel.AuditEntry) (found bool, err error)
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

// OAuthClient is a dynamically registered MCP client (RFC 7591): a public client, no secret.
type OAuthClient struct {
	ID           string
	Name         string
	ClientURI    string // empty: none
	RedirectURIs []string
	// ApplicationType is native or web (RFC 7591 / OpenID Connect registration).
	ApplicationType string
	CreatedAt       time.Time
	// LastGrantedAt is the last time a person allowed it; nil: never (Prune removes it after
	// domain.UnusedClientTTL).
	LastGrantedAt *time.Time
	// MetadataURL is set for a client known by its client ID metadata document: its client_id is
	// that URL, never ID. "" for a dynamically registered client.
	MetadataURL string
	// MetadataFetchedAt and MetadataMaxAge are when the document was last fetched and how long it
	// stays fresh (domain.MetadataMaxAge); zero for a registered client.
	MetadataFetchedAt time.Time
	MetadataMaxAge    time.Duration
}

// ExternalID is the client_id the client presents: its metadata URL, else its id.
func (c OAuthClient) ExternalID() string {
	if c.MetadataURL != "" {
		return c.MetadataURL
	}
	return c.ID
}

// FetchedMetadata is a client ID metadata document as fetched: its body and Cache-Control header.
type FetchedMetadata struct {
	Body         []byte
	CacheControl string
}

// Logger is where the module writes the operator-facing records it does not return (an unusable
// client metadata document). *slog.Logger satisfies it.
type Logger interface {
	Warn(msg string, args ...any)
	Debug(msg string, args ...any)
}

// FetchError is a failed fetch of a metadata document; Reason is a label (denied_address, timeout,
// status, content_type, too_large, transport), never the URL, an address or the body.
type FetchError struct{ Reason string }

func (e FetchError) Error() string { return "client metadata fetch failed: " + e.Reason }

// ClientMetadataFetcher fetches a client ID metadata document (identity's only outbound call to an
// address an anonymous caller names): never to a private address, no proxy, no redirects, bounded
// in time and size. Any failure is an error.
type ClientMetadataFetcher interface {
	Fetch(ctx context.Context, url string) (FetchedMetadata, error)
}

// OAuthRequest is a started authorization (/oauth/authorize) waiting for the person's decision,
// keyed by the SHA-256 of its random id. State is the client's own value, echoed back (unset: the
// client sent none); the code challenge is public.
type OAuthRequest struct {
	ClientID      string
	RedirectURI   string
	State         kernel.Secret
	CodeChallenge string
	Scope         string
	Resource      string
	ExpiresAt     time.Time
}

// OAuthCode is an issued authorization code, keyed by its SHA-256 (the value itself is never
// stored): the request's fields and the person who allowed it.
type OAuthCode struct {
	Hash          string
	ClientID      string
	UserID        string
	RedirectURI   string
	CodeChallenge string
	Scope         string
	Resource      string
	ExpiresAt     time.Time
}

// OAuthGrant is a chain of tokens one person gave one client: started by redeeming a code, extended
// by every refresh, ended by revocation (RevokedAt set).
type OAuthGrant struct {
	ID        string
	UserID    string
	ClientID  string
	Scope     string
	Resource  string
	StartedAt time.Time
	RevokedAt *time.Time
}

// TokenPair is an access and a refresh token about to be stored: the values (handed to the client,
// never stored) and their SHA-256 hex hashes (stored). The refresh token lives as long as its chain.
type TokenPair struct {
	Access          kernel.Secret
	Refresh         kernel.Secret
	AccessHash      string
	RefreshHash     string
	AccessExpiresAt time.Time
}

// RefreshRow is what the store knows about a presented refresh token: the token's use and its
// chain (RevokedAt is the chain's).
type RefreshRow struct {
	GrantID   string
	UserID    string
	ClientID  string
	Scope     string
	Resource  string
	StartedAt time.Time
	UsedAt    *time.Time
	RevokedAt *time.Time
}

// RefreshOutcome is what OAuthStore.Refresh did: the verdict ("" when no such refresh token
// exists), the chain as it is after the refresh, and the new pair (only for domain.RefreshRotate).
type RefreshOutcome struct {
	Verdict domain.RefreshVerdict
	Grant   OAuthGrant
	Pair    *TokenPair
}

// AccessRow is a stored access token with its chain. StartedAt is the chain's start, judged
// against the maximum session (domain.ChainTooOld).
type AccessRow struct {
	GrantID      string
	UserID       string
	Resource     string
	ExpiresAt    time.Time
	StartedAt    time.Time
	GrantRevoked bool
	// ClientID and ClientName are the chain's client (domain.MCPClient).
	ClientID, ClientName string
}

// GrantSummary is a live chain as the person's Tokens page lists it. LastUsedAt is the last refresh
// of the chain, its start when it was never refreshed.
type GrantSummary struct {
	ID         string
	ClientName string
	ClientURI  string
	StartedAt  time.Time
	LastUsedAt time.Time
}

// OAuthStore stores the OAuth authorization server's state (identity.oauth_*). Token and code
// values never reach it, only their hashes. Each write takes its audit records and writes them in
// its own transaction (a failed audit insert rolls the write back and is its error).
type OAuthStore interface {
	// RegisterClient stores a registered client and returns its id.
	RegisterClient(ctx context.Context, c domain.ClientRegistration) (clientID string, err error)
	// FindClient returns nil for an unknown (or malformed) id. It finds a metadata-document client
	// by its id too: callers that read a client_id from outside refuse one (registeredClient).
	FindClient(ctx context.Context, id string) (*OAuthClient, error)
	// FindClientByMetadataURL returns the client of a metadata document URL; nil when none.
	FindClientByMetadataURL(ctx context.Context, url string) (*OAuthClient, error)
	// UpsertMetadataClient stores a fetched document's client under its URL: a new row, or the
	// row of that URL with its name, client URI, redirect URIs and fetch time replaced (its id kept).
	UpsertMetadataClient(ctx context.Context, url string, reg domain.ClientRegistration, fetchedAt time.Time, maxAge time.Duration) (*OAuthClient, error)
	// SaveRequest stores a started authorization under the SHA-256 of its id and, in the same
	// statement, deletes the requests expired at now (never an unexpired one), so anonymous starts
	// leave at most the starts of one AuthRequestTTL behind.
	SaveRequest(ctx context.Context, idHash string, r OAuthRequest, now time.Time) error
	// FindRequest returns the request while it has not expired at now; nil otherwise.
	FindRequest(ctx context.Context, idHash string, now time.Time) (*OAuthRequest, error)
	// Decide consumes the request; allow=true also stores the code and stamps last_granted_at.
	// It reports false, and writes nothing (no audit either), when the request is gone (decided
	// already, or pruned) or expired at now. code is required when allow is true.
	Decide(ctx context.Context, idHash string, now time.Time, allow bool, code *OAuthCode, audit []kernel.AuditEntry) (bool, error)
	// Redeem consumes the code and creates the grant with its first token pair, one transaction.
	// A code is strictly one-time: whatever the outcome, the code is consumed (of two concurrent
	// redemptions exactly one gets it, the other nil). nil, and no grant, when the code is unknown
	// or already redeemed; an expired code, or one whose person is gone or disabled, creates nothing
	// (nil). issue gets the code (to check client, redirect URI and PKCE) and makes the pair; its
	// error creates nothing, still consumes the code and is Redeem's error. A failure of the store
	// itself rolls back (the code stays). audit is called with the stored grant.
	Redeem(ctx context.Context, codeHash string, now time.Time, issue func(OAuthCode) (TokenPair, error), audit kernel.AuditFor[OAuthGrant]) (*OAuthGrant, error)
	// Refresh locks the refresh row for update, judges it with judge, and rotates or revokes the chain.
	// The chain row is locked first, then the token row, so two refreshes of one token run one after
	// the other and the second sees the first's used_at. By verdict: RefreshRotate marks the token
	// used at now and stores the pair issue makes (an error from issue rolls back and is returned);
	// RefreshReused and RefreshChainTooOld revoke the chain at now (its access tokens are deleted:
	// FindAccess finds none of them); RefreshRevoked and RefreshExpired write nothing. audit is
	// called with the outcome whenever something was written. An unknown token (or an access
	// token's hash) answers the zero outcome (Verdict ""): judge and audit are not called.
	Refresh(ctx context.Context, refreshHash string, now time.Time, judge func(RefreshRow) domain.RefreshVerdict, issue func() (TokenPair, error), audit kernel.AuditFor[RefreshOutcome]) (RefreshOutcome, error)
	// FindAccess returns the access token with its chain; nil when unknown (a refresh token's hash
	// included) or its chain was revoked (revoking deletes the chain's access tokens).
	FindAccess(ctx context.Context, accessHash string) (*AccessRow, error)
	// RevokeByToken revokes the chain of the token (access or refresh) when it belongs to clientID
	// (RFC 7009); an unknown token, another client's or an already revoked chain writes nothing.
	// audit is called with the revoked chain.
	RevokeByToken(ctx context.Context, tokenHash, clientID string, audit kernel.AuditFor[OAuthGrant]) error
	// ListGrants returns the person's live chains, newest first: not revoked and started after
	// now - maxSession (no age limit when maxSession <= 0).
	ListGrants(ctx context.Context, userID string, now time.Time, maxSession time.Duration) ([]GrantSummary, error)
	// RevokeGrant revokes one live chain of the person; false, and nothing written (no audit
	// either), when there is no such live chain of theirs.
	RevokeGrant(ctx context.Context, userID, grantID string, audit []kernel.AuditEntry) (bool, error)
	// Prune deletes, in batches: expired requests, codes and access tokens, chains revoked or
	// started at or before now - maxSession (with their tokens; no age limit when maxSession <= 0),
	// and clients never granted that were registered domain.UnusedClientTTL or more before now.
	Prune(ctx context.Context, now time.Time, maxSession time.Duration) error
}

// CallTokenVerifier checks a call token of the configured agents registry (adapter:
// infra.CallTokenVerifier): compact JWS, alg EdDSA, typ at+jwt, signature by a key of the
// registry's JWKS, iss and aud as configured. It returns the claims without judging them further.
type CallTokenVerifier interface {
	Verify(ctx context.Context, raw string) (domain.CallTokenClaims, error)
}

// The refusals of CallTokenVerifier.
var (
	// ErrCallTokenInvalid is anything wrong with the token itself, iss and aud included.
	ErrCallTokenInvalid = errors.New("call token invalid")
	// ErrCallTokenUnavailable is that the JWKS could not be fetched.
	ErrCallTokenUnavailable = errors.New("call token keys unavailable")
)

// SectionPublisher replaces the sections of this gateway's resource in the agents registry, as that
// resource (adapter: infra.ResourcePublisher).
type SectionPublisher interface {
	PublishSections(ctx context.Context, c ResourceCredentials, sections []Section) error
}

// EcosystemSnapshot is what the gateway trusts at the moment: the link to the agents registry or
// the CALL_TOKEN_* variables.
type EcosystemSnapshot struct {
	// Configured is false when call tokens were never configured: a value is refused and counted.
	Configured bool
	// Verifier is nil when !Configured or the link is not usable.
	Verifier CallTokenVerifier
	// ResourceName is the name of this gateway's resource in the registry: a call token's scope
	// names its sections under it.
	ResourceName string
	Link         domain.LinkView
	// Resource is nil without a resource key: no feed, no publication.
	Resource *ResourceCredentials
	// KeyUnreadable is that the link's stored key cannot be opened. Such a link is not usable
	// (no Verifier): without the key the feed cannot be read, and revocations would go unseen.
	KeyUnreadable bool
	// ConfigurationMismatch is that the CALL_TOKEN_* variables are set and the stored row is not the
	// one they store: a link made with a link string, or other values of the variables. Nothing is trusted then (no Verifier, no Resource): the feed that is
	// read is not that of what this process would accept.
	ConfigurationMismatch bool
}

// EcosystemTrust tells what the gateway trusts (adapter: infra.EcosystemTrust). An error means that
// it cannot be told; the snapshot beside it says only whether call tokens are known to be
// configured.
type EcosystemTrust interface {
	Current(ctx context.Context) (EcosystemSnapshot, error)
	// Invalidate makes the next Current read the link again: this process has just changed it.
	Invalidate()
	// CredentialsOf are the credentials of the stored link l, whether or not it is what the gateway
	// trusts now; false when it has no key that can be opened.
	CredentialsOf(l EcosystemLink) (ResourceCredentials, bool)
}

// NewResourceKey is a freshly made resource key: the private half as PKCS#8 PEM, to be sealed and
// wiped, and the public half as a JWK with its RFC 7638 thumbprint.
type NewResourceKey struct {
	PEM        []byte
	PublicJWK  []byte
	Thumbprint string
}

// Deps is everything the identity use cases need.
type Deps struct {
	Users UserRepository
	// Groups stores the local groups.
	Groups GroupRepository
	// Directory stores what an identity provider changes through SCIM.
	Directory DirectoryRepository
	// DirectoryMode is whether the identity provider owns the people it linked (domain.IDPOwns);
	// shared by every copy of Deps, so switching it on reaches them all. Nil: off.
	DirectoryMode *DirectoryMode
	Tokens        TokenRepository
	Sessions      SessionRepository
	PendingLogins PendingLoginRepository
	LoginLinks    LoginLinkRepository
	// Trust is what call tokens are judged against and what the gateway publishes as; nil: call
	// tokens are off.
	Trust EcosystemTrust
	// EcosystemAgents is what the feed has said about agents; needed with Trust.
	EcosystemAgents EcosystemAgents
	// Sections publishes this gateway's sections to the agents registry, with the key of Trust's
	// snapshot; nil: publishing is off.
	Sections SectionPublisher
	// Links stores the link to the agents registry; needed by the link use cases.
	Links EcosystemLinkRepository
	// Registry talks to the agents registry that a link string names.
	Registry Registry
	// FeedMetrics counts the polls of the events feed, FeedLogger takes their records and
	// FeedWatch is what this process remembers between them; each may be nil.
	FeedMetrics FeedMetrics
	FeedLogger  FeedLogger
	FeedWatch   *FeedWatch
	// Box seals the key of a link.
	Box kernel.SecretBox
	// NewResourceKey makes the key of a new link, and that of the bridge.
	NewResourceKey func() (NewResourceKey, error)
	// Bridge stores the gateway's registration as an agent of the agents registry, and
	// BridgeRegistry talks to the registry as that agent.
	Bridge         BridgeRepository
	BridgeRegistry BridgeRegistry
	// BridgeDelegations, BridgeConsents and BridgeLogins hold what the bridge keeps of each person.
	BridgeDelegations BridgeDelegations
	BridgeConsents    BridgeConsents
	BridgeLogins      BridgeLogins
	// BridgePresenceFromIAT (BRIDGE_PRESENCE_FROM_IAT=on, off by default) takes the iat of a
	// delegation sign-in's ID token without auth_time as the time the person signed in, for a
	// provider that sends none (Dex); the meaning of the registry's DELEGATION_PRESENCE_FROM_IAT.
	BridgePresenceFromIAT bool
	// BridgeTargets tells which agent a person may delegate to the bridge for.
	BridgeTargets DelegationTargets
	// BridgeNeedsSource publishes anew what the bridge card requires, for a bridge just made; nil:
	// nothing does.
	BridgeNeedsSource BridgeNeedsSource
	// OpenKey opens a sealed key of a link or of the bridge.
	OpenKey func(kernel.SecretBytes) (ResourceKey, error)
	// PublicURL is PUBLIC_URL, under which the registry reads the bridge's card.
	PublicURL string
	// EnvTrust is whether the CALL_TOKEN_* variables are set: a link cannot be made beside them.
	EnvTrust bool
	// OnBehalf is CALL_TOKEN_ON_BEHALF: a call token with sub_profile user is accepted.
	OnBehalf bool
	// PersonIssuer is OIDC_ISSUER, the only idp.iss such a token may name; "" without OIDC, and
	// then no token can act for a person.
	PersonIssuer string
	// OAuth stores the OAuth authorization server's state; nil while OAuth is not wired.
	OAuth OAuthStore
	// OAuthMaxSession is the longest life of an OAuth chain (OAUTH_MAX_SESSION_DAYS); chains older
	// are pruned. 0: no age limit.
	OAuthMaxSession time.Duration
	// OAuthEnabled is MCP_OAUTH=auto: the gateway is the authorization server of its own /mcp.
	// Off, every OAuth use case refuses (not_found; an oat_ token is an invalid token).
	OAuthEnabled bool
	// OAuthResource is the gateway's resource (RFC 8707), <PUBLIC_URL>/mcp: the audience of every
	// access token.
	OAuthResource string
	// OAuthIssuer is the authorization server's issuer, <PUBLIC_URL>: the iss of every
	// authorization response (RFC 9207).
	OAuthIssuer string
	// RegisterLimiter counts client registrations per client IP (every one, not only failures), and
	// every fetch of a client ID metadata document.
	RegisterLimiter RateLimiter
	// OAuthCIMD is MCP_OAUTH_CIMD=on with OAuth on: a client_id may be the URL of a client ID
	// metadata document. Off, such a client_id is unknown everywhere.
	OAuthCIMD bool
	// ClientMetadata fetches client ID metadata documents; nil: none is fetched.
	ClientMetadata ClientMetadataFetcher
	// CIMDURLLimiter allows one fetch per document URL per minute (in memory, per process).
	CIMDURLLimiter RateLimiter
	// Logger receives the one warn record of an unusable client metadata document and the debug
	// records of refusals that the client is not told the reason of; may be nil.
	Logger Logger
	// TokenEndpointLimiter counts failed token requests per client IP.
	TokenEndpointLimiter RateLimiter
	OIDC                 OIDCProvider
	Policy               domain.GroupPolicy
	Hasher               Hasher
	Random               Random
	TokenLimiter         RateLimiter
	LinkLimiter          RateLimiter
	// CallbackLimiter counts failed OIDC code exchanges per client IP; it only decides whether to audit one.
	CallbackLimiter RateLimiter
	// TokenLockAuditLimiter counts auth.token_ip_locked records over all addresses (one key): past
	// domain.TokenLockAuditLimit per window a lock is not recorded. Nil records every lock.
	TokenLockAuditLimiter RateLimiter
	// Metrics counts the refusals of the limiters above (token_auth, link_login, callback_audit,
	// oauth_register, oauth_token). Nil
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

// The sources of the link to the agents registry.
const (
	EcosystemSourceLink = "link" // made with a link string
	EcosystemSourceEnv  = "env"  // configured by the CALL_TOKEN_* variables
)

// EcosystemLink is the gateway's link to the agents registry, as stored.
type EcosystemLink struct {
	// Abandoned is set by Get for a linking row whose attempt cannot be alive any more.
	Abandoned   bool
	Source      string // EcosystemSourceLink or EcosystemSourceEnv
	State       domain.LinkState
	Issuer      string
	RegistryURL string
	Endpoints   domain.RegistryEndpoints

	ResourceID, ResourceName, Audience string

	KeySealed  kernel.SecretBytes // unset for env (the key is the file) and once unlinked
	Generation int64              // the store's: grows when the link changes
	FeedCursor *string
	FeedOKAt   *time.Time
	NotBefore  time.Time // zero refuses none
}

// ErrLinkAttemptLost means that the link attempt was aborted, unlinked, completed or replaced by a newer one.
var ErrLinkAttemptLost = errors.New("the ecosystem link attempt is no longer in progress")

// EcosystemLinkRepository stores the one link. Its times are the database's.
type EcosystemLinkRepository interface {
	// Get returns nil when there is no row.
	Get(ctx context.Context) (*EcosystemLink, error)
	// BeginLink stores l in state linking. It replaces an unlinked row, or a linking one older than
	// 5 minutes, or an env one; ok is false otherwise. generation identifies this attempt.
	// Replacing a row refuses every token issued before now and forgets the agents.
	BeginLink(ctx context.Context, l EcosystemLink) (generation int64, ok bool, err error)
	// CompleteLink turns the linking row of the attempt l.Generation into l, linked.
	// ErrLinkAttemptLost: there is none, and nothing is written.
	CompleteLink(ctx context.Context, l EcosystemLink, audit []kernel.AuditEntry, events []kernel.Event) error
	// AbortLink drops the linking row of the attempt; without one it does nothing. A row with a
	// threshold stays, as unlinked, to keep it.
	AbortLink(ctx context.Context, generation int64) error
	// Unlink keeps the row as unlinked, wipes its key, forgets the agents and refuses every token
	// issued before now (as CompleteLink does). Nothing is written when there is no link.
	Unlink(ctx context.Context, audit []kernel.AuditEntry) error
	// SyncEnv stores the link of the environment's configuration. conflict: a link made with a link
	// string stands, nothing is written. A changed issuer or audience resets the cursor and the
	// agents and, like replacing another row, refuses every token issued before now. feed is
	// whether this process has a resource key: without one a refusal is not kept.
	SyncEnv(ctx context.Context, l EcosystemLink, feed bool) (conflict bool, err error)
	// ApplyFeed applies a page of the feed if the cursor is still oldCursor (nil: none yet) and
	// records the successful poll. false: another writer was first, or the link is gone or no longer
	// the one of generation; nothing is written. Thresholds never move back and a retired agent stays retired.
	ApplyFeed(ctx context.Context, generation int64, oldCursor *string, newCursor string, ch domain.FeedChanges, audit []kernel.AuditEntry) (bool, error)
	// SetState moves the standing link of generation between linked and refused.
	SetState(ctx context.Context, generation int64, s domain.LinkState, audit []kernel.AuditEntry) (changed bool, err error)
	// Resync moves the cursor of the standing link of generation to head and refuses every token
	// issued before now.
	Resync(ctx context.Context, generation int64, head string, audit []kernel.AuditEntry) (changed bool, err error)
	// ResealKey re-seals the resource key for a SECRETS_KEY rotation. The zero outcome: there is no
	// key.
	ResealKey(ctx context.Context, from, to kernel.SecretBox) (kernel.ResealOutcome, error)
}

// EcosystemAgents reads what the feed has said about agents.
type EcosystemAgents interface {
	// Get returns nil for an agent the feed has said nothing about.
	Get(ctx context.Context, agentID string) (*domain.EcosystemAgent, error)
	// Sweep forgets active agents whose threshold is unset or older than
	// domain.EcosystemThresholdRetention: every token it refused has expired.
	Sweep(ctx context.Context) (int, error)
}

// ResourceKey is the resource's private key, opaque here: the adapter that makes one
// (infra.ResourceKey) is the one that signs with it. It prints and marshals as redacted.
type ResourceKey interface {
	fmt.Formatter
	IsResourceKey()
}

// ResourceCredentials is what the gateway needs to act as its resource in the agents registry.
type ResourceCredentials struct {
	ID, Name, Issuer string
	Endpoints        domain.RegistryEndpoints
	Key              ResourceKey
}

// LinkedResource is the registry's answer to an exchanged link code.
type LinkedResource struct {
	ResourceID, Name, Audience, Issuer string
	// CredentialThumbprint is the registry's RFC 7638 thumbprint of the key it stored; "" when it
	// does not say.
	CredentialThumbprint string
}

// FeedPage is one answer of the events feed: continue from Cursor, at once when More.
type FeedPage struct {
	Events []domain.FeedEvent
	Cursor string
	More   bool
}

// The failures of Registry. Each comes as a *RegistryError.
var (
	// ErrRegistryUnreachable is no usable answer: nothing was learnt.
	ErrRegistryUnreachable = errors.New("the agents registry cannot be reached")
	// ErrFeedUnavailable is ErrRegistryUnreachable as the feed's reader names it.
	ErrFeedUnavailable = ErrRegistryUnreachable
	// ErrLinkCodeRefused is that the registry does not take the link code.
	ErrLinkCodeRefused = errors.New("the link code was refused")
	// ErrFeedRefused is that the registry does not take the resource's credentials.
	ErrFeedRefused = errors.New("the agents registry refused the resource")
	// ErrFeedCursor is that the registry cannot continue from the cursor: start again from its head.
	ErrFeedCursor = errors.New("the agents registry refused the feed cursor")
)

// The failures of BridgeRegistry, beside ErrRegistryUnreachable. Each comes as a *RegistryError.
var (
	// ErrAgentNotFound is that the registry lists no such agent (not there, or not published).
	ErrAgentNotFound = errors.New("the agents registry has no such agent")
	// ErrBridgeRefused is that the registry does not take the bridge's own credentials.
	ErrBridgeRefused = errors.New("the agents registry refused the bridge")
	// ErrCredentialPending is that the bridge's key waits for the registry's administrator.
	ErrCredentialPending = errors.New("the bridge key is not confirmed yet")
	// ErrRegistrationRefused is that the registry refused the registration itself; Reason names why
	// (RegistrationHostNotAllowed or RegistrationInvalidCard).
	ErrRegistrationRefused = errors.New("the agents registry refused the registration")
)

// The reasons of ErrRegistrationRefused.
const (
	RegistrationHostNotAllowed = "host_not_allowed"
	RegistrationInvalidCard    = "invalid_card"
)

// BridgeCredentials are what the gateway acts with as the bridge: the agent of the registry it
// holds the key of.
type BridgeCredentials struct {
	AgentID string
	// Issuer is the registry's identity; RegistryURL the base the requests are sent to.
	Issuer, RegistryURL string
	// TokenEndpoint is the address of the registry's token endpoint.
	TokenEndpoint string
	Key           ResourceKey
}

// Registration is what the registry answered to the bridge's registration.
type Registration struct {
	CardStatus domain.CardStatus
	// Lifecycle is the agent's: "active" means the registry's administrator approved it.
	Lifecycle string
}

// AgentRead is an agent of the registry as its read API tells it.
type AgentRead struct {
	ID, Label, Protocol, Lifecycle string
	AcceptsDelegated               bool
	// CardURL is where the registry read the agent's card (agent_card_url); "" when it says none.
	CardURL string
	Skills  []AgentSkillRead
}

// AgentSkillRead is a skill of an agent's card.
type AgentSkillRead struct{ ID, Name, Description string }

// ExchangeAnswer is what the registry's token service answered: a token, or a refusal.
type ExchangeAnswer struct {
	Token        kernel.Secret
	JTI          string
	ExpiresAt    time.Time
	DelegationID string
	// Refusal is nil on success.
	Refusal *STSRefusal
}

// STSRefusal is a refusal of the token service. Code and Reason are its `error` and `reason`.
type STSRefusal struct {
	Code, Reason        string
	ConsentRequestID    string
	ConsentURI          string
	ConfirmationURI     string
	DelegationID        string
	Interval, ExpiresIn int
	RetryAfter          time.Duration
}

// BridgeRegistry is the agents registry as the bridge talks to it (adapter: infra.BridgeClient).
// An STS refusal is no error: it is ExchangeAnswer.Refusal. A request without a usable answer is
// ErrRegistryUnreachable.
type BridgeRegistry interface {
	// Register registers the bridge's card. firstTime sends the public key with it, for a registry
	// that does not know the key yet.
	Register(ctx context.Context, c BridgeCredentials, firstTime bool, publicURL string) (Registration, error)
	// ExchangeIDToken asks for a token for the person of the ID token.
	ExchangeIDToken(ctx context.Context, c BridgeCredentials, idToken kernel.Secret, agentID string, skills []string) (ExchangeAnswer, error)
	// PollConsent asks again about a consent; agentID and scope are those of the exchange that
	// opened it. txn and traceparent may be empty.
	PollConsent(ctx context.Context, c BridgeCredentials, consentRequestID, agentID, scope, txn, traceparent string) (ExchangeAnswer, error)
	// ExchangeDelegation asks for the token of one call.
	ExchangeDelegation(ctx context.Context, c BridgeCredentials, delegationID, agentID, skill, txn, traceparent string) (ExchangeAnswer, error)
	// ReadAgent reads one listed agent: ErrAgentNotFound when there is none.
	ReadAgent(ctx context.Context, c BridgeCredentials, agentID string) (AgentRead, error)
	// ReadCard reads the card of one listed agent.
	ReadCard(ctx context.Context, c BridgeCredentials, agentID string) ([]byte, error)
	// ListAgents lists the registry's agents, at most 1000.
	ListAgents(ctx context.Context, c BridgeCredentials) ([]AgentRead, error)
}

// RegistryError is a failure of Registry: one of the errors above with a reason from a small fixed
// set, safe to log. Nothing the registry said is in it.
type RegistryError struct {
	Err    error
	Reason string
}

func (e *RegistryError) Error() string { return e.Err.Error() + ": " + e.Reason }

// Unwrap implements errors.Unwrap.
func (e *RegistryError) Unwrap() error { return e.Err }

// Registry talks to the agents registry the gateway is linked to (adapter: infra.RegistryClient).
type Registry interface {
	// Discover reads the discovery document; domain.EcosystemEndpointsOf judges it.
	Discover(ctx context.Context, discoveryURL string) (domain.RegistryMetadata, error)
	// Consume trades a link code for a resource whose key is publicJWK.
	Consume(ctx context.Context, e domain.RegistryEndpoints, code kernel.Secret, publicJWK []byte) (LinkedResource, error)
	// UnlinkSelf tells the registry that the resource unlinks itself.
	UnlinkSelf(ctx context.Context, c ResourceCredentials) error
	// Events reads one page of the events feed after the cursor; a nil cursor asks for the head.
	Events(ctx context.Context, c ResourceCredentials, after *string) (FeedPage, error)
}

// Bridge is the stored registration of the gateway as an agent of the agents registry (at most one).
type Bridge struct {
	AgentID    string
	State      domain.BridgeState
	KeySealed  kernel.SecretBytes
	Thumbprint string
	// LinkGeneration is that of the link the bridge was registered under.
	LinkGeneration int64
	// Needs is what the bridge card requires; NeedsVersion grows when it changes.
	Needs        []domain.BridgeNeed
	NeedsVersion int64
	// RegisteredVersion is the NeedsVersion of the card last sent; nil: none was.
	RegisteredVersion *int64
	CardStatus        domain.CardStatus
	RegisteredAt      *time.Time
}

// BridgeRepository stores the bridge. Its times are the database's.
type BridgeRepository interface {
	// Get returns nil when there is none.
	Get(ctx context.Context) (*Bridge, error)
	// Create stores b; created is false, and nothing is written, when there is a bridge already.
	Create(ctx context.Context, b Bridge, audit []kernel.AuditEntry) (created bool, err error)
	// SetNeeds stores the needs and bumps NeedsVersion only when they differ; without a bridge it
	// does nothing and answers zero, false.
	SetNeeds(ctx context.Context, needs []domain.BridgeNeed) (version int64, changed bool, err error)
	// RecordRegistration records that the card of the needs' version was sent; active moves the
	// bridge to active, which it never leaves. It writes only to the bridge of that thumbprint: the
	// answer to a registration of a bridge that was removed or replaced meanwhile is discarded.
	RecordRegistration(ctx context.Context, thumbprint string, version int64, status domain.CardStatus, active bool) error
	// Delete removes the bridge of that thumbprint and every delegation, consent and sign-in of its
	// people. Another bridge is left alone, without a record.
	Delete(ctx context.Context, thumbprint string, audit []kernel.AuditEntry) error
	// ResealKey re-seals the bridge's key for a SECRETS_KEY rotation. The zero outcome: there is no
	// bridge.
	ResealKey(ctx context.Context, from, to kernel.SecretBox) (kernel.ResealOutcome, error)
}

// What the bridge keeps of a person (BridgeDelegations, BridgeConsents, BridgeLogins) is never of a
// disabled one: for a person who is disabled or unknown a store writes nothing, without an error,
// and a read finds nothing.

// BridgeDelegations stores each person's delegation to the bridge.
type BridgeDelegations interface {
	Get(ctx context.Context, userID string) (delegationID string, found bool, err error)
	// Put stores the person's delegation and deletes their waited-for consent.
	Put(ctx context.Context, userID, delegationID string, audit []kernel.AuditEntry) error
	// Forget deletes the person's delegation only while it is still delegationID.
	Forget(ctx context.Context, userID, delegationID string, audit []kernel.AuditEntry) error
}

// BridgeConsent is a consent the person has to give in the registry, waited for by polling.
type BridgeConsent struct {
	UserID, ConsentRequestID, Server string
	// AgentID and Scope are those of the exchange that opened it: a poll repeats them.
	AgentID, Scope string
	// Denied is that the person refused it; it is no longer polled.
	Denied                bool
	Interval              time.Duration
	NextPollAt, ExpiresAt time.Time
}

// BridgeConsents stores the waited-for consents, one per person. The changes after Put name the
// consent request, so that an answer about an older one does not touch its successor.
type BridgeConsents interface {
	Put(ctx context.Context, c BridgeConsent) error
	// Get returns nil when the person has none.
	Get(ctx context.Context, userID string) (*BridgeConsent, error)
	// Due deletes the expired consents and returns those to poll at now, the longest due first.
	Due(ctx context.Context, now time.Time, limit int) ([]BridgeConsent, error)
	Reschedule(ctx context.Context, userID, consentRequestID string, next time.Time, interval time.Duration) error
	Deny(ctx context.Context, userID, consentRequestID string) error
	Delete(ctx context.Context, userID, consentRequestID string) error
}

// BridgeLogin is a fresh sign-in started on /delegate, not yet completed. One-time.
type BridgeLogin struct {
	State, CodeVerifier, Nonce kernel.Secret
	UserID, Server             string
	StartedAt, ExpiresAt       time.Time
}

// BridgeLogins stores the started sign-ins of /delegate.
type BridgeLogins interface {
	// Insert stores l after deleting the expired ones.
	Insert(ctx context.Context, l BridgeLogin) error
	// Consume atomically removes and returns the record; nil if unknown or already consumed.
	Consume(ctx context.Context, state string) (*BridgeLogin, error)
}

// DelegationTarget is a server of this gateway that is an agent, as one person may use it.
type DelegationTarget struct {
	Server, ServerName, AgentID string
	Skills                      []string
}

// BridgeNeedsSource is what knows the needs of the bridge card (adapter: the composition, over the
// catalog of servers). It stores them with SetBridgeNeeds.
type BridgeNeedsSource interface {
	RepublishBridgeNeeds(ctx context.Context) error
}

// DelegationTargets is what the bridge asks the catalog of servers (adapter: the composition).
type DelegationTargets interface {
	// TargetFor answers false for a server that is unknown, not an agent or closed to p: one answer.
	TargetFor(ctx context.Context, p domain.Principal, server string) (DelegationTarget, bool, error)
}
