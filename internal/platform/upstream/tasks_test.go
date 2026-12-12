package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// A task request goes out in the modern era with its own Mcp-Method, the params as given and the
// client capabilities in _meta; the result comes back as sent. No probe precedes it.
func TestTaskRequestCarriesTheCapabilitiesAndParams(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) {
		c.modern = true
		c.taskResult = json.RawMessage(`{"taskId":"up-7","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":null,"resultType":"complete"}`)
	})
	got, err := newClient().TaskRequest(context.Background(), modernTarget(f), kernel.TaskMethodGet,
		json.RawMessage(`{"taskId":"up-7"}`), json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`))
	if err != nil || string(got) != `{"taskId":"up-7","status":"working","createdAt":"a","lastUpdatedAt":"b","ttlMs":null,"resultType":"complete"}` {
		t.Fatalf("TaskRequest: %s %v", got, err)
	}
	if m := f.methods(); len(m) != 1 || m[0] != "POST tasks/get" {
		t.Fatalf("requests %v, want the one tasks/get", m)
	}
	req := f.requests()[0]
	if req.Header.Get("Mcp-Method") != "tasks/get" || req.Header.Get("MCP-Protocol-Version") != "2026-07-28" || req.Header.Get("Mcp-Name") != "up-7" {
		t.Errorf("headers %v", req.Header)
	}
	var raw struct {
		Params map[string]json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(req.Body, &raw); err != nil {
		t.Fatal(err)
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(raw.Params["_meta"], &meta)
	if string(raw.Params["taskId"]) != `"up-7"` || string(meta["io.modelcontextprotocol/clientCapabilities"]) != `{"extensions":{"io.modelcontextprotocol/tasks":{}}}` {
		t.Errorf("params %s", req.Body)
	}
}

// Only the three task methods are sent, with an object with a string taskId as params; anything else is refused before
// a request leaves.
func TestTaskRequestRefusesAnotherMethodOrParams(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	c := newClient()
	for _, tc := range []struct {
		method string
		params string
	}{{"tools/call", `{}`}, {"tasks/list", `{}`}, {kernel.TaskMethodGet, `[]`}, {kernel.TaskMethodGet, ``}, {kernel.TaskMethodGet, `{`}, {kernel.TaskMethodGet, `{}`}, {kernel.TaskMethodGet, `{"taskId":7}`}} {
		if _, err := c.TaskRequest(context.Background(), modernTarget(f), tc.method, json.RawMessage(tc.params), nil); err == nil {
			t.Errorf("%s %s accepted", tc.method, tc.params)
		}
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("%d requests sent", n)
	}
}

// A task exists only on a modern upstream: a classic one is a transport failure with no fallback
// to initialize, and an era cached as classic sends nothing at all.
func TestTaskRequestIsModernOnly(t *testing.T) {
	f := newFake(t) // a classic server: unknown methods are a 400 plain text
	c := newClient()
	_, err := c.TaskRequest(context.Background(), modernTarget(f), kernel.TaskMethodCancel, json.RawMessage(`{"taskId":"x"}`), nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	for _, m := range f.methods() {
		if m == "POST initialize" || m == "POST server/discover" {
			t.Fatalf("requests %v: no probe or fallback", f.methods())
		}
	}
	// a sync caches the classic era for the URL: a task request then sends nothing
	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	before := len(f.requests())
	_, err = c.TaskRequest(context.Background(), modernTarget(f), kernel.TaskMethodGet, json.RawMessage(`{"taskId":"x"}`), nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	if len(f.requests()) != before {
		t.Fatalf("cached classic era: %v, %d requests sent", err, len(f.requests())-before)
	}
}

// Failures are classified as a call's: a 401, a JSON-RPC error (rejected with its code), a result
// that is not an object, the deadline.
func TestTaskRequestClassifiesFailures(t *testing.T) {
	cases := []struct {
		name string
		cfg  func(*cfg)
		kind kernel.UpstreamErrorKind
		code int
	}{
		{"unauthorized", func(c *cfg) { c.failOn, c.failStatus = "tasks/get", http.StatusUnauthorized }, kernel.UpstreamUnauthorized, 0},
		{"rejected", func(c *cfg) {
			c.rpcErr, c.rpcErrOn = &rpcErr{Code: -32602, Message: "Failed to retrieve task: Task not found"}, "tasks/get"
		}, kernel.UpstreamRejected, -32602},
		{"not an object", func(c *cfg) { c.taskResult = json.RawMessage(`[1]`) }, kernel.UpstreamTransport, 0},
		{"server error", func(c *cfg) { c.failOn, c.failStatus = "tasks/get", http.StatusBadGateway }, kernel.UpstreamTransport, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake(t)
			f.set(func(c *cfg) { c.modern = true; tc.cfg(c) })
			_, err := newClient().TaskRequest(context.Background(), modernTarget(f), kernel.TaskMethodGet, json.RawMessage(`{"taskId":"x"}`), nil)
			ue := wantKind(t, err, tc.kind)
			if tc.code != 0 && (ue.Rejection == nil || ue.Rejection.Code != tc.code) {
				t.Fatalf("rejection %+v", ue.Rejection)
			}
		})
	}
}
