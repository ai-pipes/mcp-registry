package http_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
)

const tasksCaps = `{"extensions":{"io.modelcontextprotocol/tasks":{}}}`

const serverInfoMeta = `"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mcp-registry","version":"1.0.1"}}`

func (e *env) taskRequest(t *testing.T, method, caps string, params map[string]any) reply {
	t.Helper()
	p := map[string]any{"_meta": envelopeWith(caps, nil)}
	for k, v := range params {
		p[k] = v
	}
	return e.post(t, aliceToken, rpcBody(9, method, p), modernHeaders(method)...)
}

// A call the gateway answers with a task is the Task with resultType task and the server info.
func TestTheCreationAnswerOfATask(t *testing.T) {
	e := newEnv(t)
	e.gw.answer = &gateway.CallToolAnswer{Task: &gateway.TaskAnswer{JSON: []byte(`{"taskId":"env-1","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":1000}`)}}
	r := e.modernCall(t, nil)
	want := `{"result":{"taskId":"env-1","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":1000,"resultType":"task",` + serverInfoMeta + `},"jsonrpc":"2.0","id":7}`
	if r.status != 200 || string(r.body) != want {
		t.Fatalf("%d\n got %s\nwant %s", r.status, r.body, want)
	}
}

// tasks/get, tasks/update and tasks/cancel reach the service with the presented taskId and the
// agent's capabilities; their results carry resultType complete.
func TestTaskRequestsAreServed(t *testing.T) {
	e := newEnv(t)
	e.gw.taskReply = gateway.TaskReply{JSON: []byte(`{"taskId":"env-1","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":1000}`)}
	r := e.taskRequest(t, "tasks/get", tasksCaps, map[string]any{"taskId": "env-1"})
	want := `{"result":{"taskId":"env-1","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":60000,"pollIntervalMs":1000,"resultType":"complete",` + serverInfoMeta + `},"jsonrpc":"2.0","id":9}`
	if r.status != 200 || string(r.body) != want {
		t.Fatalf("%d\n got %s\nwant %s", r.status, r.body, want)
	}
	e.gw.taskReply = gateway.TaskReply{JSON: []byte(`{}`)}
	r = e.taskRequest(t, "tasks/update", tasksCaps, map[string]any{"taskId": "env-1", "inputResponses": json.RawMessage(`{"q":{"action":"accept"}}`)})
	if want := `{"result":{"resultType":"complete",` + serverInfoMeta + `},"jsonrpc":"2.0","id":9}`; string(r.body) != want {
		t.Fatalf("update\n got %s\nwant %s", r.body, want)
	}
	_ = e.taskRequest(t, "tasks/cancel", tasksCaps, map[string]any{"taskId": "env-1"})
	if len(e.gw.tasks) != 3 {
		t.Fatalf("%d requests", len(e.gw.tasks))
	}
	get, upd, cancel := e.gw.tasks[0], e.gw.tasks[1], e.gw.tasks[2]
	if get.method != "tasks/get" || get.c.TaskID.Reveal() != "env-1" || get.c.Principal.UserID != "alice" || string(get.c.ClientCapabilities) != tasksCaps ||
		upd.method != "tasks/update" || string(upd.c.InputResponses) != `{"q":{"action":"accept"}}` || cancel.method != "tasks/cancel" {
		t.Fatalf("requests %+v", e.gw.tasks)
	}
}

// A client that does not declare the extension on the request is -32021 with the required
// capability, the service never asked.
func TestATaskRequestWithoutTheExtensionIsMissingACapability(t *testing.T) {
	e := newEnv(t)
	for _, method := range []string{"tasks/get", "tasks/update", "tasks/cancel"} {
		r := e.taskRequest(t, method, `{"elicitation":{}}`, map[string]any{"taskId": "env-1"})
		want := `{"jsonrpc":"2.0","id":9,"error":{"code":-32021,"message":"Missing required client capability","data":{"requiredCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}}}`
		if r.status != 200 || string(r.body) != want {
			t.Fatalf("%s: %d\n got %s\nwant %s", method, r.status, r.body, want)
		}
	}
	if len(e.gw.tasks) != 0 {
		t.Fatal("the service was asked")
	}
}

// Not found is -32602 with the extension's text per method, for a taskId that is no string and for
// the service's not found.
func TestATaskNotFound(t *testing.T) {
	e := newEnv(t)
	texts := map[string]string{
		"tasks/get":    "Failed to retrieve task: Task not found",
		"tasks/update": "Failed to update task: Task not found",
		"tasks/cancel": "Failed to cancel task: Task not found",
	}
	for method, text := range texts {
		r := e.taskRequest(t, method, tasksCaps, map[string]any{"taskId": 3})
		if want := `{"jsonrpc":"2.0","id":9,"error":{"code":-32602,"message":"` + text + `"}}`; string(r.body) != want {
			t.Fatalf("%s no string\n got %s\nwant %s", method, r.body, want)
		}
	}
	if len(e.gw.tasks) != 0 {
		t.Fatal("the service was asked")
	}
	e.gw.taskReply = gateway.TaskReply{Failure: &gateway.TaskFailure{NotFound: true}}
	params := map[string]any{"taskId": "env-9", "inputResponses": map[string]any{}}
	for method, text := range texts {
		r := e.taskRequest(t, method, tasksCaps, params)
		if r.msg.Error == nil || r.msg.Error.Code != -32602 || r.msg.Error.Message != text {
			t.Fatalf("%s: %s", method, r.body)
		}
	}
}

// Any other refusal is -32603 with the call's text; an unexpected failure the internal text, logged
// without it.
func TestATaskFailureIsAnInternalError(t *testing.T) {
	e := newEnv(t)
	e.gw.taskReply = gateway.TaskReply{Failure: &gateway.TaskFailure{Text: "Gitea is unavailable."}}
	r := e.taskRequest(t, "tasks/get", tasksCaps, map[string]any{"taskId": "env-1"})
	if want := `{"jsonrpc":"2.0","id":9,"error":{"code":-32603,"message":"Gitea is unavailable."}}`; string(r.body) != want {
		t.Fatalf("\n got %s\nwant %s", r.body, want)
	}
	e.gw.taskErr = errors.New("secret detail")
	r = e.taskRequest(t, "tasks/cancel", tasksCaps, map[string]any{"taskId": "env-1"})
	if want := `{"jsonrpc":"2.0","id":9,"error":{"code":-32603,"message":"Internal error."}}`; string(r.body) != want {
		t.Fatalf("\n got %s\nwant %s", r.body, want)
	}
	if logs := e.logText(); strings.Contains(logs, "secret detail") || !strings.Contains(logs, "mcp task request failed") {
		t.Fatalf("logs %s", logs)
	}
}

// tasks/update needs inputResponses, an object within the limit.
func TestATaskUpdateNeedsItsInputResponses(t *testing.T) {
	e := newEnv(t)
	for _, params := range []map[string]any{
		{"taskId": "env-1"},
		{"taskId": "env-1", "inputResponses": "x"},
		{"taskId": "env-1", "inputResponses": map[string]any{"q": strings.Repeat("x", 262144)}},
	} {
		r := e.taskRequest(t, "tasks/update", tasksCaps, params)
		if want := `{"jsonrpc":"2.0","id":9,"error":{"code":-32602,"message":"invalid inputResponses"}}`; string(r.body) != want {
			t.Fatalf("\n got %s\nwant %s", r.body, want)
		}
	}
}

// The classic era knows no task method: -32601, as 2.4.0.
func TestTheClassicEraHasNoTaskMethods(t *testing.T) {
	e := newEnv(t)
	r := e.post(t, aliceToken, rpcBody(4, "tasks/get", map[string]any{"taskId": "env-1"}))
	if r.msg.Error == nil || r.msg.Error.Code != -32601 || len(e.gw.tasks) != 0 {
		t.Fatalf("%d %s", r.status, r.body)
	}
}
