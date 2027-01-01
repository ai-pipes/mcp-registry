package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// Principal is who is acting: the identity module's principal. The catalog reads only its
// UserID, Role and Groups.
type Principal = identity.Principal

// ServerListing is a server with the number of its tools that are visible (not hidden, not removed).
type ServerListing struct {
	Server    *domain.Server
	ToolCount int
}

// ServerRepository stores servers. Every operation that changes a server takes its effects (the
// outbox events and the audit records) with it and writes all of them in ONE transaction: the use
// case cannot save the aggregate and forget (or double-write) its events or its audit, and a
// failed audit insert rolls the change back. Edits are written only at the version the aggregate
// was read at.
type ServerRepository interface {
	// FindBySlug returns the server as stored (nil, nil when there is none). Reading takes no lock.
	FindBySlug(ctx context.Context, slug string) (*domain.Server, error)
	// List returns every server ordered by slug, with its visible tool count from the same query.
	List(ctx context.Context) ([]ServerListing, error)
	// Create inserts a new server (version 0), appends the events to the outbox and the audit
	// records to the audit log, in one transaction. A taken slug is the domain error server_exists.
	Create(ctx context.Context, server *domain.Server, eff kernel.Effects) error
	// Save writes an edit, its events and its audit records, in one transaction, only if the
	// stored version is still the one the aggregate was read at (and bumps it); otherwise nothing
	// is written (no audit record either) and the error is the domain's server_conflict
	// (not_found when the server is gone). The secret is written only when the aggregate changed
	// it (Server.SecretChanged). Synchronisation state is never written by Save.
	Save(ctx context.Context, server *domain.Server, eff kernel.Effects) error
	// SaveSyncState writes only the synchronisation state, atomically, by the rule of
	// Server.ApplySync: an attempt that started before the stored last_sync_at changes nothing,
	// and sync_user_id changes only when the record names SyncedBy. The audit records are
	// written in the same transaction, also when the guard leaves the row as it is. not_found
	// (nothing written) for an unknown server.
	SaveSyncState(ctx context.Context, slug string, record domain.SyncRecord, audit []kernel.AuditEntry) error
	// ReplaceSealedSecret swaps the sealed secret only while it still equals old
	// (compare-and-set), touching nothing else: no updated_at, no version, no events. false when
	// it changed meanwhile or the server is gone.
	ReplaceSealedSecret(ctx context.Context, slug string, old, next []byte) (replaced bool, err error)
}

// SnapshotResult says what ApplySnapshot did; AddedRefs is a subset of ChangedRefs (tools that
// were absent or removed before).
type SnapshotResult struct {
	ChangedRefs []string
	AddedRefs   []string
	RemovedRefs []string
}

// ToolRule is a visible tool that has an access rule of its own.
type ToolRule struct {
	Server string
	Name   string
	Access domain.Access
}

// ToolRepository stores tool snapshots.
type ToolRepository interface {
	// Find returns the stored tool, removed ones included (nil, nil when there is none).
	Find(ctx context.Context, server, name string) (*domain.Tool, error)
	// ListByServer returns every stored tool of the server, removed ones included, ordered by name.
	ListByServer(ctx context.Context, server string) ([]*domain.Tool, error)
	// Save persists the tool's hidden flag, appends the events (the tool's own, drained by the
	// use case) to the outbox and the audit records to the audit log, in one transaction.
	// not_found (nothing written) when the tool is gone.
	Save(ctx context.Context, tool *domain.Tool, eff kernel.Effects) error
	// ListRules returns the access rule of every tool that has one and is visible (not hidden, not
	// removed), of all servers, ordered by server and name.
	ListRules(ctx context.Context) ([]ToolRule, error)
	// EditTools changes several tools of one server in ONE transaction: it locks the server row
	// (not_found when unknown) and the named tools (names holds no duplicates; not_found for the first
	// name that has no stored tool), hands them to edit in the order of names, and writes the hidden
	// flag and the access rule of the tools edit returns with its effects. An error of edit, or of the
	// audit, writes nothing; no changed tool, nothing to write.
	EditTools(ctx context.Context, server string, names []string, edit func(tools []*domain.Tool) (changed []*domain.Tool, eff kernel.Effects, err error)) error
	// ApplySnapshot, in ONE transaction: locks the server row (not_found when unknown), reads
	// its stored tools, reconciles them with the snapshot (domain.ReconcileTools), writes the
	// result and appends the reconciliation's events to the outbox. The events are produced
	// under the lock, from what is stored at that moment, so the use case never sees them.
	ApplySnapshot(ctx context.Context, server string, snapshot []domain.ToolSnapshot, now time.Time) (SnapshotResult, error)
}

// PersonalCredential is the answer of SyncCredentials.PersonalSecret: the person's own upstream
// secret (an OAuth access token or a PAT, raw, a kernel.Secret), or why there is none (Failure
// set, Secret unset).
type PersonalCredential struct {
	Secret  kernel.Secret
	Failure domain.PersonalCredentialFailure
}

// SyncCredentials is what a synchronisation of an oauth_user / pat_user server needs from other
// modules: whether the credentials owner is still an enabled admin (identity) and that person's
// own upstream secret (connections). The composition implements it over their public APIs with
// no rules of its own: whose connection may serve and what a failure means for the
// synchronisation are the catalog's (domain.MayLend, domain.FailureOfCredential). The catalog
// builds the header itself (domain.HeaderFor). An unexpected failure is the error return.
type SyncCredentials interface {
	IsActiveAdmin(ctx context.Context, userID string) (bool, error)
	PersonalSecret(ctx context.Context, server ServerCallTarget, userID string) (PersonalCredential, error)
}

// People answers questions about the people and service accounts identity stores, by user id.
// Existing returns the subset of ids that exist (any order), for an access that grants a server to
// people by id. An unexpected failure is the error.
type People interface {
	Existing(ctx context.Context, ids []string) ([]string, error)
	// Subject is the principal access rules see for the id now, also of an account that is disabled or
	// suspended (nil, nil when the id names nobody). Only an administrator may ask (forbidden
	// otherwise): it tells people's groups.
	Subject(ctx context.Context, by Principal, id string) (*Principal, error)
}

// Logger receives the unexpected errors the module absorbs instead of returning, and one info
// record per scheduled synchronisation that changed something, one info per protocol change and one
// warn per tool dropped. Fields carry no secrets and no
// error messages (use kernel.ErrorLabel). *slog.Logger satisfies it.
type Logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
}

// ToolChecker runs the content checks over the texts of one tool. An error means the caller's
// context ended.
type ToolChecker interface {
	CheckTool(ctx context.Context, texts []domain.ToolText) (domain.ToolChecks, error)
}

// Deps is everything the use cases need: ports and plain values, never the configuration.
type Deps struct {
	Servers ServerRepository
	Tools   ToolRepository
	Box     kernel.SecretBox
	Clock   kernel.Clock
	// People checks the people an access names (create and update) and tells whom ServersOf is about.
	People People

	// Synchronisation only.
	Upstream    kernel.UpstreamClient
	Credentials SyncCredentials
	// MaxResponseBytes: upstream answers above this size fail a synchronisation
	// (UPSTREAM_MAX_RESPONSE_BYTES).
	MaxResponseBytes int64
	// MaxTools: an upstream that lists more tools fails the synchronisation (SYNC_MAX_TOOLS). The
	// composition always sets it; 0 refuses every non-empty list.
	MaxTools int
	// Logger may be nil.
	Logger Logger
	// Checker runs the content checks over what agents read of a tool. Nil: no tool is checked.
	Checker ToolChecker

	// Watch only (design Part H): the upstream change streams (nil: Watch only waits) and the
	// timer (nil: time.After; a test seam).
	Watcher kernel.UpstreamWatcher
	After   func(time.Duration) <-chan time.Time
	// PanicFrames describes a recovered panic's call frames without values
	// (logging.PanicFrames; called directly in the deferred function). Nil logs no frames.
	PanicFrames func() []string
}

// ServerView is the admin's view of a server. It holds SecretSet only: never the sealed bytes,
// never the opened secret.
type ServerView struct {
	Slug          string
	Name          string
	Description   string
	URL           string
	Auth          domain.AuthMode
	SecretSet     bool
	Access        domain.Access
	TimeoutMs     int
	DailyLimit    *int
	NewTools      domain.NewTools
	Status        domain.ServerStatus
	LastSyncAt    *time.Time
	LastSyncError *string
	// ProtocolVersion is the MCP version of the upstream, nil until a synchronisation learned it.
	ProtocolVersion *string
	ToolCount       int
	// Version is the stored row's version, 0 for a server never saved since it was created. An
	// edit may name it (UpdateServerCommand).
	Version int
}

// MemberServerView is what a member sees of a server they may use: no URL, no auth config, no
// sync state.
type MemberServerView struct {
	Slug        string
	Name        string
	Description string
	// ToolCount counts the visible tools this person may use.
	ToolCount int
	AuthKind  domain.AuthKind
	// DeniedRefs are the visible tools their own rules close to this person. They are for the search
	// filter only and must never leave the server: they name what the person may not know of.
	DeniedRefs []string `json:"-"`
}

// PersonServerView is what an administrator is told about one server and one person.
type PersonServerView struct {
	Slug   string
	Name   string
	Status domain.ServerStatus
	Access domain.Access
	// Allowed is whether they may use the server: it is active and its access lets them in.
	Allowed bool
	// Reasons is why the access lets them in, empty when it does not. A disabled server may have some.
	Reasons []kernel.AccessReason
	// Tools counts the visible tools this person may use (0 unless Allowed), ToolCount all visible ones.
	Tools     int
	ToolCount int
}

// ToolView is a stored tool as the gateway and the admin screens see it.
type ToolView struct {
	Server       string
	Name         string
	Ref          string
	Title        *string
	Description  string
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage // nil: absent
	Annotations  domain.ToolAnnotations
	Hidden       bool
	// Access is the tool's own rule (nil: the server's access applies).
	Access *domain.Access
	// Checks is what the content checks found; filled by ListServerTools only.
	Checks domain.ToolChecks
}

// ServerCallTarget is what the gateway needs to call an upstream. No secret: it is read on demand
// with GetServerSecretFor, which hands it out only while it belongs to this configuration.
type ServerCallTarget struct {
	Slug string
	// Name is the display name, for messages to the agent.
	Name       string
	URL        string
	Auth       domain.AuthMode
	TimeoutMs  int
	DailyLimit *int
	// Protocol is the MCP version the upstream spoke at the last synchronisation ("" = unknown).
	Protocol string
}

// CatalogTool is a tool as a member sees it when browsing.
type CatalogTool struct {
	Ref         string
	Title       *string
	Description string
	Annotations domain.ToolAnnotations
}

// CatalogEntry is a server a person may use with its visible tools.
type CatalogEntry struct {
	Slug        string
	Name        string
	Description string
	Tools       []CatalogTool
}

// IndexedTool is one visible tool as the search index needs it.
type IndexedTool struct {
	Ref         string
	Name        string
	Title       *string
	Description string
	InputSchema json.RawMessage
}

// ServerIndexSource is a server and its searchable tools; Tools is empty for a disabled server.
type ServerIndexSource struct {
	Slug        string
	Name        string
	Description string
	Tools       []IndexedTool
}
