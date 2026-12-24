package http

import (
	"context"
	"encoding/json"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// The tasks extension on the modern /mcp (design Part D, io.modelcontextprotocol/tasks): tasks/get,
// tasks/update and tasks/cancel of a task an upstream created for a call_tool, under the gateway's
// taskId. Only a 2026-07-28 request reaches here; the classic era answers them -32601 as before.

const (
	codeInternal         = -32603
	msgMissingCapability = "Missing required client capability"
)

// taskNotFound is the extension's "Task not found" text per method.
var taskNotFound = map[string]string{
	kernel.TaskMethodGet:    "Failed to retrieve task: Task not found",
	kernel.TaskMethodUpdate: "Failed to update task: Task not found",
	kernel.TaskMethodCancel: "Failed to cancel task: Task not found",
}

// missingTasks is the -32021 data of a request from a client that did not declare the extension.
var missingTasks = struct {
	RequiredCapabilities json.RawMessage `json:"requiredCapabilities"`
}{json.RawMessage(`{"extensions":{"` + domain.TasksExtension + `":{}}}`)}

// taskRequest serves tasks/get, tasks/update and tasks/cancel: the client must declare the
// extension on the request (else -32021), params.taskId must be a string (else not found) and a
// tasks/update's params.inputResponses an object of at most domain.MaxInputResponses bytes.
// Not found is -32602 with the extension's text; any other refusal is -32603 with the call's text
// (coordinator rulings 3 and 4).
func (x *exchange) taskRequest(m message) outcome {
	caps := m.clientCapabilities()
	if !domain.TasksDeclared(caps) {
		return outcome{err: &rpcErr{Code: codeMissingCapab, Message: msgMissingCapability, Data: missingTasks}}
	}
	notFound := outcome{err: &rpcErr{Code: codeInvalidParams, Message: taskNotFound[m.method]}}
	var id string
	if raw := m.params["taskId"]; httpx.JSONKind(raw) != "string" || json.Unmarshal(raw, &id) != nil {
		return notFound
	}
	c := gateway.TaskCommand{Principal: x.p, ClientCapabilities: caps, TaskID: kernel.NewSecret(id)}
	var run func(context.Context, gateway.TaskCommand) (gateway.TaskReply, error)
	switch m.method {
	case kernel.TaskMethodGet:
		run = x.h.d.Gateway.TaskGet
	case kernel.TaskMethodUpdate:
		raw, present := m.params["inputResponses"]
		if !present || httpx.JSONKind(raw) != "object" || len(raw) > domain.MaxInputResponses {
			return outcome{err: &rpcErr{Code: codeInvalidParams, Message: msgInvalidInputResponses}}
		}
		c.InputResponses = raw
		run = x.h.d.Gateway.TaskUpdate
	default:
		run = x.h.d.Gateway.TaskCancel
	}
	reply, err := run(x.spanCtx, c)
	switch {
	case err != nil:
		x.h.log.ErrorContext(x.spanCtx, "mcp task request failed", "method", m.method, logging.ErrAttr(err))
		return outcome{err: &rpcErr{Code: codeInternal, Message: msgInternal}, unexpected: true}
	case reply.Failure != nil && reply.Failure.NotFound:
		return notFound
	case reply.Failure != nil:
		return outcome{err: &rpcErr{Code: codeInternal, Message: reply.Failure.Text}}
	}
	return outcome{result: reply.JSON}
}
