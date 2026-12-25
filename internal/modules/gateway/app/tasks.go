package app

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// The tasks relay (design Part D; the extension io.modelcontextprotocol/tasks of MCP 2026-07-28).
// An upstream that answers call_tool with a task reaches an agent that declared the extension as
// a Task under a taskId of the gateway's own: a sealed domain.TaskHandle (the person, the tool,
// the upstream's taskId, an expiry). tasks/get, tasks/update and tasks/cancel open it, judge the
// tool and the person's access again and send the upstream its own taskId.

// TaskAnswer is a Task for the agent (domain.TaskState.AgentJSON), or a task request's empty
// answer ({}).
type TaskAnswer struct {
	JSON []byte
}

// TaskCommand is one task request of an agent: who, the agent's client capabilities, the taskId
// it presented (the gateway's envelope) and, for tasks/update, its inputResponses as sent.
type TaskCommand struct {
	Principal          Principal
	ClientCapabilities json.RawMessage
	TaskID             kernel.Secret
	InputResponses     json.RawMessage
}

// TaskReply is the answer to a task request: JSON (the result object), or Failure.
type TaskReply struct {
	JSON    []byte
	Failure *TaskFailure
}

// TaskFailure is a refused task request: NotFound (a taskId the gateway did not issue for this
// person, an expired one, a tool no longer usable, or one the upstream no longer knows), else the
// call's text of the failure.
type TaskFailure struct {
	NotFound bool
	Text     string
}

// onTaskCreated answers an upstream's CreateTaskResult. It is relayed only to an agent that
// declared the extension, in the modern era, with envelopes to seal it in; anything else (the
// upstream answered a task it was not offered, or a malformed one) is the server unavailable.
func onTaskCreated(d Deps, c CallToolCommand, x exchange, server *catalog.ServerCallTarget, tool string, raw json.RawMessage) (ended, error) {
	state, ok := domain.ParseCreateTaskResult(raw)
	if !ok || !domain.TasksDeclared(c.ClientCapabilities) || d.Envelopes == nil {
		return failed(domain.OutcomeTransportError, domain.TextTransport(server.Name)), nil
	}
	h := domain.TaskHandle{
		UserID: c.Principal.UserID, Server: server.Slug, Tool: tool,
		UpstreamTaskID: state.UpstreamTaskID, ExpiresAt: domain.TaskExpiry(x.now, state.TTLMs),
	}
	env, err := d.Envelopes.Seal(domain.PurposeTask, h.Encode())
	if err != nil {
		return ended{}, err
	}
	return ended{outcome: domain.OutcomeTask, task: &TaskAnswer{JSON: state.AgentJSON(env.Reveal(), nil)}}, nil
}

// TaskGet relays tasks/get: the task's state under the presented taskId. A task found in a
// terminal state writes one call-log row (every such fetch) with its outcome.
func TaskGet(ctx context.Context, d Deps, c TaskCommand) (TaskReply, error) {
	return taskRequest(ctx, d, c, kernel.TaskMethodGet)
}

// TaskUpdate relays tasks/update with the agent's inputResponses.
func TaskUpdate(ctx context.Context, d Deps, c TaskCommand) (TaskReply, error) {
	return taskRequest(ctx, d, c, kernel.TaskMethodUpdate)
}

// TaskCancel relays tasks/cancel.
func TaskCancel(ctx context.Context, d Deps, c TaskCommand) (TaskReply, error) {
	return taskRequest(ctx, d, c, kernel.TaskMethodCancel)
}

var taskNotFound = TaskReply{Failure: &TaskFailure{NotFound: true}}

// taskRequest: the handle is opened and must be the person's and live (else not found, nothing
// sent); the tool must be usable by the person now and its server active (else not found); a slot
// of the person's calls in flight; the credentials; the upstream request (a 401 as a call's). No
// quota is spent. The request runs detached from the client, as a call does.
func taskRequest(ctx context.Context, d Deps, c TaskCommand, method string) (TaskReply, error) {
	ctx, span := kernel.TracerOr(d.Tracer).Start(ctx, "task_request", kernel.SpanInternal)
	defer span.End()
	now := d.Clock.Now()
	h, ok := openTask(d, c, now)
	if !ok {
		span.Fail("not_found")
		return taskNotFound, nil
	}
	startedAt := now.Truncate(time.Millisecond)
	call, cancel := detach(ctx, d.BaseContext)
	defer cancel()
	var to reached
	res, err := guardedTask(call, d, c, h, method, &to)
	if err != nil {
		describeCall(span, to, domain.OutcomeTransportError)
		return TaskReply{}, err
	}
	describeCall(span, to, res.outcome)
	if res.notFound {
		span.Fail("not_found")
	}
	if res.terminal {
		elapsed := max(0, d.Clock.Now().Truncate(time.Millisecond).Sub(startedAt))
		kernel.MetricsOr(d.Metrics).CallFinished(to.server, string(res.outcome), elapsed)
		record(call, d, CallLogEntry{
			UserID: c.Principal.UserID, TokenID: loggedTokenID(c.Principal),
			Server: domain.BoundName(h.Server), Tool: domain.BoundName(h.Tool),
			StartedAt: startedAt, DurationMs: elapsed.Milliseconds(), Outcome: res.outcome,
			RequestID: kernel.AuditContextOf(ctx).RequestID,
		})
	}
	switch {
	case res.notFound:
		return taskNotFound, nil
	case res.task != nil:
		return TaskReply{JSON: res.task.JSON}, nil
	}
	return TaskReply{Failure: &TaskFailure{Text: res.text}}, nil
}

// openTask opens the presented taskId: a task envelope the gateway sealed for this person, not
// expired.
func openTask(d Deps, c TaskCommand, now time.Time) (domain.TaskHandle, bool) {
	if d.Envelopes == nil {
		return domain.TaskHandle{}, false
	}
	payload, ok := d.Envelopes.Open(domain.PurposeTask, c.TaskID)
	if !ok {
		return domain.TaskHandle{}, false
	}
	h, err := domain.DecodeTaskHandle(payload)
	if err != nil || !h.Accepts(now, c.Principal.UserID) {
		return domain.TaskHandle{}, false
	}
	return h, true
}

// guardedTask is runTask with a panic turned into errCallPanicked (the caller answers Internal
// error.).
func guardedTask(ctx context.Context, d Deps, c TaskCommand, h domain.TaskHandle, method string, to *reached) (res ended, err error) {
	defer func() {
		if recover() != nil {
			res, err = ended{}, errCallPanicked{}
		}
	}()
	return runTask(ctx, d, c, h, method, to)
}

func runTask(ctx context.Context, d Deps, c TaskCommand, h domain.TaskHandle, method string, to *reached) (ended, error) {
	tool, ok, err := d.Catalog.ToolFor(ctx, c.Principal, h.Server+"."+h.Tool)
	if err != nil {
		return ended{}, err
	}
	if !ok {
		return ended{notFound: true}, nil
	}
	server, err := d.Catalog.ServerFor(ctx, tool.Server)
	if err != nil {
		return ended{}, err
	}
	if server == nil {
		return ended{notFound: true}, nil
	}
	*to = reached{server: server.Slug, tool: tool.Name}
	if d.Concurrency != nil {
		release, ok := d.Concurrency.Acquire(c.Principal.UserID)
		if !ok {
			kernel.MetricsOr(d.Metrics).LimiterHit(kernel.LimiterConcurrency)
			return failed(domain.OutcomeDeniedQuota, domain.TextTooManyCalls(d.Concurrency.Limit())), nil
		}
		defer release()
	}
	secret, denied, err := secretFor(ctx, d, server, c.Principal.UserID, false)
	if err != nil || denied != nil {
		return deniedOr(denied), err
	}
	params := taskParams(h.UpstreamTaskID, method, c.InputResponses)
	caps := domain.UpstreamCapabilities(c.ClientCapabilities)
	op := func(ctx context.Context, target kernel.UpstreamTarget) (ended, bool, error) {
		raw, err := d.Upstream.TaskRequest(ctx, target, method, params, caps)
		if err != nil {
			if ue, ok := kernel.AsUpstreamError(err); ok && ue.Kind == kernel.UpstreamRejected && ue.Rejection != nil && ue.Rejection.Code == codeInvalidParams {
				// The upstream answers an unknown or expired task with -32602 (the extension's
				// "Task not found"): to the agent, the gateway's own not found.
				kernel.MetricsOr(d.Metrics).UpstreamError(server.Slug, string(ue.Kind))
				return ended{notFound: true}, false, nil
			}
			return upstreamFailed(ctx, d, server, err)
		}
		if method != kernel.TaskMethodGet {
			return ended{task: &TaskAnswer{JSON: []byte("{}")}}, false, nil
		}
		return onTaskState(c, server, raw), false, nil
	}
	return send(ctx, d, server, c.Principal.UserID, op, secret)
}

// codeInvalidParams is JSON-RPC's invalid params, the code of the extension's "Task not found".
const codeInvalidParams = -32602

// taskParams are the upstream's params: its own taskId and, for tasks/update, the agent's
// inputResponses as sent.
func taskParams(id kernel.Secret, method string, responses json.RawMessage) json.RawMessage {
	out, _ := json.Marshal(id.Reveal()) // a string always marshals
	params := append([]byte(`{"taskId":`), out...)
	if method == kernel.TaskMethodUpdate && len(responses) > 0 {
		params = append(append(params, `,"inputResponses":`...), responses...)
	}
	return append(params, '}')
}

// onTaskState answers a tasks/get result: the task under the presented taskId. A completed task's
// result is projected as a call's; an input_required task is relayed only with input requests the
// agent declared; a failed task's error carries the call's rejection text (the upstream's data
// dropped). A terminal state is logged.
func onTaskState(c TaskCommand, server *catalog.ServerCallTarget, raw json.RawMessage) ended {
	unavailable := failed(domain.OutcomeTransportError, domain.TextTransport(server.Name))
	state, ok := domain.ParseTaskResult(raw)
	if !ok {
		return unavailable
	}
	var extra []byte
	var projected *domain.ToolResult
	switch state.Status {
	case domain.TaskCompleted:
		res, err := domain.ProjectUpstreamResult(state.Result)
		if err != nil {
			return unavailable
		}
		projected = &res
		extra = append(append([]byte(`{"result":`), res.JSON()...), '}')
	case domain.TaskInputRequired:
		if !domain.InputRequestsAllowed(state.InputRequests, c.ClientCapabilities) {
			return failed(domain.OutcomeUpstreamError, domain.TextInputUnsupported(server.Name))
		}
		extra = append(append([]byte(`{"inputRequests":`), state.InputRequests...), '}')
	case domain.TaskFailed:
		extra = state.FailedExtra(server.Name)
	}
	answer := ended{task: &TaskAnswer{JSON: state.AgentJSON(c.TaskID.Reveal(), extra)}}
	if outcome, terminal := domain.TerminalOutcome(state, projected); terminal {
		answer.outcome, answer.terminal = outcome, true
	}
	return answer
}
