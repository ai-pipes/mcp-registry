// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// Principal is who is acting: the identity module's principal.
type Principal = identity.Principal

// ToolView is a tool of the catalog as Catalog answers it. The http layer may not import the
// catalog module; its tests fake Catalog through this name.
type ToolView = catalog.ToolView

// Catalog is the catalog module's service as code mode uses it.
type Catalog interface {
	// GetToolFor is a tool the person may use right now.
	GetToolFor(ctx context.Context, p Principal, ref string) (catalog.ToolView, error)
	// ListServerTools is the admin list of a server's tools (admins only, hidden ones included,
	// with output schema, annotations and the content checks' findings); an unknown server is
	// not_found.
	ListServerTools(ctx context.Context, p Principal, slug string) ([]catalog.ToolView, error)
}

// Digester hashes behind a port (crypto lives in infra).
type Digester interface {
	// DigestJSON is the lower-case hex SHA-256 of the canonical JSON of raw.
	DigestJSON(raw []byte) (string, error)
	// DigestBytes is the lower-case hex SHA-256 of b as it is (a script).
	DigestBytes(b []byte) string
}

// Gateway is the gateway module's service as code mode uses it: every tool call of a script is a
// call_tool of the person.
type Gateway interface {
	CallTool(ctx context.Context, c gateway.CallToolCommand) (gateway.CallToolAnswer, error)
}

// ErrRunnerUnavailable wraps every failure of the code runner: none free, refused, gone.
var ErrRunnerUnavailable = errors.New("codemode: code runner unavailable")

// ErrAnswerTooLarge is a tool answer over the run's answerBytes: a limit, not a contract violation.
var ErrAnswerTooLarge = errors.New("codemode: the answer is too large")

// AnswerViolation is a tool answer that does not match its contract: where and what was expected,
// never the value.
type AnswerViolation struct{ Pointer, Expected string }

func (e *AnswerViolation) Error() string {
	return "codemode: the answer does not match its contract at " + pointerText(e.Pointer) + ": expected " + e.Expected
}

// pointerText is a JSON Pointer for a message: "(root)" for the whole value.
func pointerText(p string) string {
	if p == "" {
		return "(root)"
	}
	return p
}

// AnswerDecoder takes a tool's value out of its answer and validates it against the variant's
// output schema, failing closed (design 7.2 steps 5 and 6).
type AnswerDecoder interface {
	// Decode is the value of an answer: decode is the contract's (structured or json-text), output
	// the variant's output schema, content and structured the answer's. An answer over maxBytes
	// (the run's answerBytes) is ErrAnswerTooLarge, one that does not match is *AnswerViolation.
	Decode(decode string, output []byte, content, structured json.RawMessage, maxBytes int) (json.RawMessage, error)
}

// StartRequest starts a run on the code runner (design 8).
type StartRequest struct {
	RunID, Script, Stubs string
	// Functions are the names the script may call.
	Functions []string
	// Limits are the run's snapshot: the runner enforces its cpuMs, memoryBytes and resultBytes,
	// and an idle time derived from its runTimeoutMs.
	Limits domain.Limits
}

// Reply is the outcome of a tool call the script made: a value, or a failure the script sees as a
// RuntimeError with Message.
type Reply struct {
	OK      bool
	Value   json.RawMessage
	Message string
}

// The types of a Step.
const (
	StepCall   = "call"
	StepDone   = "done"
	StepFailed = "failed"
)

// Step is what the runner answers: a tool call the script waits on, its result, or why it failed.
type Step struct {
	Type      string // StepCall, StepDone or StepFailed
	Seq       int64
	Function  string
	Arguments map[string]json.RawMessage
	Line      int
	Result    json.RawMessage
	// Kind, Message and Limit of a failed step.
	Kind, Message, Limit string
}

// Runner starts runs on the code runner. Its errors wrap ErrRunnerUnavailable.
type Runner interface {
	Start(ctx context.Context, r StartRequest) (Run, Step, error)
}

// Run is a started run, paused at a call.
type Run interface {
	// Resume answers the call with seq. An error is final (a 409 too): it is never retried.
	Resume(ctx context.Context, seq int64, r Reply) (Step, error)
	// Cancel drops the run (DELETE), bounded and best effort.
	Cancel(ctx context.Context)
}

// Deps is what the use cases need. The composition fills it.
type Deps struct {
	Catalog  Catalog
	Gateway  Gateway
	Registry Registry
	Runs     RunLog
	Runner   Runner
	Answers  AnswerDecoder
	Digest   Digester
	// Settings are the administrator's limits, cached. Required: nil is a wiring error, never "no
	// limits" (ExecuteCode refuses to run, Settings.Limits panics).
	Settings *Settings
	Clock    kernel.Clock
	Logger   *slog.Logger
	// Licensed is true while the licence counts and lists code_mode.
	Licensed func() bool
	// Stopping is closed when the server shuts down; nil for the CLI.
	Stopping <-chan struct{}
	// RunTimeout overrides how long a run may take; 0 is the run's runTimeoutMs (tests set less).
	RunTimeout time.Duration
}

// StoredContract is an imported contract of one tool (ee_codemode.contracts).
type StoredContract struct {
	Server, Tool string
	// Contract is the canonical ToolContract. It is stored as jsonb: read back it is the same JSON
	// value, not the same bytes, so its hash is SHA256, never recomputed from it.
	Contract                                  json.RawMessage
	SHA256, PackName, PackVersion, ImportedBy string
	ImportedAt                                time.Time
}

// EnabledTool is the decision to enable a tool (ee_codemode.tools): the contract and the input
// schema it was enabled against, whether the administrator confirmed that it only reads, its
// recent contract violations (oldest first, each with the person whose run met it), and when it
// became violated (nil: it is not).
type EnabledTool struct {
	Server, Tool, ContractSHA256, InputSHA256 string
	Paging                                    json.RawMessage // nil for a pinned contract; `"none"` or a Paging object for an upstream one
	ConfirmedReadsOnly                        bool
	EnabledBy                                 string
	EnabledAt                                 time.Time
	Violations                                []domain.Violation
	ViolatedAt                                *time.Time
}

// RunRecord is one run in the run log (ee_codemode.runs). It never holds the script, its
// arguments or its result: only the script's hash and size and the functions it called.
type RunRecord struct {
	ID, UserID, TokenID, RequestID string // TokenID, RequestID "" = NULL; ID "" = assigned by the store
	StartedAt                      time.Time
	Duration                       time.Duration
	CodeSHA256                     string
	CodeBytes                      int
	Functions                      []string
	Calls                          int
	Outcome                        domain.Outcome
}

// ListRunsQuery is one page of the run log, newest first. Before (with BeforeID, the last row of
// the previous page) is the cursor; without BeforeID every run started at Before is skipped too.
type ListRunsQuery struct {
	Before   *time.Time
	BeforeID *string
	Limit    int
}

// Registry keeps the imported contracts and the enabled tools. A write carries its audit records
// in fx and stores them in its own transaction; it has no events.
type Registry interface {
	// Contracts are a server's contracts, by tool.
	Contracts(ctx context.Context, server string) ([]StoredContract, error)
	// Enabled are the enabled tools of server ("" = every server), by server and tool.
	Enabled(ctx context.Context, server string) ([]EnabledTool, error)
	// ReplaceContracts makes rows a server's whole set of contracts.
	ReplaceContracts(ctx context.Context, server string, rows []StoredContract, fx kernel.Effects) error
	// Enable stores t, replacing an earlier decision; violations start empty and the tool is not
	// violated.
	Enable(ctx context.Context, t EnabledTool, fx kernel.Effects) error
	// Disable removes a tool's decision; false (and no audit) when it had none.
	Disable(ctx context.Context, server, tool string, fx kernel.Effects) (bool, error)
	// AddViolation records the contract violation v of an enabled tool by domain.AddViolation, in
	// one transaction, and sets ViolatedAt to v.At when the tool becomes violated. A tool that is
	// not enabled is left alone.
	AddViolation(ctx context.Context, server, tool string, v domain.Violation) error
}

// RunLog keeps the run slots (the runs in progress, across every replica) and the run log.
type RunLog interface {
	// AcquireSlot inserts a slot of the person and returns its run id (gen_random_uuid, lower
	// case). With a cap (limit not nil) it first counts the person's slots younger than window
	// under a transaction-level advisory lock on the person, and inserts none (ok false) when there
	// are *limit of them or more (a cap of 0 or less refuses every run). With limit nil (the cap
	// off) nothing is counted and the slot is always inserted: it still tracks the run. The slot's
	// time and the window come from the store's clock, one for every replica, never from a
	// replica's.
	AcquireSlot(ctx context.Context, userID string, limit *int, window time.Duration) (runID string, ok bool, err error)
	// RefreshSlot sets a run's slot time to the store's clock now (the run is about to start); a
	// slot already gone is not an error.
	RefreshSlot(ctx context.Context, runID string) error
	// ReleaseSlot removes a run's slot; a slot already gone is not an error.
	ReleaseSlot(ctx context.Context, runID string) error
	// Record writes a finished run.
	Record(ctx context.Context, r RunRecord) error
	// List is one page of the run log, newest first.
	List(ctx context.Context, q ListRunsQuery) ([]RunRecord, error)
	// Prune deletes the runs started before before and the slots older than window by the store's
	// clock; runs is how many runs it deleted.
	Prune(ctx context.Context, before time.Time, window time.Duration) (runs int64, err error)
}
