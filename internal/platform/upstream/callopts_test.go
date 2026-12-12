package upstream

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// A modern call declares the call's client capabilities and carries a retry's inputResponses and
// requestState in params, before _meta; Modern says the era spoken.
func TestAModernCallCarriesItsCapabilitiesAndRetryFields(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	call := kernel.UpstreamCall{
		Name: "tool_0", Arguments: json.RawMessage(`{"a":1}`),
		ClientCapabilities: json.RawMessage(`{"elicitation":{}}`),
		InputResponses:     json.RawMessage(` {"q":{"action":"accept","content":{"x":1}}} `),
		RequestState:       kernel.NewSecret("state-1"),
	}
	got, err := newClient().CallTool(context.Background(), modernTarget(f), call)
	if err != nil || !got.Modern || len(got.Result) == 0 {
		t.Fatalf("CallTool: %+v %v", got, err)
	}
	req := f.requests()[0]
	if req.Header.Get("Mcp-Method") != "tools/call" || req.Header.Get("MCP-Protocol-Version") != "2026-07-28" {
		t.Errorf("headers %v", req.Header)
	}
	var body struct {
		Params struct {
			InputResponses json.RawMessage `json:"inputResponses"`
			RequestState   string          `json:"requestState"`
			Meta           map[string]json.RawMessage
		} `json:"params"`
	}
	var raw struct {
		Params map[string]json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || json.Unmarshal(req.Body, &raw) != nil {
		t.Fatal(err)
	}
	if string(body.Params.InputResponses) != `{"q":{"action":"accept","content":{"x":1}}}` || body.Params.RequestState != "state-1" {
		t.Errorf("retry fields: %s", req.Body)
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(raw.Params["_meta"], &meta)
	if string(meta["io.modelcontextprotocol/clientCapabilities"]) != `{"elicitation":{}}` {
		t.Errorf("capabilities: %s", raw.Params["_meta"])
	}
}

// Without capabilities and retry fields a modern call is as before: {} declared, no retry fields.
func TestAModernCallWithoutOptionsDeclaresNothing(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := newClient().CallTool(context.Background(), modernTarget(f), kernel.UpstreamCall{Name: "t"}); err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Params map[string]json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(f.requests()[0].Body, &raw)
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(raw.Params["_meta"], &meta)
	if _, has := raw.Params["inputResponses"]; has || string(meta["io.modelcontextprotocol/clientCapabilities"]) != `{}` {
		t.Errorf("params %v", raw.Params)
	}
	if _, has := raw.Params["requestState"]; has {
		t.Error("requestState sent")
	}
}

// A classic call sends none of the modern fields and says it was not modern.
func TestAClassicCallSendsNoModernFields(t *testing.T) {
	f := newFake(t)
	got, err := newClient().CallTool(context.Background(), target(f, func(tg *kernel.UpstreamTarget) { tg.Protocol = "2025-11-25" }), kernel.UpstreamCall{
		Name: "tool_0", ClientCapabilities: json.RawMessage(`{"elicitation":{}}`),
		InputResponses: json.RawMessage(`{"q":{}}`), RequestState: kernel.NewSecret("s"),
	})
	if err != nil || got.Modern {
		t.Fatalf("%+v %v", got, err)
	}
	for _, r := range f.requests() {
		var raw struct {
			Method string                     `json:"method"`
			Params map[string]json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(r.Body, &raw)
		if raw.Method != "tools/call" {
			continue
		}
		if _, has := raw.Params["inputResponses"]; has {
			t.Error("inputResponses sent in the classic era")
		}
		if _, has := raw.Params["requestState"]; has {
			t.Error("requestState sent in the classic era")
		}
		if _, has := raw.Params["_meta"]; has {
			t.Error("_meta sent in the classic era")
		}
	}
}

func TestWithMetaCapsKeepsOtherParams(t *testing.T) {
	if got := string(withMetaCaps(json.RawMessage(`{}`), kernel.TraceContext{}, json.RawMessage(`{"roots":{}}`))); got[:9] != `{"_meta":` {
		t.Errorf("empty params: %s", got)
	}
	if got := withMetaCaps(json.RawMessage(`{"a":1}`), kernel.TraceContext{}, json.RawMessage(`not json`)); string(got) != string(withMeta(json.RawMessage(`{"a":1}`), kernel.TraceContext{})) {
		t.Errorf("invalid caps: %s", got)
	}
}

// A modern request declares the call's client capabilities AND carries the trace context.
func TestWithMetaCapsKeepsTheTraceContext(t *testing.T) {
	tc := kernel.TraceContext{Traceparent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", Tracestate: "a=1"}
	got := withMetaCaps(json.RawMessage(`{"name":"t"}`), tc, json.RawMessage(`{"elicitation":{}}`))
	var p struct {
		Name string                     `json:"name"`
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(got, &p); err != nil {
		t.Fatal(err)
	}
	if p.Name != "t" || string(p.Meta["io.modelcontextprotocol/clientCapabilities"]) != `{"elicitation":{}}` ||
		string(p.Meta["traceparent"]) != `"`+tc.Traceparent+`"` || string(p.Meta["tracestate"]) != `"a=1"` ||
		string(p.Meta["io.modelcontextprotocol/protocolVersion"]) != `"2026-07-28"` {
		t.Fatalf("%s", got)
	}
	// without caps it is withMeta's answer, trace included
	if a, b := withMetaCaps(json.RawMessage(`{}`), tc, nil), withMeta(json.RawMessage(`{}`), tc); string(a) != string(b) {
		t.Fatalf("%s != %s", a, b)
	}
}
