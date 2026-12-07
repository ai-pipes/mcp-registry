// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// Lookups return (nil, nil) when nothing matches; an error means the store failed.

// Hasher is SHA-256 behind a port (crypto lives in the edition's composition).
type Hasher interface {
	// Hex is the lower-case hex SHA-256 of a UTF-8 string.
	Hex(s string) string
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
	// Insert stores a token by name and hash; a name a live token already has stores nothing and
	// returns (nil, nil). A revoked token's name may be used again.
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

// People are the identity module's directory calls (its root package, *identity.Service): the
// person a User stands for lives there, with its name, email and being enabled. Each write carries
// its own audit records in its own transaction (via scim).
type People interface {
	ProvisionDirectoryPerson(ctx context.Context, in identity.DirectoryPerson) (identity.DirectoryResult, error)
	UpdateDirectoryProfile(ctx context.Context, userID, name string, email *string) error
	SetDirectoryActive(ctx context.Context, userID string, active bool) error
	DirectoryPersonOf(ctx context.Context, userID string) (identity.DirectoryView, error)
	DirectoryPersonBySub(ctx context.Context, sub string) (*identity.DirectoryView, error)
	// DirectoryPeopleOf reads several people in one read, by user id (persons only; unknown ids
	// and service accounts are left out).
	DirectoryPeopleOf(ctx context.Context, ids []string) (map[string]identity.DirectoryView, error)
	// ApplyDirectoryGroups replaces the whole group sets of several linked people in one
	// transaction, refused whole (identity.CodeLastAdmin) when it would leave no active admin.
	ApplyDirectoryGroups(ctx context.Context, batch []identity.DirectoryGroups) error
}

// UserRecord is what the module keeps of a User (ee_scim.users): the SCIM attributes the person
// has not, keyed by the person's user id. ExternalID "" means none.
type UserRecord struct {
	UserID     string
	UserName   string
	ExternalID string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// UserStore keeps the Users' SCIM attributes (ee_scim.users). userName is unique without case.
type UserStore interface {
	// ByID is the record of a user id.
	ByID(ctx context.Context, userID string) (*UserRecord, error)
	// ByUserName is the record whose userName equals userName without case.
	ByUserName(ctx context.Context, userName string) (*UserRecord, error)
	// Put writes the record of rec.UserID (created or replaced; created_at kept, updated_at now)
	// and returns it as stored; (nil, nil) when another user holds the userName.
	Put(ctx context.Context, rec UserRecord) (*UserRecord, error)
	// Delete removes the record of a user id and the user's group memberships (nothing when there
	// is none).
	Delete(ctx context.Context, userID string) error
	// List is a window of the records filter picks (nil: all), oldest first, and how many it picks
	// in all; offset counts from 0.
	List(ctx context.Context, filter *domain.Filter, offset, limit int) ([]UserRecord, int, error)
}

// GroupRecord is a stored Group (ee_scim.groups): its id, its names and its members' user ids
// (sorted; nil when there are none or they were not read).
type GroupRecord struct {
	ID        string
	Resource  domain.GroupResource
	CreatedAt time.Time
	UpdatedAt time.Time
}

// GroupStore keeps the Groups (ee_scim.groups, ee_scim.group_members). displayName is unique
// without case.
type GroupStore interface {
	// ByID is the Group of an id (a UUID; the caller checks the shape), with its members.
	ByID(ctx context.Context, id string) (*GroupRecord, error)
	// List is a window of the Groups filter picks (nil: all; displayName without case), oldest
	// first, and how many it picks in all; members says whether to read the members.
	List(ctx context.Context, filter *domain.Filter, offset, limit int, members bool) ([]GroupRecord, int, error)
	// Write runs fn in one transaction of ee_scim: committed when fn returns nil, rolled back
	// otherwise (fn's error is returned). The commit does not follow ctx's cancellation (fn
	// returning nil means identity has accepted the batch); it has a bound of its own.
	Write(ctx context.Context, fn func(tx GroupTx) error) error
}

// GroupTx is the Group store inside a Write's transaction.
type GroupTx interface {
	// Lock locks the Group's row (for update) and reads it with its members; nil when absent.
	Lock(ctx context.Context, id string) (*GroupRecord, error)
	// Insert stores a new Group with its members; nil when another Group holds the displayName,
	// domain.ExternalIDTaken when another holds the externalId.
	Insert(ctx context.Context, g domain.GroupResource) (*GroupRecord, error)
	// Update replaces a Group's names and members; nil when another Group holds the displayName,
	// domain.ExternalIDTaken when another holds the externalId.
	Update(ctx context.Context, id string, g domain.GroupResource) (*GroupRecord, error)
	// Delete removes a Group and its members.
	Delete(ctx context.Context, id string) error
	// LockUsers locks the ee_scim.users rows of ids (for update, in user id order, so two writes
	// touching one person serialise without a deadlock) and returns the ids that have one.
	LockUsers(ctx context.Context, ids []string) ([]string, error)
	// GroupsOf is, for each of ids, the Groups (without members) they are a member of now, as this
	// transaction sees them.
	GroupsOf(ctx context.Context, ids []string) (map[string][]domain.GroupResource, error)
}

// Deps are the module's ports and settings.
type Deps struct {
	Tokens TokenStore
	Users  UserStore
	Groups GroupStore
	People People
	// GroupName is SCIM_GROUP_NAME: which attribute of a Group names it in its members' groups
	// (domain.GroupNameDisplayName, the default when empty, or domain.GroupNameExternalID).
	GroupName string
	// Audit records what goes with no write: a change the module refused (scim.change_refused), an
	// address the scim_auth limiter locked out (scim.token_ip_locked).
	Audit  kernel.AuditLog
	Hasher Hasher
	Random Random
	// AuthLimiter counts the failed bearer checks of /scim/v2 per client address (scim_auth).
	AuthLimiter FailureLimiter
	// LockAuditLimiter caps the scim.token_ip_locked records over all addresses (one key, the
	// process's budget): past it a lock still applies, unrecorded. Nil records every lock.
	LockAuditLimiter FailureLimiter
	Clock            kernel.Clock
	// Metrics may be nil (kernel.NoMetrics).
	Metrics kernel.Metrics
}
