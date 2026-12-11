//go:build compat

package compat_test

// The tasks relay of MCP 2026-07-28 (design 2026-12-10, Part D; deviation mcp-2026): an upstream
// that answers call_tool with a task reaches an agent that declared io.modelcontextprotocol/tasks
// as that task under a taskId of the gateway's own; tasks/get, tasks/update and tasks/cancel are
// relayed to the upstream with its own id. The reference (2.4.0) projects the task as any result
// (no content becomes []) and knows no tasks/* method (404, -32601).

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

const (
	tasksCreated = `{"resultType":"task","taskId":"up-7","status":"working","createdAt":"2026-12-11T10:00:00Z","lastUpdatedAt":"2026-12-11T10:00:00Z","ttlMs":60000,"pollIntervalMs":200}`
	tasksDone    = `{"resultType":"complete","taskId":"up-7","status":"completed","createdAt":"2026-12-11T10:00:00Z","lastUpdatedAt":"2026-12-11T10:00:05Z","ttlMs":60000,"result":{"content":[{"type":"text","text":"built"}],"_meta":{"up":1}}}`
)

var tasksExtension = map[string]any{"extensions": map[string]any{"io.modelcontextprotocol/tasks": map[string]any{}}}

// tasksPost is a modern request declaring caps (nil: none).
func tasksPost(t *testing.T, led *mcpLedger, s *harness.Stack, token, method string, params, caps map[string]any) mcpReply {
	t.Helper()
	if caps == nil {
		caps = map[string]any{}
	}
	body := mcpModernBody(1, method, params, map[string]any{"io.modelcontextprotocol/clientCapabilities": caps})
	hdr := mcpModernHeaders(method)
	if method == "tools/call" {
		hdr = append(hdr, "Mcp-Name: call_tool")
	}
	return mcpPost(t, led, s.Anonymous(), token, body, hdr...)
}

// tasksUpstream lists the method and params of the upstream's requests of the tasks extension.
func tasksUpstream(up *fakes.Upstream) []string {
	var out []string
	for _, r := range up.Requests() {
		if strings.HasPrefix(r.Method, "tasks/") {
			var p map[string]json.RawMessage
			_ = json.Unmarshal(r.Params, &p)
			out = append(out, r.Method+" "+string(p["taskId"]))
		}
	}
	return out
}

func TestGatewayTasksRelay(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	led := newMCPLedger(t, s)
	alice := gwNewPerson(t, s, led)
	bob := gwNewPerson(t, s, led)
	decided := s.Fixed(harness.DevMCP2026)

	v, up, _ := erasServer(t, admin, fakes.EraDual, nil)
	erasExpectSynced(t, v, 1)
	ref := v.Slug + ".echo"
	up.Reset()
	up.ScriptResults("echo", json.RawMessage(tasksCreated))
	up.SetMethodResult("tasks/get", json.RawMessage(tasksDone))
	up.SetMethodResult("tasks/update", json.RawMessage(`{"resultType":"complete"}`))
	up.SetMethodResult("tasks/cancel", json.RawMessage(`{"resultType":"complete"}`))

	discover := tasksPost(t, led, s, alice.token, "server/discover", nil, nil)
	caps, _ := discover.Msg.Result["capabilities"].(map[string]any)
	extensions, _ := caps["extensions"].(map[string]any)

	call := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": ref, "arguments": map[string]any{"text": "hi"}}}
	created := tasksPost(t, led, s, alice.token, "tools/call", call, tasksExtension)
	if created.Status != 200 || !created.HasMsg || created.Msg.Error != nil {
		t.Fatalf("creation: %d %.400s", created.Status, created.Body)
	}
	got := created.Msg.Result
	if !decided {
		if _, has := caps["extensions"]; has {
			t.Fatalf("reference: server/discover advertises extensions %v", caps)
		}
		delete(got, "_meta")
		if want := map[string]any{"content": []any{}, "resultType": "complete"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("reference: creation %v, want %v", got, want)
		}
		r := tasksPost(t, led, s, alice.token, "tasks/get", map[string]any{"taskId": "up-7"}, tasksExtension)
		if r.Status != 404 || r.Msg.Error == nil || r.Msg.Error.Code != -32601 {
			t.Fatalf("reference: tasks/get %d %.300s", r.Status, r.Body)
		}
		if rows := gwOutcomes(gwRows(t, s, v.Slug)); !slices.Equal(rows, []string{"ok"}) {
			t.Fatalf("reference: call log %v, want [ok]", rows)
		}
		l := tasksPost(t, led, s, alice.token, "subscriptions/listen", map[string]any{"notifications": map[string]any{"taskIds": []string{"up-7"}}}, nil)
		if l.Status != 404 || l.Msg.Error == nil || l.Msg.Error.Code != -32601 {
			t.Fatalf("reference: subscriptions/listen %d %.300s", l.Status, l.Body)
		}
		return
	}

	if _, has := extensions["io.modelcontextprotocol/tasks"]; !has {
		t.Fatalf("server/discover advertises %v, want the tasks extension", caps)
	}
	// The creation: the gateway's taskId, ttlMs as the upstream's, pollIntervalMs at least 1000.
	id, _ := got["taskId"].(string)
	if got["resultType"] != "task" || got["status"] != "working" || id == "" || id == "up-7" ||
		got["ttlMs"] != float64(60000) || got["pollIntervalMs"] != float64(1000) {
		t.Fatalf("creation: %v", got)
	}
	p := inputRelayParams(t, up, 0)
	var meta map[string]map[string]any
	_ = json.Unmarshal(p["_meta"], &meta)
	declared, _ := meta["io.modelcontextprotocol/clientCapabilities"]["extensions"].(map[string]any)
	if _, has := declared["io.modelcontextprotocol/tasks"]; !has {
		t.Fatalf("the upstream was declared %v, want the tasks extension", meta["io.modelcontextprotocol/clientCapabilities"])
	}

	// tasks/get: the upstream's own id goes up, the completed result comes back projected.
	r := tasksPost(t, led, s, alice.token, "tasks/get", map[string]any{"taskId": id}, tasksExtension)
	res := r.Msg.Result
	inner, _ := res["result"].(map[string]any)
	if r.Status != 200 || r.Msg.Error != nil || res["status"] != "completed" || res["taskId"] != id || res["resultType"] != "complete" ||
		catalogTextOf(inner) != "built" || inner["_meta"] != nil {
		t.Fatalf("tasks/get: %d %.500s", r.Status, r.Body)
	}
	for _, m := range []struct {
		method string
		params map[string]any
	}{
		{"tasks/update", map[string]any{"taskId": id, "inputResponses": map[string]any{}}},
		{"tasks/cancel", map[string]any{"taskId": id}},
	} {
		r := tasksPost(t, led, s, alice.token, m.method, m.params, tasksExtension)
		if r.Status != 200 || r.Msg.Error != nil || r.Msg.Result["resultType"] != "complete" {
			t.Fatalf("%s: %d %.300s", m.method, r.Status, r.Body)
		}
	}
	if want := []string{`tasks/get "up-7"`, `tasks/update "up-7"`, `tasks/cancel "up-7"`}; !slices.Equal(tasksUpstream(up), want) {
		t.Fatalf("upstream task requests %v, want %v", tasksUpstream(up), want)
	}

	// Another person's taskId is not found; a client without the extension is missing it. Neither
	// reaches the upstream.
	foreign := tasksPost(t, led, s, bob.token, "tasks/get", map[string]any{"taskId": id}, tasksExtension)
	if foreign.Msg.Error == nil || foreign.Msg.Error.Code != -32602 || foreign.Msg.Error.Message != "Failed to retrieve task: Task not found" {
		t.Fatalf("another person: %d %.300s", foreign.Status, foreign.Body)
	}
	undeclared := tasksPost(t, led, s, alice.token, "tasks/get", map[string]any{"taskId": id}, nil)
	want := map[string]any{"requiredCapabilities": tasksExtension}
	if undeclared.Msg.Error == nil || undeclared.Msg.Error.Code != -32021 || !reflect.DeepEqual(undeclared.Msg.Error.Data, any(want)) {
		t.Fatalf("without the extension: %d %.300s", undeclared.Status, undeclared.Body)
	}
	// Task status notifications on subscriptions/listen need the extension too.
	listen := tasksPost(t, led, s, alice.token, "subscriptions/listen", map[string]any{"notifications": map[string]any{"taskIds": []string{id}}}, nil)
	if listen.Msg.Error == nil || listen.Msg.Error.Code != -32021 || !reflect.DeepEqual(listen.Msg.Error.Data, any(want)) {
		t.Fatalf("subscriptions/listen for tasks without the extension: %d %.300s", listen.Status, listen.Body)
	}
	if len(tasksUpstream(up)) != 3 {
		t.Fatalf("a refused request reached the upstream: %v", tasksUpstream(up))
	}
	if rows := gwOutcomes(gwRows(t, s, v.Slug)); !slices.Equal(rows, []string{"task", "ok"}) {
		t.Fatalf("call log %v, want [task ok]", rows)
	}
}
