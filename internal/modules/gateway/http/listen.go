package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// subscriptions/listen of the 2026-07-28 revision ("Basic > Patterns > Subscriptions"). The gateway
// offers no change notification: its tools capability says listChanged false (the four meta-tools
// never change) and it has no prompts or resources. So it acknowledges every subscription with an
// empty filter (the spec: "Notification types the server does not support are omitted") and ends it
// at once with the completion result ("Graceful Closure"), which tells the client the stream closed
// cleanly, not that it was lost. A filter that asks for task status notifications (the tasks
// extension's taskIds) needs the extension declared on the request, else -32021. This is the one answer of /mcp that is an event stream: the
// acknowledgment must come before the response, which one JSON object cannot carry.

const (
	listenAckMethod = "notifications/subscriptions/acknowledged"
	subscriptionKey = "io.modelcontextprotocol/subscriptionId"
)

// listenFilterBooleans are the boolean fields of a SubscriptionFilter.
var listenFilterBooleans = []string{"toolsListChanged", "promptsListChanged", "resourcesListChanged"}

// listenFilterIssue is the first problem of params.notifications (a SubscriptionFilter), "" when it
// is valid; unknown keys are ignored.
func listenFilterIssue(params map[string]json.RawMessage) string {
	raw := params["notifications"]
	var filter map[string]json.RawMessage
	if httpx.JSONKind(raw) != "object" || json.Unmarshal(raw, &filter) != nil {
		return "notifications: " + httpx.InvalidType("object", httpx.JSONKind(raw))
	}
	for _, k := range listenFilterBooleans {
		if v, ok := filter[k]; ok && httpx.JSONKind(v) != "boolean" {
			return "notifications." + k + ": " + httpx.InvalidType("boolean", httpx.JSONKind(v))
		}
	}
	for _, k := range []string{"resourceSubscriptions", listenTaskIDs} {
		if issue := stringListIssue(filter, k); issue != "" {
			return issue
		}
	}
	return ""
}

// stringListIssue is the problem of filter[key] when present and not an array of strings.
func stringListIssue(filter map[string]json.RawMessage, key string) string {
	v, ok := filter[key]
	if !ok {
		return ""
	}
	var items []json.RawMessage
	if httpx.JSONKind(v) != "array" || json.Unmarshal(v, &items) != nil {
		return "notifications." + key + ": " + httpx.InvalidType("array", httpx.JSONKind(v))
	}
	for i, u := range items {
		if httpx.JSONKind(u) != "string" {
			return "notifications." + key + "." + strconv.Itoa(i) + ": " + httpx.InvalidType("string", httpx.JSONKind(u))
		}
	}
	return ""
}

// listenTaskIDs is the filter field of the tasks extension (TaskSubscriptionNotifications): task
// status notifications for these task IDs.
const listenTaskIDs = "taskIds"

// asksForTaskNotifications covers: the filter asks for the tasks extension's notifications
// (taskIds present, empty included).
func asksForTaskNotifications(params map[string]json.RawMessage) bool {
	var filter map[string]json.RawMessage
	_ = json.Unmarshal(params["notifications"], &filter) // judged by listenFilterIssue
	_, asked := filter[listenTaskIDs]
	return asked
}

// listen answers a subscriptions/listen request whose headers were checked: an invalid filter is
// Invalid params, a valid one the acknowledgment and the completion result, then the end.
func (x *exchange) listen(m message) {
	if issue := listenFilterIssue(m.params); issue != "" {
		var b bytes.Buffer
		writeAnswer(&b, outcome{err: &rpcErr{Code: codeInvalidParams, Message: "Invalid params: " + issue}}, m.id)
		writeJSON(x.w, http.StatusOK, b.Bytes())
		return
	}
	// The tasks extension: a client that asks for task status notifications must declare the
	// extension on the request (-32021, as tasks/* answers); one that declares it is acknowledged
	// with the empty filter like any other, since the gateway sends no task notification.
	if asksForTaskNotifications(m.params) && !domain.TasksDeclared(m.clientCapabilities()) {
		var b bytes.Buffer
		writeAnswer(&b, outcome{err: &rpcErr{Code: codeMissingCapab, Message: msgMissingCapability, Data: missingTasks}}, m.id)
		writeJSON(x.w, http.StatusOK, b.Bytes())
		return
	}
	var b bytes.Buffer
	b.WriteString(`event: message` + "\n" + `data: {"jsonrpc":"2.0","method":"` + listenAckMethod + `","params":{"_meta":{"` + subscriptionKey + `":`)
	b.Write(m.id)
	b.WriteString(`},"notifications":{}}}` + "\n\n" + `event: message` + "\n" + `data: {"result":{"resultType":"complete","_meta":{"` + subscriptionKey + `":`)
	b.Write(m.id)
	b.WriteString(`,"` + serverInfoKey + `":`)
	b.Write(x.h.serverInfo())
	b.WriteString(`}},"jsonrpc":"2.0","id":`)
	b.Write(m.id)
	b.WriteString("}\n\n")
	h := x.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	h.Set("Content-Length", strconv.Itoa(b.Len()))
	x.w.WriteHeader(http.StatusOK)
	_, _ = x.w.Write(b.Bytes())
}
