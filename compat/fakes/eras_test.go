//go:build compat

package fakes_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
)

const (
	rpcDiscover = `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	rpcInit     = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	rpcCallEcho = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
)

// modern are the headers of a 2026-07-28 request of method (and tool name, for tools/call).
func modern(method string, name ...string) []string {
	h := append(append([]string{}, mcpHeaders...), "MCP-Protocol-Version: 2026-07-28", "Mcp-Method: "+method)
	for _, n := range name {
		h = append(h, "Mcp-Name: "+n)
	}
	return h
}

// rpcAnswer reads a JSON-RPC answer from a JSON body or the first message event of a stream.
func rpcAnswer(t *testing.T, body string) map[string]any {
	t.Helper()
	if i := strings.Index(body, "data:"); i >= 0 && !strings.HasPrefix(strings.TrimSpace(body), "{") {
		body = strings.TrimSpace(strings.SplitN(body[i+len("data:"):], "\n", 2)[0])
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON-RPC: %v: %.300s", err, body)
	}
	return m
}

func rpcErrorCode(m map[string]any) float64 {
	e, _ := m["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return c
}

func TestUpstreamDualEraAnswersDiscoverAndInitialize(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	status, _, body := send(t, "POST", u.URL, rpcDiscover, modern("server/discover")...)
	res, _ := rpcAnswer(t, body)["result"].(map[string]any)
	versions, _ := res["supportedVersions"].([]any)
	if status != 200 || !containsAny(versions, "2026-07-28") {
		t.Fatalf("server/discover: %d %.300s", status, body)
	}
	status, _, body = send(t, "POST", u.URL, rpcInit, mcpHeaders...)
	if status != 200 || rpcAnswer(t, body)["result"] == nil {
		t.Fatalf("initialize: %d %.300s", status, body)
	}
}

func TestUpstreamModernOnlyRefusesInitialize(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), Era: fakes.EraModernOnly})
	status, hdr, body := send(t, "POST", u.URL, rpcInit, mcpHeaders...)
	m := rpcAnswer(t, body)
	data, _ := m["error"].(map[string]any)["data"].(map[string]any)
	if status != 400 || hdr.Get("Content-Type") != "application/json" || rpcErrorCode(m) != -32022 || !containsAny(data["supported"].([]any), "2026-07-28") || m["id"] != float64(1) {
		t.Fatalf("initialize: %d %v %.300s", status, hdr, body)
	}
	status, _, body = send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...)
	if status != 200 || rpcAnswer(t, body)["result"] == nil {
		t.Fatalf("a modern tools/call: %d %.300s", status, body)
	}
	if calls := u.Calls(); len(calls) != 1 || calls[0].Tool != "echo" || !strings.Contains(string(calls[0].Meta), `"io.modelcontextprotocol/protocolVersion"`) {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestUpstreamLegacyOnlyRefusesTheModernEra(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo"), Era: fakes.EraLegacyOnly})
	status, _, body := send(t, "POST", u.URL, rpcDiscover, modern("server/discover")...)
	if m := rpcAnswer(t, body); status != 200 || rpcErrorCode(m) != -32601 || m["id"] != float64(1) {
		t.Fatalf("server/discover: %d %.300s", status, body)
	}
	status, hdr, body := send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...)
	if status != 400 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/plain") || strings.Contains(body, "jsonrpc") {
		t.Fatalf("a modern tools/call: %d %v %.300s", status, hdr, body)
	}
	// A classic client (the SDK falls back from server/discover) lists and calls.
	s := connect(t, u)
	if _, err := s.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	u.Reset()
	u.SetEra(fakes.EraDual)
	status, _, body = send(t, "POST", u.URL, rpcDiscover, modern("server/discover")...)
	if status != 200 || rpcAnswer(t, body)["result"] == nil {
		t.Fatalf("server/discover after SetEra(EraDual): %d %.300s", status, body)
	}
}

func TestUpstreamSetRawResultAnswersByteForByte(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	raw := `{"resultType":"input_required","inputRequests":{"r1":{"method":"elicitation/create","params":{"message":"Region?"}}}}`
	u.SetRawResult("echo", json.RawMessage(raw))
	status, _, body := send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...)
	if want := `{"jsonrpc":"2.0","id":7,"result":` + raw + `}`; status != 200 || body != want {
		t.Fatalf("tools/call: %d %s, want %s", status, body, want)
	}
	if len(u.Calls()) != 1 {
		t.Fatalf("calls: %+v", u.Calls())
	}
	u.Reset()
	status, _, body = send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...)
	if status != 200 || strings.Contains(body, "input_required") {
		t.Fatalf("after Reset: %d %.300s", status, body)
	}
}

func TestUpstreamScriptResultsAnswersInOrderAndRecordsParams(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	first, second := `{"resultType":"input_required","requestState":"s1"}`, `{"content":[]}`
	u.SetRawResult("echo", json.RawMessage(`{"content":[{"type":"text","text":"raw"}]}`))
	u.ScriptResults("echo", json.RawMessage(first), json.RawMessage(second))
	for i, want := range []string{first, second, second} {
		status, _, body := send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...)
		if w := `{"jsonrpc":"2.0","id":7,"result":` + want + `}`; status != 200 || body != w {
			t.Fatalf("call %d: %d %s, want %s", i, status, body, w)
		}
	}
	reqs := u.Requests()
	if len(reqs) == 0 || !strings.Contains(string(reqs[0].Params), `"name":"echo"`) {
		t.Fatalf("params not recorded: %+v", reqs)
	}
	u.ScriptResults("echo")
	if _, _, body := send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...); !strings.Contains(body, `"raw"`) {
		t.Fatalf("after clearing the script: %s", body)
	}
	u.ScriptResults("echo", json.RawMessage(first))
	u.Reset()
	if _, _, body := send(t, "POST", u.URL, rpcCallEcho, modern("tools/call", "echo")...); strings.Contains(body, "input_required") {
		t.Fatalf("after Reset: %s", body)
	}
}

func TestUpstreamSetMethodResultAnswersTaskRequests(t *testing.T) {
	u := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	result := `{"taskId":"up-7","status":"working","createdAt":"c","lastUpdatedAt":"l","ttlMs":null,"resultType":"complete"}`
	u.SetMethodResult("tasks/get", json.RawMessage(result))
	get := `{"jsonrpc":"2.0","id":3,"method":"tasks/get","params":{"taskId":"up-7"}}`
	status, _, body := send(t, "POST", u.URL, get, modern("tasks/get")...)
	if w := `{"jsonrpc":"2.0","id":3,"result":` + result + `}`; status != 200 || body != w {
		t.Fatalf("%d %s, want %s", status, body, w)
	}
	if reqs := u.Requests(); len(reqs) != 1 || reqs[0].Method != "tasks/get" || string(reqs[0].Params) != `{"taskId":"up-7"}` {
		t.Fatalf("recorded %+v", reqs)
	}
	u.SetMethodResult("tasks/get", nil)
	if _, _, body := send(t, "POST", u.URL, get, modern("tasks/get")...); strings.Contains(body, "up-7") {
		t.Fatalf("after clearing: %s", body)
	}
	u.SetMethodResult("tasks/cancel", json.RawMessage(`{"resultType":"complete"}`))
	u.Reset()
	cancel := `{"jsonrpc":"2.0","id":4,"method":"tasks/cancel","params":{"taskId":"up-7"}}`
	if _, _, body := send(t, "POST", u.URL, cancel, modern("tasks/cancel")...); strings.Contains(body, `"result":{"resultType"`) {
		t.Fatalf("after Reset: %s", body)
	}
}

func containsAny(list []any, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
