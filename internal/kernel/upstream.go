package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"time"
)

// The port to an upstream MCP server (Streamable HTTP), mirroring v1.0.1:apps/server/src/shared-kernel/upstream.ts.
// The implementation lives in internal/platform/upstream; catalog (synchronisation) and gateway
// (call_tool) use it.

// UpstreamHeaders are request headers that carry credentials: header name to value. Every way of
// printing it (fmt with any verb, slog, JSON, text) shows the header names with "[redacted]" for
// the values, and each value is a Secret, so a map held where fmt cannot call these methods (an
// unexported field of another struct) shows no value either. Read a value with Reveal.
type UpstreamHeaders map[string]Secret

const redactedValue = "[redacted]"

func (h UpstreamHeaders) redacted() map[string]string {
	out := make(map[string]string, len(h))
	for name := range h {
		out[name] = redactedValue
	}
	return out
}

// String shows the names only.
func (h UpstreamHeaders) String() string { return fmt.Sprint(h.redacted()) }

// GoString shows the names only (the %#v form).
func (h UpstreamHeaders) GoString() string {
	return "kernel.UpstreamHeaders" + fmt.Sprintf("%#v", h.redacted())[len("map[string]string"):]
}

// Format prints the redacted form for every verb.
func (h UpstreamHeaders) Format(f fmt.State, verb rune) {
	if verb == 'v' && f.Flag('#') {
		_, _ = io.WriteString(f, h.GoString())
		return
	}
	_, _ = io.WriteString(f, h.String())
}

// LogValue is the slog form: a group of name = [redacted].
func (h UpstreamHeaders) LogValue() slog.Value {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	attrs := make([]slog.Attr, len(names))
	for i, name := range names {
		attrs[i] = slog.String(name, redactedValue)
	}
	return slog.GroupValue(attrs...)
}

// MarshalJSON writes {"Name":"[redacted]"}.
func (h UpstreamHeaders) MarshalJSON() ([]byte, error) { return json.Marshal(h.redacted()) }

// MarshalText writes the redacted form as text.
func (h UpstreamHeaders) MarshalText() ([]byte, error) { return []byte(h.String()), nil }

// UpstreamTarget is where and how to reach an upstream for one operation. Headers already carry
// the credentials (as Secrets: printing a target shows none).
type UpstreamTarget struct {
	URL              string
	Headers          UpstreamHeaders
	Timeout          time.Duration // one deadline for the whole operation
	MaxResponseBytes int64         // all responses of the operation together
	Protocol         string        // the stored protocol version of the server; "" = unknown
}

// UpstreamDroppedTool is a listed tool the client refused to hand on, with a short reason label.
type UpstreamDroppedTool struct {
	Name, Reason string
}

// UpstreamToolList is the answer of ListTools: the tools, the protocol version the operation
// ended up speaking, and the tools dropped as invalid.
type UpstreamToolList struct {
	Tools    []UpstreamTool
	Protocol string
	Dropped  []UpstreamDroppedTool
	// ToolsListChanged: the upstream announced capabilities.tools.listChanged true (in initialize,
	// or in server/discover in the 2026-07-28 era), so it may send notifications/tools/list_changed.
	ToolsListChanged bool
}

// UpstreamTool is a tool as upstream tools/list describes it. The schemas and annotations are
// the raw JSON as upstream sent them, so nothing is lost or invented: a nil field was absent,
// a non-nil one (even "null" or "{}") was present. InputSchema is always present.
type UpstreamTool struct {
	Name         string
	Title        *string // nil: absent
	Description  *string // nil: absent
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage // nil: absent
	Annotations  json.RawMessage // nil: absent
}

// UpstreamCallResult is the upstream tools/call result as raw JSON ({"content": [...],
// "structuredContent": ..., "isError": ...}); the gateway hands it to the agent unchanged.
type UpstreamCallResult = json.RawMessage

// UpstreamClient is the port. Each operation is its own MCP session: nothing, credentials
// included, is shared between operations.
type UpstreamClient interface {
	// ListTools returns every page of tools/list.
	ListTools(ctx context.Context, target UpstreamTarget) (UpstreamToolList, error)
	// CallTool calls one tool (see UpstreamCall) and says which era the operation spoke.
	CallTool(ctx context.Context, target UpstreamTarget, call UpstreamCall) (UpstreamCallAnswer, error)
	// TaskRequest sends one request of the tasks extension (tasks/get, tasks/update or
	// tasks/cancel; any other method is refused before anything is sent) with params (a JSON
	// object) and the client capabilities given, in the 2026-07-28 era only: an upstream that
	// does not speak it, or whose cached era is the classic one, is kind transport. The result
	// object is returned as sent; failures are classified as CallTool's.
	TaskRequest(ctx context.Context, target UpstreamTarget, method string, params, clientCapabilities json.RawMessage) (json.RawMessage, error)
}

// The methods of the tasks extension (io.modelcontextprotocol/tasks).
const (
	TaskMethodGet    = "tasks/get"
	TaskMethodUpdate = "tasks/update"
	TaskMethodCancel = "tasks/cancel"
)

// UpstreamCall is one tools/call. InputSchema is the tool's stored schema (nil: unknown),
// Arguments the raw JSON object (nil or empty: none). The other fields are sent in the 2026-07-28
// era only, a classic operation sends none of them: ClientCapabilities is the object declared as
// io.modelcontextprotocol/clientCapabilities (nil: {}), InputResponses the params.inputResponses
// sent verbatim (nil: absent) and RequestState the params.requestState (unset: absent) of a
// retry after an input_required result.
type UpstreamCall struct {
	Name               string
	InputSchema        json.RawMessage
	Arguments          json.RawMessage
	ClientCapabilities json.RawMessage
	InputResponses     json.RawMessage
	RequestState       Secret
}

// UpstreamCallAnswer is the tools/call result exactly as upstream sent it and whether the
// operation spoke the 2026-07-28 revision.
type UpstreamCallAnswer struct {
	Result UpstreamCallResult
	Modern bool
}

// UpstreamWatcher follows an upstream's tool-list changes (design Part H): one long-lived stream,
// a subscriptions/listen stream in the 2026-07-28 era, the session's GET event stream before it.
type UpstreamWatcher interface {
	// WatchTools blocks while the stream is open and returns when it ends: nil when the upstream
	// ended it (a graceful closure or the end of the stream), ErrNoUpstreamStream when the
	// upstream offers none, an *UpstreamError for a failure, or the context's error wrapped.
	// The setup (a probe, initialize, the stream's first answer) is bounded by target.Timeout and
	// target.MaxResponseBytes; the open stream by nothing but its events' size.
	WatchTools(ctx context.Context, target UpstreamTarget, h UpstreamWatchHandlers) error
}

// UpstreamWatchHandlers are called on WatchTools' reading goroutine and must not block.
type UpstreamWatchHandlers struct {
	// Established is called once, when the stream is open (nil: not called).
	Established func()
	// Changed is called for each notifications/tools/list_changed.
	Changed func()
}

// ErrNoUpstreamStream is the answer of an upstream that offers no change stream (the GET answered 405 or not as an
// event stream, subscriptions/listen refused or acknowledged without toolsListChanged).
var ErrNoUpstreamStream = errors.New("upstream offers no change stream")

// UpstreamErrorKind classifies a failure to use an upstream.
type UpstreamErrorKind string

// UpstreamUnauthorized: upstream answered HTTP 401. UpstreamTimeout: the operation's deadline
// passed. UpstreamTooLarge: the answers exceeded MaxResponseBytes. UpstreamTransport: network
// failure, any other non-2xx, a redirect, a malformed answer. UpstreamRejected: upstream answered
// the request with a JSON-RPC error (unknown tool, invalid params, an error of its handler), an
// answer rather than a transport failure.
const (
	UpstreamUnauthorized UpstreamErrorKind = "unauthorized"
	UpstreamTimeout      UpstreamErrorKind = "timeout"
	UpstreamTooLarge     UpstreamErrorKind = "too_large"
	UpstreamTransport    UpstreamErrorKind = "transport"
	UpstreamRejected     UpstreamErrorKind = "rejected"
)

// UpstreamRejection is the JSON-RPC error upstream answered with. Message is upstream's text:
// for the agent only, never for logs, audit or error strings.
type UpstreamRejection struct {
	Code    int
	Message string
}

// UpstreamError means an upstream could not be used. Error() is a fixed text per kind: it
// carries no upstream body, header, URL or credential, and not the rejection's message, which is
// reachable only through the Rejection field. Rejection is set for UpstreamRejected only.
type UpstreamError struct {
	Kind      UpstreamErrorKind
	Rejection *UpstreamRejection
	Versions  []string // the unsupported-version failure only: what the upstream offered
}

const maxOfferedVersions = 5

// UnsupportedProtocolError is the transport failure of an upstream that speaks no MCP version the
// gateway knows. Versions keeps the offered strings shaped like a date, at most five, in order.
func UnsupportedProtocolError(offered []string) *UpstreamError {
	kept := []string{}
	for _, v := range offered {
		if len(kept) == maxOfferedVersions {
			break
		}
		if isVersionShaped(v) {
			kept = append(kept, v)
		}
	}
	return &UpstreamError{Kind: UpstreamTransport, Versions: kept}
}

func isVersionShaped(v string) bool {
	if len(v) != 10 {
		return false
	}
	for i := 0; i < 10; i++ {
		c := v[i]
		if i == 4 || i == 7 {
			if c != '-' {
				return false
			}
		} else if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// NewUpstreamError builds an error of a kind other than UpstreamRejected (see
// RejectedUpstreamError).
func NewUpstreamError(kind UpstreamErrorKind) *UpstreamError { return &UpstreamError{Kind: kind} }

// RejectedUpstreamError is the error for a JSON-RPC error answer.
func RejectedUpstreamError(code int, message string) *UpstreamError {
	return &UpstreamError{Kind: UpstreamRejected, Rejection: &UpstreamRejection{Code: code, Message: message}}
}

// Error is the same text for every error of a kind (the rejection adds only its numeric code).
func (e *UpstreamError) Error() string {
	switch e.Kind {
	case UpstreamUnauthorized:
		return "upstream answered 401"
	case UpstreamTimeout:
		return "upstream did not answer in time"
	case UpstreamTooLarge:
		return "upstream answer exceeds the size limit"
	case UpstreamRejected:
		if e.Rejection != nil {
			return fmt.Sprintf("upstream rejected the request (JSON-RPC %d)", e.Rejection.Code)
		}
		return "upstream rejected the request"
	default:
		return "upstream transport error"
	}
}

// Code is the kind, the short value-free code ErrorLabel appends.
func (e *UpstreamError) Code() string { return string(e.Kind) }

// AsUpstreamError finds an UpstreamError anywhere in err's wrap chain.
func AsUpstreamError(err error) (*UpstreamError, bool) {
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return ue, true
	}
	return nil, false
}
