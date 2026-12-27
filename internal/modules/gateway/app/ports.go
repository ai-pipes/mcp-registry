package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/modules/search"
)

// Principal is who is calling: the identity module's principal.
type Principal = identity.Principal

// ToolCatalog is what the gateway reads of the catalog. The composition implements it over the
// catalog's root package.
type ToolCatalog interface {
	// ToolFor is the tool the person may use now. ok is false for an unknown, hidden or removed
	// tool, a malformed ref, and a server that is unknown, disabled or closed to the person; the
	// error is for unexpected failures.
	ToolFor(ctx context.Context, p Principal, ref string) (tool catalog.ToolView, ok bool, err error)
	// ServerFor is the active server's call target, nil when unknown or disabled.
	ServerFor(ctx context.Context, slug string) (*catalog.ServerCallTarget, error)
	// ServerSecret is the server's decrypted shared secret for the target the caller read
	// (catalog.Service.GetServerSecretFor): SecretFound only while the secret belongs to that
	// target's configuration (an empty secret that is set is returned as such), SecretNotSet when
	// none is set, SecretMoved when the server no longer sends its secret where the target would.
	ServerSecret(ctx context.Context, target catalog.ServerCallTarget) (secret kernel.Secret, found catalog.SecretLookup, err error)
}

// PersonalCredentials is the person's own secret for a server. *connections.Service implements
// it. Resolving takes the target the caller read: the secret is handed out only while the server
// is still configured so (otherwise the failure is unavailable).
type PersonalCredentials interface {
	ResolveForSending(ctx context.Context, userID string, target catalog.ServerCallTarget, forceRefresh bool) (connections.CredentialResult, error)
	MarkExpired(ctx context.Context, c connections.MarkExpiredCommand) error
}

// ArgsCheck is the verdict of an ArgsValidator: OK, or the JSON pointer of the first offence and
// the validator's own message.
type ArgsCheck struct {
	OK      bool
	Path    string
	Message string
}

// ArgsValidator checks a call's arguments against a tool's input schema. It is advisory (the
// upstream validates too): a schema it cannot use is not enforced. ref only names the tool in
// diagnostics; it never fails (a problem with a schema is its own concern).
type ArgsValidator interface {
	Validate(ref string, schema json.RawMessage, args json.RawMessage) ArgsCheck
}

// SecretComparer compares two secrets in constant time (crypto/subtle in infra: crypto is not
// allowed in this layer, and kernel.Secret is not comparable with ==).
type SecretComparer interface {
	Equal(a, b kernel.Secret) bool
}

// CallLogEntry is one row of the call log: who, with which token, what, when, how long, how it
// ended. Never arguments or results.
type CallLogEntry struct {
	UserID string
	// TokenID is empty for a session (NULL in the log).
	TokenID    string
	Server     string
	Tool       string
	StartedAt  time.Time
	DurationMs int64
	Outcome    domain.CallOutcome
	// RequestID is the X-Request-Id of the HTTP request the call came in on (from the audit
	// context, kernel.AuditContextOf), so the row can be matched with the access log and the
	// audit; empty (NULL) without one. Not part of GET /api/calls.
	RequestID string
}

// CallRecord is a stored entry with its id (a decimal string; the log orders by its number).
type CallRecord struct {
	ID string
	CallLogEntry
}

// CallLogFilter selects entries, newest first. Empty fields are not filtered. From and To are
// inclusive. Before alone is "strictly older"; with BeforeID the pair (Before, BeforeID) is the
// exclusive upper cursor, so rows sharing a start time are neither skipped nor repeated.
type CallLogFilter struct {
	UserID *string
	Server *string
	// Outcomes are the wanted outcomes, any of them.
	Outcomes []domain.CallOutcome
	From, To *time.Time
	Before   *time.Time
	BeforeID *string
	Limit    int
}

// UsageFilter selects one person's calls of consecutive days (domain.UsageWeek).
type UsageFilter struct {
	UserID string
	Bounds [domain.UsageDays + 1]time.Time
	// MaxServers bounds the servers of the answer, never the calls of its days.
	MaxServers int
}

// UsageCounts is what the log holds about one person. Interim records are not counted as calls
// (domain.CountedOutcomes), but any record of any time makes HasCalls true.
type UsageCounts struct {
	HasCalls bool
	Days     [domain.UsageDays]DayCount
	// Servers are the servers with a counted call, by calls descending, then by the bytes of the name.
	Servers []ServerUsage
}

// DayCount is the calls of one day.
type DayCount struct{ Calls, Failed int }

// ServerUsage is the calls of one server. Server is the name the agent asked for, which need not
// exist, and is empty for a reference that names no server. SignIn and Timeout are part of Failed.
type ServerUsage struct {
	Server                         string
	Calls, Failed, SignIn, Timeout int
}

// SummaryFilter selects everyone's calls of consecutive days (domain.UsageWeek).
type SummaryFilter struct {
	Bounds [domain.UsageDays + 1]time.Time
	// MaxServers and MaxCallers bound the lists of the answer, never the calls of its days.
	MaxServers, MaxCallers int
}

// SummaryCounts is what the log holds about everyone in those days. Interim records are not
// counted (domain.CountedOutcomes). Every list is by calls descending, then by the bytes of the
// name or id.
type SummaryCounts struct {
	Days [domain.UsageDays]DayCount
	// Outcomes are those of the calls that did not work (domain.FailedOutcomes).
	Outcomes []OutcomeCount
	Servers  []ServerCount
	Callers  []CallerCount
}

// OutcomeCount is the calls that ended with one outcome.
type OutcomeCount struct {
	Outcome domain.CallOutcome
	Calls   int
}

// ServerCount is everyone's calls of one server; Server is as in ServerUsage.
type ServerCount struct {
	Server        string
	Calls, Failed int
}

// CallerCount is the calls of one person or service account, which may have been removed since.
type CallerCount struct {
	UserID        string
	Calls, Failed int
}

// CallLog is the call log store.
type CallLog interface {
	Record(ctx context.Context, e CallLogEntry) error
	List(ctx context.Context, f CallLogFilter) ([]CallRecord, error)
	// Usage counts one person's calls.
	Usage(ctx context.Context, f UsageFilter) (UsageCounts, error)
	// Summary counts everyone's calls.
	Summary(ctx context.Context, f SummaryFilter) (SummaryCounts, error)
	// ReachedSince counts the calls that started at or after since and reached a server
	// (domain.ReachedOutcomes), by server, in no order.
	ReachedSince(ctx context.Context, since time.Time) ([]domain.ServerDay, error)
	// DeleteOlderThan removes entries that started before t and returns how many.
	DeleteOlderThan(ctx context.Context, t time.Time) (int64, error)
}

// QuotaRequest is one unit against a person's daily limit for a server.
type QuotaRequest struct {
	UserID string
	Server string
	// Day is the UTC day, YYYY-MM-DD.
	Day   string
	Limit int
}

// Quota is the daily counter store.
type Quota interface {
	// TryConsume counts one call and reports whether it fits the limit (one atomic statement; a
	// refused call counts nothing).
	TryConsume(ctx context.Context, r QuotaRequest) (ok bool, err error)
	// DeleteDaysBefore removes the counters of days before day (YYYY-MM-DD) and returns how many.
	DeleteDaysBefore(ctx context.Context, day string) (int64, error)
}

// ConcurrencyLimiter caps the calls one person has in flight at once (in this process).
type ConcurrencyLimiter interface {
	// Acquire takes one of the person's slots. ok is false when all of them are taken; otherwise
	// release gives the slot back and may be called more than once (only the first call counts).
	Acquire(userID string) (release func(), ok bool)
	// Limit is the number of slots per person, for the refusal's text.
	Limit() int
}

// Logger receives the failures the use cases absorb. Fields carry no secrets, no arguments and no
// error messages (kernel.ErrorLabel). *slog.Logger satisfies it.
type Logger interface {
	Error(msg string, args ...any)
}

// Deps is what the use cases need: ports and plain values, never the configuration.
type Deps struct {
	Catalog     ToolCatalog
	Credentials PersonalCredentials
	Validator   ArgsValidator
	CallLog     CallLog
	Quota       Quota
	Upstream    kernel.UpstreamClient
	Clock       kernel.Clock
	Logger      Logger
	Secrets     SecretComparer
	// Concurrency caps a person's calls in flight (MCP_MAX_CONCURRENT_PER_USER). Nil means no cap.
	Concurrency ConcurrencyLimiter
	// Envelopes seals the state the agent carries between requests (input exchanges, tasks). Nil
	// means none can be issued: an upstream's input request or task is answered as unsupported.
	Envelopes Envelopes
	// Metrics counts the calls, upstream errors, limiter refusals and failed call-log writes. Nil
	// means kernel.NoMetrics.
	Metrics kernel.Metrics

	// PublicURL is PUBLIC_URL; trailing slashes are removed where it is put into a text.
	PublicURL string
	// MaxResponseBytes is UPSTREAM_MAX_RESPONSE_BYTES.
	MaxResponseBytes int64
	// BaseContext ends when the process shuts down: calls in flight are cancelled then (and write
	// a transport_error row). A call is detached from its request's context, not from this one.
	// Nil means never.
	BaseContext context.Context
}

// Envelopes seals and opens the gateway's envelopes (domain.EnvelopePurpose) and digests what an
// envelope binds. Open reports false for anything this process did not seal for that purpose with
// a key it holds; the reason is never told apart.
type Envelopes interface {
	Seal(p domain.EnvelopePurpose, payload []byte) (kernel.Secret, error)
	Open(p domain.EnvelopePurpose, envelope kernel.Secret) (payload []byte, ok bool)
	// Digest is the SHA-256 of b in lower-case hex.
	Digest(b []byte) string
}

// PersonCatalog is what the meta-tools read of the catalog for a person: the servers the person may
// use (with the counts of tools they may use) and a tool the person may use now. *catalog.Service
// implements it; GetToolFor's DomainError codes not_found and invalid_tool_ref mean "not offered".
type PersonCatalog interface {
	ListServersFor(ctx context.Context, p Principal) ([]catalog.MemberServerView, error)
	GetToolFor(ctx context.Context, p Principal, ref string) (catalog.ToolView, error)
}

// PersonConnections is the person's connections to the servers that take personal credentials.
// *connections.Service implements it.
type PersonConnections interface {
	ListConnections(ctx context.Context, p Principal) ([]connections.ConnectionSummary, error)
}

// ToolSearch is the search over the tool index. *search.Service implements it.
type ToolSearch interface {
	SearchTools(ctx context.Context, query string, limit int, f search.ToolFilter) ([]search.ToolHit, error)
}

// MetaDeps is what list_servers, search_tools and describe_tool need: the other modules' public
// services and PUBLIC_URL (for the connections link).
type MetaDeps struct {
	Catalog     PersonCatalog
	Connections PersonConnections
	Search      ToolSearch
	// PublicURL is PUBLIC_URL (trailing slashes are removed in the link).
	PublicURL string
}
