package http_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
)

// envelopeWith is a valid 2026-07-28 envelope with extra _meta keys.
func envelopeWith(caps string, extra map[string]any) map[string]any {
	m := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "x", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": json.RawMessage(caps),
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func modernHeaders(method string, more ...string) []string {
	return append([]string{"MCP-Protocol-Version: 2026-07-28", "Mcp-Method: " + method}, more...)
}

func compact(t *testing.T, raw []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return b.String()
}

// The agent's client capabilities of a modern request reach CallTool as they were sent (design
// Part B: the input relay and the tasks relay read them); a classic request carries none.
func TestModernCallPassesTheClientCapabilities(t *testing.T) {
	e := newEnv(t)
	caps := `{"elicitation":{"form":{}},"extensions":{"x/y":{}}}`
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}, "_meta": envelopeWith(caps, nil)}
	if r := e.post(t, aliceToken, rpcBody(1, "tools/call", params), modernHeaders("tools/call", "Mcp-Name: call_tool")...); r.status != 200 || r.msg.Error != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
	e.toolsCall(t, aliceToken, "call_tool", map[string]any{"tool": "gw.echo", "arguments": map[string]any{}})
	if len(e.gw.calls) != 2 {
		t.Fatalf("%d calls", len(e.gw.calls))
	}
	if got := e.gw.calls[0].ClientCapabilities; got == nil || compact(t, got) != caps {
		t.Errorf("modern: %s", got)
	}
	if got := e.gw.calls[1].ClientCapabilities; got != nil {
		t.Errorf("classic: %s", got)
	}
}

// io.modelcontextprotocol/logLevel names one of the eight levels and is ignored (the gateway sends no
// notifications/message); any other value is Invalid params in the envelope refusal (spec "Server >
// Utilities > Logging", Error Handling; coordinator's reading of 2026-12-11). Unknown keys pass.
func TestModernMetaLogLevel(t *testing.T) {
	e := newEnv(t)
	for _, level := range []string{"debug", "info", "notice", "warning", "error", "critical", "alert", "emergency"} {
		meta := envelopeWith(`{}`, map[string]any{"io.modelcontextprotocol/logLevel": level, "com.example/x": 1, "traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"})
		r := e.post(t, aliceToken, rpcBody(1, "tools/list", map[string]any{"_meta": meta}), modernHeaders("tools/list")...)
		if r.status != 200 || r.header.Get("Content-Type") != "application/json" || !strings.Contains(string(r.body), "list_servers") {
			t.Errorf("%s: %d %.200s", level, r.status, r.body)
		}
	}
	for _, c := range []struct {
		value   any
		problem string
	}{
		{"verbose", `Invalid option: expected one of \"debug\"|\"info\"|\"notice\"|\"warning\"|\"error\"|\"critical\"|\"alert\"|\"emergency\"`},
		{"DEBUG", `Invalid option: expected one of \"debug\"|\"info\"|\"notice\"|\"warning\"|\"error\"|\"critical\"|\"alert\"|\"emergency\"`},
		{3, `Invalid input: expected string, received number`},
	} {
		meta := envelopeWith(`{}`, map[string]any{"io.modelcontextprotocol/logLevel": c.value})
		r := e.post(t, aliceToken, rpcBody(4, "tools/list", map[string]any{"_meta": meta}), modernHeaders("tools/list")...)
		want := `{"jsonrpc":"2.0","error":{"code":-32602,"message":"Invalid _meta envelope for protocol revision 2026-07-28: io.modelcontextprotocol/logLevel: ` + c.problem +
			`","data":{"envelope":{"key":"io.modelcontextprotocol/logLevel","problem":"` + c.problem + `"}}},"id":4}`
		if r.status != 400 || string(r.body) != want {
			t.Errorf("%v: %d %s\nwant %s", c.value, r.status, r.body, want)
		}
	}
	// A classic request's _meta is not an envelope: its logLevel is not looked at.
	if r := e.post(t, aliceToken, rpcBody(1, "tools/list", map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/logLevel": "verbose"}})); r.status != 200 || r.msg.Error != nil {
		t.Errorf("classic: %d %s", r.status, r.body)
	}
}

func discoverCapabilities(t *testing.T, e *env) string {
	t.Helper()
	r := e.post(t, aliceToken, rpcBody(1, "server/discover", map[string]any{"_meta": envelopeWith(`{}`, nil)}), modernHeaders("server/discover")...)
	var got struct {
		Result struct {
			Capabilities json.RawMessage `json:"capabilities"`
		} `json:"result"`
	}
	if r.status != 200 || json.Unmarshal(r.body, &got) != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
	return string(got.Result.Capabilities)
}

// server/discover advertises the extensions the composition passes (Part D adds the tasks
// extension); none by default. initialize never changes.
func TestDiscoverCapabilitiesExtensions(t *testing.T) {
	plain := newEnv(t)
	if got := discoverCapabilities(t, plain); got != `{"tools":{"listChanged":false}}` {
		t.Errorf("default: %s", got)
	}
	withExt := newEnvWith(t, func(o *gwhttp.Options) { o.ServerExtensions = json.RawMessage(`{"io.example/ext":{}}`) })
	if got := discoverCapabilities(t, withExt); got != `{"tools":{"listChanged":false},"extensions":{"io.example/ext":{}}}` {
		t.Errorf("with an extension: %s", got)
	}
	a := plain.post(t, aliceToken, initializeBody("2025-11-25"))
	b := withExt.post(t, aliceToken, initializeBody("2025-11-25"))
	if a.status != 200 || !bytes.Equal(a.body, b.body) || !strings.Contains(string(a.body), `"capabilities":{"tools":{"listChanged":false}}`) {
		t.Errorf("initialize changed:\n%s\n%s", a.body, b.body)
	}
}

// A relayed result never carries the upstream's _meta (the projection drops it), so the modern
// answer's result has exactly one _meta: the server info the endpoint appends.
func TestModernResultHasOneMeta(t *testing.T) {
	e := newEnv(t)
	e.gw.result.Content = json.RawMessage(`[{"type":"text","text":"called"}]`)
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}, "_meta": envelopeWith(`{}`, nil)}
	r := e.post(t, aliceToken, rpcBody(1, "tools/call", params), modernHeaders("tools/call", "Mcp-Name: call_tool")...)
	if r.status != 200 || bytes.Count(r.body, []byte(`"_meta":`)) != 1 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	meta, _ := r.msg.Result["_meta"].(map[string]any)
	if len(meta) != 1 || meta["io.modelcontextprotocol/serverInfo"] == nil {
		t.Errorf("_meta: %v", meta)
	}
}

// ServerExtensions that are no JSON object are a wiring mistake: the routes refuse to build.
func TestServerExtensionsMustBeAnObject(t *testing.T) {
	for _, bad := range []string{`[]`, `"x"`, `{`} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", bad)
				}
			}()
			gwhttp.RoutesWith(gwhttp.Guards{}, gwhttp.Deps{}, gwhttp.Options{PublicURL: "http://localhost/", ServerExtensions: json.RawMessage(bad)})
		}()
	}
}
