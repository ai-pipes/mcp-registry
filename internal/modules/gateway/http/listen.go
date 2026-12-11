package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
)

// subscriptions/listen of the 2026-07-28 revision ("Basic > Patterns > Subscriptions"). The gateway
// offers no change notification: its tools capability says listChanged false (the four meta-tools
// never change) and it has no prompts or resources. So it acknowledges every subscription with an
// empty filter (the spec: "Notification types the server does not support are omitted") and ends it
// at once with the completion result ("Graceful Closure"), which tells the client the stream closed
// cleanly, not that it was lost. This is the one answer of /mcp that is an event stream: the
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
	if kindOf(raw) != "object" || json.Unmarshal(raw, &filter) != nil {
		return "notifications: " + invalidType("object", kindOf(raw))
	}
	for _, k := range listenFilterBooleans {
		if v, ok := filter[k]; ok && kindOf(v) != "boolean" {
			return "notifications." + k + ": " + invalidType("boolean", kindOf(v))
		}
	}
	if v, ok := filter["resourceSubscriptions"]; ok {
		var uris []json.RawMessage
		if kindOf(v) != "array" || json.Unmarshal(v, &uris) != nil {
			return "notifications.resourceSubscriptions: " + invalidType("array", kindOf(v))
		}
		for i, u := range uris {
			if kindOf(u) != "string" {
				return "notifications.resourceSubscriptions." + strconv.Itoa(i) + ": " + invalidType("string", kindOf(u))
			}
		}
	}
	return ""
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
