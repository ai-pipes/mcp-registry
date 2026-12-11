package http_test

import (
	"encoding/json"
	"testing"
)

func listenBody(id string, notifications any) string {
	params := map[string]any{"_meta": envelopeWith(`{}`, nil)}
	if notifications != nil {
		params["notifications"] = notifications
	}
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"subscriptions/listen","params":` + mustJSON(params) + `}`
}

// subscriptions/listen (2026-07-28, "Basic > Patterns > Subscriptions"): the gateway offers no change
// notifications, so it acknowledges with an empty filter (types it does not support are omitted)
// and ends the subscription at once with the completion result ("Graceful Closure").
func TestListenIsAcknowledgedAndEndsAtOnce(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{`7`, `"listen-1"`} {
		r := e.post(t, aliceToken, listenBody(id, map[string]any{"toolsListChanged": true, "resourceSubscriptions": []string{"file:///a"}}), modernHeaders("subscriptions/listen")...)
		want := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/subscriptions/acknowledged\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":" + id + "},\"notifications\":{}}}\n\n" +
			"event: message\ndata: {\"result\":{\"resultType\":\"complete\",\"_meta\":{\"io.modelcontextprotocol/subscriptionId\":" + id + ",\"io.modelcontextprotocol/serverInfo\":{\"name\":\"mcp-registry\",\"version\":\"1.0.1\"}}},\"jsonrpc\":\"2.0\",\"id\":" + id + "}\n\n"
		if r.status != 200 || r.header.Get("Content-Type") != "text/event-stream" || r.header.Get("X-Accel-Buffering") != "no" || r.header.Get("Cache-Control") != "no-cache" || string(r.body) != want {
			t.Errorf("id %s: %d %v\n%s\nwant\n%s", id, r.status, r.header, r.body, want)
		}
	}
}

func TestListenRefusesABadFilter(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		filter  any
		problem string
	}{
		{nil, "notifications: Invalid input: expected object, received undefined"},
		{[]any{}, "notifications: Invalid input: expected object, received array"},
		{map[string]any{"toolsListChanged": "yes"}, "notifications.toolsListChanged: Invalid input: expected boolean, received string"},
		{map[string]any{"promptsListChanged": 1}, "notifications.promptsListChanged: Invalid input: expected boolean, received number"},
		{map[string]any{"resourcesListChanged": nil}, "notifications.resourcesListChanged: Invalid input: expected boolean, received null"},
		{map[string]any{"resourceSubscriptions": "x"}, "notifications.resourceSubscriptions: Invalid input: expected array, received string"},
		{map[string]any{"resourceSubscriptions": []any{"a", 1}}, "notifications.resourceSubscriptions.1: Invalid input: expected string, received number"},
	} {
		r := e.post(t, aliceToken, listenBody("3", c.filter), modernHeaders("subscriptions/listen")...)
		want := `{"jsonrpc":"2.0","id":3,"error":{"code":-32602,"message":"Invalid params: ` + c.problem + `"}}`
		if r.status != 200 || string(r.body) != want {
			t.Errorf("%v: %d %s\nwant %s", c.filter, r.status, r.body, want)
		}
	}
	// Unknown filter keys are ignored.
	if r := e.post(t, aliceToken, listenBody("3", map[string]any{"other": 1}), modernHeaders("subscriptions/listen")...); r.status != 200 || r.header.Get("Content-Type") != "text/event-stream" {
		t.Errorf("unknown key: %d %s", r.status, r.body)
	}
}

func TestListenNeedsTheStandardHeaders(t *testing.T) {
	e := newEnv(t)
	body := listenBody("3", map[string]any{})
	if r := e.post(t, aliceToken, body, "MCP-Protocol-Version: 2026-07-28"); r.status != 400 || r.msg.Error == nil || r.msg.Error.Code != -32020 {
		t.Errorf("no Mcp-Method: %d %s", r.status, r.body)
	}
	notification := `{"jsonrpc":"2.0","method":"subscriptions/listen","params":` + mustJSON(map[string]any{"_meta": envelopeWith(`{}`, nil), "notifications": map[string]any{}}) + `}`
	if r := e.post(t, aliceToken, notification, modernHeaders("subscriptions/listen")...); r.status != 202 || len(r.body) != 0 {
		t.Errorf("as a notification: %d %s", r.status, r.body)
	}
}

// The classic revisions have no subscriptions/listen.
func TestListenIsNotClassic(t *testing.T) {
	e := newEnv(t)
	if r := e.post(t, aliceToken, rpcBody(3, "subscriptions/listen", map[string]any{"notifications": map[string]any{}})); r.status != 200 || r.msg.Error == nil || r.msg.Error.Code != -32601 {
		t.Errorf("%d %s", r.status, r.body)
	}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
