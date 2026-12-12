package domain

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The tasks relay's rules (design Part D; the extension io.modelcontextprotocol/tasks of MCP
// 2026-07-28): an upstream's task reaches the agent under a taskId of the gateway's own (a sealed
// TaskHandle), and tasks/get, tasks/update and tasks/cancel are relayed with the upstream's id.

const (
	// MaxTaskTTL caps how long a task handle is honoured, whatever the upstream's ttlMs says.
	MaxTaskTTL = 7 * 24 * time.Hour
	// MinPollInterval is the least pollIntervalMs shown to the agent.
	MinPollInterval = time.Second
	// MaxUpstreamTaskID bounds the upstream's taskId the gateway keeps, in bytes.
	MaxUpstreamTaskID = 1024
)

// ResultTypeTask is the resultType of a CreateTaskResult.
const ResultTypeTask = "task"

// The statuses of a task.
const (
	TaskWorking       = "working"
	TaskInputRequired = "input_required"
	TaskCompleted     = "completed"
	TaskFailed        = "failed"
	TaskCancelled     = "cancelled"
)

// TaskHandle is the payload of a task envelope: whose task it is (builder-check answer 4: the
// person only), which tool started it (access is judged again on every request), the upstream's
// taskId and until when the handle is honoured.
type TaskHandle struct {
	UserID         string
	Server         string
	Tool           string
	UpstreamTaskID kernel.Secret
	ExpiresAt      time.Time
}

// taskPayload is the sealed JSON of a TaskHandle.
type taskPayload struct {
	V      int    `json:"v"`
	P      int    `json:"p"`
	UserID string `json:"u"`
	Server string `json:"s"`
	Tool   string `json:"tool"`
	TaskID string `json:"tid"`
	E      int64  `json:"e"`
}

// Encode is the payload to seal.
func (h TaskHandle) Encode() []byte {
	return mustMarshal(taskPayload{
		V: int(EnvelopeVersion), P: int(PurposeTask), UserID: h.UserID, Server: h.Server, Tool: h.Tool,
		TaskID: h.UpstreamTaskID.Reveal(), E: h.ExpiresAt.UnixMilli(),
	})
}

// DecodeTaskHandle reads a payload Encode wrote.
func DecodeTaskHandle(b []byte) (TaskHandle, error) {
	var p taskPayload
	if err := strictUnmarshal(b, &p); err != nil || p.V != int(EnvelopeVersion) || p.P != int(PurposeTask) || p.TaskID == "" {
		return TaskHandle{}, ErrBadEnvelope
	}
	return TaskHandle{
		UserID: p.UserID, Server: p.Server, Tool: p.Tool, UpstreamTaskID: kernel.NewSecret(p.TaskID),
		ExpiresAt: time.UnixMilli(p.E).UTC(),
	}, nil
}

// Accepts covers: a task request is accepted from the person who started the task, before the
// handle expires.
func (h TaskHandle) Accepts(now time.Time, userID string) bool {
	return h.UserID == userID && now.Before(h.ExpiresAt)
}

// TaskExpiry is when a handle issued at created stops being honoured: the upstream's ttlMs, at most
// MaxTaskTTL; no ttlMs (null, unlimited) or a negative one is MaxTaskTTL. The bound is compared in
// milliseconds before any conversion, so no ttlMs overflows the duration.
func TaskExpiry(created time.Time, ttlMs *int64) time.Time {
	return created.Add(time.Duration(ShownTTL(ttlMs)) * time.Millisecond)
}

// ShownTTL is the ttlMs shown to the agent (builder-check answer 6): the upstream's, at most
// MaxTaskTTL; null or negative is MaxTaskTTL.
func ShownTTL(ttlMs *int64) int64 {
	most := MaxTaskTTL.Milliseconds()
	if ttlMs == nil || *ttlMs < 0 || *ttlMs > most {
		return most
	}
	return *ttlMs
}

// ShownPoll is the pollIntervalMs shown to the agent: the upstream's, at least MinPollInterval;
// absent is MinPollInterval.
func ShownPoll(p *int64) int64 {
	least := MinPollInterval.Milliseconds()
	if p == nil || *p < least {
		return least
	}
	return *p
}

// TaskState is what the gateway reads of an upstream's task: the Task fields and, of a detailed
// task, the member of its status (inputRequests, result or error), raw.
type TaskState struct {
	UpstreamTaskID kernel.Secret
	Status         string
	StatusMessage  *string
	CreatedAt      string
	LastUpdatedAt  string
	TTLMs          *int64
	PollIntervalMs *int64
	InputRequests  json.RawMessage
	Result         json.RawMessage
	Error          json.RawMessage
	// ErrorCode is the error's integer code (status failed).
	ErrorCode int64
}

// ParseCreateTaskResult reads a CreateTaskResult (a Task); ok is false when it is malformed.
func ParseCreateTaskResult(raw []byte) (TaskState, bool) {
	s, _, ok := parseTask(raw)
	return s, ok
}

// ParseTaskResult reads a GetTaskResult (a detailed Task): the member of its status must be there
// (inputRequests an object, result an object, error an object with an integer code).
func ParseTaskResult(raw []byte) (TaskState, bool) {
	s, fields, ok := parseTask(raw)
	if !ok {
		return TaskState{}, false
	}
	switch s.Status {
	case TaskInputRequired:
		if !isKind(fields["inputRequests"], '{') {
			return TaskState{}, false
		}
		s.InputRequests = compact(fields["inputRequests"])
	case TaskCompleted:
		if !isKind(fields["result"], '{') {
			return TaskState{}, false
		}
		s.Result = fields["result"]
	case TaskFailed:
		var e struct {
			Code *json.Number `json:"code"`
		}
		if !isKind(fields["error"], '{') || json.Unmarshal(fields["error"], &e) != nil || e.Code == nil {
			return TaskState{}, false
		}
		code, err := e.Code.Int64()
		if err != nil {
			return TaskState{}, false
		}
		s.Error, s.ErrorCode = fields["error"], code
	}
	return s, true
}

func parseTask(raw []byte) (TaskState, map[string]json.RawMessage, bool) {
	fields := objectOf(raw)
	if fields == nil {
		return TaskState{}, nil, false
	}
	var s TaskState
	var id string
	if !isKind(fields["taskId"], '"') || json.Unmarshal(fields["taskId"], &id) != nil || id == "" || len(id) > MaxUpstreamTaskID {
		return TaskState{}, nil, false
	}
	s.UpstreamTaskID = kernel.NewSecret(id)
	if !stringField(fields, "status", &s.Status) || !knownStatus(s.Status) ||
		!stringField(fields, "createdAt", &s.CreatedAt) || !stringField(fields, "lastUpdatedAt", &s.LastUpdatedAt) {
		return TaskState{}, nil, false
	}
	if _, has := fields["statusMessage"]; has {
		var msg string
		if !stringField(fields, "statusMessage", &msg) {
			return TaskState{}, nil, false
		}
		s.StatusMessage = &msg
	}
	var ok bool
	if s.TTLMs, ok = nonNegativeInt(fields, "ttlMs", true); !ok {
		return TaskState{}, nil, false
	}
	if s.PollIntervalMs, ok = nonNegativeInt(fields, "pollIntervalMs", false); !ok {
		return TaskState{}, nil, false
	}
	return s, fields, true
}

func knownStatus(s string) bool {
	switch s {
	case TaskWorking, TaskInputRequired, TaskCompleted, TaskFailed, TaskCancelled:
		return true
	}
	return false
}

func stringField(fields map[string]json.RawMessage, key string, out *string) bool {
	raw := fields[key]
	return isKind(raw, '"') && json.Unmarshal(raw, out) == nil
}

// nonNegativeInt reads an optional integer >= 0; null is accepted (nil) only where nullable.
func nonNegativeInt(fields map[string]json.RawMessage, key string, nullable bool) (*int64, bool) {
	raw, has := fields[key]
	if !has {
		return nil, true
	}
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil, nullable
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return nil, false
	}
	v, err := n.Int64()
	if err != nil || v < 0 {
		return nil, false
	}
	return &v, true
}

// AgentJSON is the task as the agent sees it, under taskID (the gateway's envelope): taskId,
// status, statusMessage when the upstream sent one, createdAt, lastUpdatedAt, ttlMs (ShownTTL) and
// pollIntervalMs (ShownPoll), then the members of extra (a JSON object: inputRequests, result or
// error), in that order.
func (s TaskState) AgentJSON(taskID string, extra json.RawMessage) []byte {
	head := mustMarshal(struct {
		TaskID         string  `json:"taskId"`
		Status         string  `json:"status"`
		StatusMessage  *string `json:"statusMessage,omitempty"`
		CreatedAt      string  `json:"createdAt"`
		LastUpdatedAt  string  `json:"lastUpdatedAt"`
		TTLMs          int64   `json:"ttlMs"`
		PollIntervalMs int64   `json:"pollIntervalMs"`
	}{taskID, s.Status, s.StatusMessage, s.CreatedAt, s.LastUpdatedAt, ShownTTL(s.TTLMs), ShownPoll(s.PollIntervalMs)})
	inner := bytes.TrimSpace(compact(extra))
	if len(inner) < 2 || inner[0] != '{' || string(inner) == "{}" {
		return head
	}
	out := append(head[:len(head)-1:len(head)-1], ',')
	return append(out, inner[1:]...)
}

// FailedExtra is the error member of a failed task for the agent (coordinator ruling 1):
// {"error":{"code":<the upstream's>,"message":<TextUpstreamRejected of the upstream's message>}};
// the upstream's data is dropped.
func (s TaskState) FailedExtra(serverName string) []byte {
	var e struct {
		Message any `json:"message"`
	}
	_ = json.Unmarshal(s.Error, &e) // ParseTaskResult judged the object
	msg, _ := e.Message.(string)    // a message that is no string is an empty one
	text := TextUpstreamRejected(serverName, kernel.UpstreamRejection{Code: int(s.ErrorCode), Message: msg})
	return mustMarshal(struct {
		Error struct {
			Code    int64  `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{Error: struct {
		Code    int64  `json:"code"`
		Message string `json:"message"`
	}{s.ErrorCode, text}})
}

// TerminalOutcome is the call-log outcome of a task fetched in a terminal state: completed is the
// projected result's (ok or upstream_error), failed upstream_error, cancelled cancelled; ok is
// false while the task still runs (working, input_required).
func TerminalOutcome(s TaskState, projected *ToolResult) (CallOutcome, bool) {
	switch s.Status {
	case TaskCompleted:
		var isErr *bool
		if projected != nil {
			isErr = projected.IsError
		}
		return OutcomeOfResult(isErr), true
	case TaskFailed:
		return OutcomeUpstreamError, true
	case TaskCancelled:
		return OutcomeCancelled, true
	}
	return "", false
}
