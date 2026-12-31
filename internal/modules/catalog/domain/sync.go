package domain

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// SyncFailure is why a catalog synchronisation did not happen. The upstream kinds share their
// strings with kernel.UpstreamErrorKind.
type SyncFailure string

// The reasons a synchronisation did not happen.
const (
	FailureNeedsConnection SyncFailure = "needs_connection"
	// FailureCredentialsUnavailable means the admin's OAuth token needed a refresh and the OAuth
	// provider did not answer.
	FailureCredentialsUnavailable SyncFailure = "credentials_unavailable"
	FailureNoSecret               SyncFailure = "no_secret"
	// FailureInternal means an unexpected error inside the synchronisation; the details go to the log only.
	FailureInternal     SyncFailure = "internal"
	FailureUnauthorized SyncFailure = "unauthorized"
	FailureTimeout      SyncFailure = "timeout"
	FailureTooLarge     SyncFailure = "too_large"
	FailureTransport    SyncFailure = "transport"
	FailureRejected     SyncFailure = "rejected"
	// FailureTooManyTools means upstream listed more tools than SYNC_MAX_TOOLS allows: nothing is
	// stored, the tools stay as they were.
	FailureTooManyTools SyncFailure = "too_many_tools"
	// FailureUnsupportedProtocol means the upstream speaks no MCP version the gateway knows; its
	// text names the (filtered) versions the upstream offered (SyncProblem).
	FailureUnsupportedProtocol SyncFailure = "unsupported_protocol"
)

// Why an a2a server, which is synchronised from its agent's card, was not.
const (
	FailureBridgeNotReady     SyncFailure = "bridge_not_ready"
	FailureAgentCardUnread    SyncFailure = "agent_card_unreadable"
	FailureAgentNoDelegation  SyncFailure = "agent_no_delegation"
	FailureAgentAddressReview SyncFailure = "agent_address_review"
	// FailureAgentCard is a card or an address the rules refuse; the problem carries their text.
	FailureAgentCard SyncFailure = "agent_card_refused"
)

// SyncProblem is a failure with what its text needs besides the label: the versions an
// unsupported upstream offered (kernel.UpstreamError.Versions, already filtered to dates).
type SyncProblem struct {
	Failure  SyncFailure
	Versions []string
	// Refusal is the text of FailureAgentCard: the domain's own, which quotes nothing of the card.
	Refusal string
}

// SyncProblemOfCard is the problem a refusal of ParseAgentCard or ApplyAgentCard stands for.
func SyncProblemOfCard(err error) SyncProblem {
	var de *kernel.DomainError
	if errors.As(err, &de) {
		return SyncProblem{Failure: FailureAgentCard, Refusal: de.Message}
	}
	return Problem(FailureInternal)
}

// Problem is the problem of a failure that carries nothing else.
func Problem(f SyncFailure) SyncProblem { return SyncProblem{Failure: f} }

// Text is the text stored in last_sync_error and shown to admins.
func (p SyncProblem) Text() string {
	if p.Failure == FailureUnsupportedProtocol {
		return "the server supports no MCP version the gateway knows (server: " + strings.Join(p.Versions, ", ") + ")"
	}
	if p.Failure == FailureAgentCard {
		return p.Refusal
	}
	return SyncFailureText(p.Failure)
}

// SyncProblemOfUpstream is the problem an upstream error stands for: the unsupported-version
// failure (Versions set) or the failure of its kind.
func SyncProblemOfUpstream(ue *kernel.UpstreamError) SyncProblem {
	if ue.Versions != nil {
		return SyncProblem{Failure: FailureUnsupportedProtocol, Versions: ue.Versions}
	}
	return Problem(SyncFailureOfUpstream(ue.Kind))
}

// MergeSkipped appends to skipped (the over-long descriptions) the names of the tools upstream
// listed with an invalid x-mcp-header, in upstream order, each name once.
func MergeSkipped(skipped []string, dropped []kernel.UpstreamDroppedTool) []string {
	out := append([]string{}, skipped...)
	for _, d := range dropped {
		if name := reportedName(d.Name); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// reportedName is the name a skipped tool is reported by (the audit log): the upstream's, with each
// NUL, which the database cannot store, shown as U+FFFD.
func reportedName(name string) string { return strings.ReplaceAll(name, "\x00", "\uFFFD") }

// ProtocolChanged reports whether the version stored before a synchronisation and the one it
// found are both known and differ. A first detection (nothing stored) is not a change.
func ProtocolChanged(stored *string, found string) bool {
	return stored != nil && *stored != "" && found != "" && *stored != found
}

// SyncFailureText is the text stored in last_sync_error and shown to admins: no upstream
// details, no secrets. An unknown failure reads as an internal one.
func SyncFailureText(f SyncFailure) string {
	switch f {
	case FailureNeedsConnection:
		return "An administrator needs to connect this server"
	case FailureCredentialsUnavailable:
		return "The OAuth provider is unavailable"
	case FailureNoSecret:
		return "The server secret is not set"
	case FailureUnauthorized:
		return "Upstream rejected the credentials (HTTP 401)"
	case FailureTimeout:
		return "Upstream did not respond in time"
	case FailureTooLarge:
		return "The upstream response exceeds the allowed size"
	case FailureTransport:
		return "Could not reach the upstream"
	case FailureRejected:
		return "Upstream answered tools/list with a JSON-RPC error"
	case FailureTooManyTools:
		return "Upstream lists more tools than SYNC_MAX_TOOLS allows"
	case FailureBridgeNotReady:
		return "the bridge is not ready in the agents registry"
	case FailureAgentCardUnread:
		return "the agent card cannot be read"
	case FailureAgentNoDelegation:
		return "the agent does not accept calls on behalf of a person"
	case FailureAgentAddressReview:
		return "the agent's address waits for an administrator's approval"
	default: // FailureInternal and anything unknown
		return "Internal sync error"
	}
}

// ScheduledFailureIsNew reports whether a scheduled synchronisation that failed with f tells an
// administrator something: its text differs from previous, the server's last_sync_error before
// this run (nil after a success or before any attempt). Only such a run is audited, so an upstream
// that stays down leaves one record, not one per scheduled run; the sync state is recorded every
// time. An administrator's run is always audited.
func ScheduledFailureIsNew(previous *string, p SyncProblem) bool {
	return previous == nil || *previous != p.Text()
}

// SyncFailureOfUpstream maps an upstream error kind to the failure; an unknown kind is a
// transport failure.
func SyncFailureOfUpstream(k kernel.UpstreamErrorKind) SyncFailure {
	switch k {
	case kernel.UpstreamUnauthorized:
		return FailureUnauthorized
	case kernel.UpstreamTimeout:
		return FailureTimeout
	case kernel.UpstreamTooLarge:
		return FailureTooLarge
	case kernel.UpstreamRejected:
		return FailureRejected
	default:
		return FailureTransport
	}
}

// MaxDescriptionUnits is the longest tool description a synchronisation stores, in UTF-16 code
// units (as the catalog's other lengths). A longer one is skipped, not cut.
const MaxDescriptionUnits = 8000

// SyncAuditNameLimit is how many tool names one list of a server.sync audit record holds at most.
const SyncAuditNameLimit = 50

// LimitSnapshots applies the catalog's limits to an upstream tools/list. More than maxTools
// entries refuse the whole synchronisation (FailureTooManyTools, nothing kept, nothing skipped).
// Otherwise a tool whose description is longer than MaxDescriptionUnits is left out of kept and
// its name is in skipped, in upstream order; every other tool is kept, in upstream order. One
// oversized description never fails the synchronisation of the others. A tool with a NUL in any of
// its texts is skipped too: the database stores none, and would refuse the whole list.
func LimitSnapshots(in []ToolSnapshot, maxTools int) (kept []ToolSnapshot, skipped []string, failure SyncFailure) {
	if len(in) > maxTools {
		return []ToolSnapshot{}, []string{}, FailureTooManyTools
	}
	kept, skipped = make([]ToolSnapshot, 0, len(in)), []string{}
	for _, s := range in {
		if utf16Len(s.Description) > MaxDescriptionUnits || s.hasNUL() {
			skipped = append(skipped, reportedName(s.Name))
			continue
		}
		kept = append(kept, s)
	}
	return kept, skipped, ""
}

// SyncAuditNames is the tool names of refs ("<server>.<tool>", split at the first dot) for an
// audit record: at most limit of them, in the given order; never nil.
func SyncAuditNames(refs []string, limit int) []string {
	out := []string{}
	for _, ref := range refs {
		if len(out) >= limit {
			break
		}
		if _, name, ok := strings.Cut(ref, "."); ok {
			out = append(out, name)
		} else {
			out = append(out, ref)
		}
	}
	return out
}

// PersonalCredentialFailure is why a person's own credential to a server could not be had (the
// connections module's answer).
type PersonalCredentialFailure string

// The reasons a personal credential could not be had.
const (
	CredentialNeedsConnection PersonalCredentialFailure = "needs_connection"
	CredentialExpired         PersonalCredentialFailure = "expired"
	CredentialUnavailable     PersonalCredentialFailure = "unavailable"
)

// FailureOfCredential maps the answer of the connections module: a missing or expired connection needs the admin to connect; an OAuth
// provider that could not be reached to renew it is credentials_unavailable, not the admin's to fix.
func FailureOfCredential(f PersonalCredentialFailure) SyncFailure {
	if f == CredentialUnavailable {
		return FailureCredentialsUnavailable
	}
	return FailureNeedsConnection
}

// MayLend reports whether the owner's personal connection is used for a synchronisation only while they are an
// enabled admin (a demoted or disabled admin's connection is not used any more). Nobody (the
// scheduler on a server no admin synchronised) lends nothing.
func MayLend(owner *string, isActiveAdmin bool) bool { return owner != nil && isActiveAdmin }

// SyncRecord is the outcome of one synchronisation attempt, as stored on the server. StartedAt
// orders attempts: an older attempt never overwrites a newer one. SyncedBy is set only by a
// successful run an admin started (it becomes the scheduler's credentials owner).
type SyncRecord struct {
	StartedAt time.Time
	Error     *string
	SyncedBy  *string
	// Protocol is the MCP version the upstream spoke in a successful attempt; nil in a failure
	// and when unknown, and then the stored version stays.
	Protocol *string
	// ToolsListChanged is whether the upstream announced tools.listChanged (design Part H); written
	// with Protocol (a success that names one), else the stored value stays.
	ToolsListChanged *bool
}

// WithListChanged returns the record carrying whether the upstream announced tool-list changes.
// It counts only with a protocol (a success that learned one): otherwise it is dropped.
func (r SyncRecord) WithListChanged(listChanged bool) SyncRecord {
	if r.Protocol != nil {
		r.ToolsListChanged = &listChanged
	}
	return r
}

// SyncSuccess records a successful attempt; startedBy is nil for the scheduler, protocol is the
// MCP version the upstream answered with ("" = not known).
func SyncSuccess(startedBy *string, startedAt time.Time, protocol string) SyncRecord {
	rec := SyncRecord{StartedAt: startedAt, SyncedBy: copyString(startedBy)}
	if protocol != "" {
		rec.Protocol = &protocol
	}
	return rec
}

// SyncFailureRecord records a failed attempt with the failure's text; it names nobody.
func SyncFailureRecord(p SyncProblem, startedAt time.Time) SyncRecord {
	text := p.Text()
	return SyncRecord{StartedAt: startedAt, Error: &text}
}

func copyString(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}
