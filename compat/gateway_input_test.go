//go:build compat

package compat_test

// The input relay of MCP 2026-07-28 (design 2026-12-10, Part C; deviation mcp-2026): an upstream's
// InputRequiredResult reaches a modern agent as resultType input_required with the upstream's
// inputRequests and a requestState of the gateway's own; the agent's retry brings its answers and
// the upstream gets them with its own requestState. The reference (2.4.0) projects the upstream's
// answer as any result: no content becomes [], the call log says ok.

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

const inputRelayAsk = `{"resultType":"input_required","inputRequests":{"region":{"method":"elicitation/create","params":{"message":"Which region?","requestedSchema":{"type":"object","properties":{"region":{"type":"string"}}}}}},"requestState":"u-1"}`

// inputRelayCall is a modern tools/call of call_tool declaring elicitation, with retry params.
func inputRelayCall(t *testing.T, led *mcpLedger, s *harness.Stack, token, ref string, retry map[string]any) mcpReply {
	t.Helper()
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": ref, "arguments": map[string]any{"text": "hi"}}}
	for k, v := range retry {
		params[k] = v
	}
	body := mcpModernBody(1, "tools/call", params, map[string]any{"io.modelcontextprotocol/clientCapabilities": map[string]any{"elicitation": map[string]any{}}})
	return mcpPost(t, led, s.Anonymous(), token, body, append(mcpModernHeaders("tools/call"), "Mcp-Name: call_tool")...)
}

// inputRelayParams are the params of the upstream's n-th tools/call.
func inputRelayParams(t *testing.T, up *fakes.Upstream, n int) map[string]json.RawMessage {
	t.Helper()
	var calls []fakes.Request
	for _, r := range up.Requests() {
		if r.Method == "tools/call" {
			calls = append(calls, r)
		}
	}
	if len(calls) <= n {
		t.Fatalf("the upstream saw %d tools/call, want more than %d", len(calls), n)
	}
	var p map[string]json.RawMessage
	if err := json.Unmarshal(calls[n].Params, &p); err != nil {
		t.Fatalf("params %s: %v", calls[n].Params, err)
	}
	return p
}

func TestGatewayInputRelay(t *testing.T) {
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
	up.ScriptResults("echo", json.RawMessage(inputRelayAsk), json.RawMessage(`{"content":[{"type":"text","text":"eu-west it is"}]}`))

	first := inputRelayCall(t, led, s, alice.token, ref, nil)
	if first.Status != 200 || !first.HasMsg || first.Msg.Error != nil {
		t.Fatalf("round 1: %d %.400s", first.Status, first.Body)
	}
	got := first.Msg.Result
	if !decided {
		delete(got, "_meta")
		if want := map[string]any{"content": []any{}, "resultType": "complete"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("reference: round 1 %v, want %v", got, want)
		}
		if rows := gwOutcomes(gwRows(t, s, v.Slug)); !slices.Equal(rows, []string{"ok"}) {
			t.Fatalf("reference: call log %v, want [ok]", rows)
		}
		return
	}

	// Round 1: the upstream's question, the gateway's own state.
	var askBody struct {
		InputRequests map[string]any `json:"inputRequests"`
	}
	_ = json.Unmarshal([]byte(inputRelayAsk), &askBody)
	state, _ := got["requestState"].(string)
	if got["resultType"] != "input_required" || !reflect.DeepEqual(got["inputRequests"], any(askBody.InputRequests)) || state == "" || state == "u-1" {
		t.Fatalf("round 1: %v", got)
	}
	if _, has := got["content"]; has {
		t.Fatalf("round 1 carries content: %v", got)
	}
	p := inputRelayParams(t, up, 0)
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(p["_meta"], &meta)
	if string(meta["io.modelcontextprotocol/clientCapabilities"]) != `{"elicitation":{}}` {
		t.Fatalf("the upstream was declared %s, want the agent's elicitation", meta["io.modelcontextprotocol/clientCapabilities"])
	}
	if _, has := p["requestState"]; has {
		t.Fatalf("round 1 sent a requestState upstream: %v", p)
	}

	// A tampered state and another person's retry are refused before anything is sent.
	before := len(up.Calls())
	for name, r := range map[string]mcpReply{
		"tampered":       inputRelayCall(t, led, s, alice.token, ref, map[string]any{"inputResponses": map[string]any{}, "requestState": state + "x"}),
		"another person": inputRelayCall(t, led, s, bob.token, ref, map[string]any{"inputResponses": map[string]any{}, "requestState": state}),
	} {
		if r.Msg.Error == nil || r.Msg.Error.Code != -32602 || r.Msg.Error.Message != "invalid requestState" {
			t.Fatalf("%s: %d %.300s", name, r.Status, r.Body)
		}
	}
	if len(up.Calls()) != before {
		t.Fatal("a refused retry reached the upstream")
	}

	// Round 2: the answers and the upstream's own state go up, the result comes back.
	answers := map[string]any{"region": map[string]any{"action": "accept", "content": map[string]any{"region": "eu-west"}}}
	second := inputRelayCall(t, led, s, alice.token, ref, map[string]any{"inputResponses": answers, "requestState": state})
	if second.Msg.Error != nil || second.Msg.Result["resultType"] != "complete" || catalogTextOf(second.Msg.Result) != "eu-west it is" {
		t.Fatalf("round 2: %d %.400s", second.Status, second.Body)
	}
	p = inputRelayParams(t, up, 1)
	var sentState string
	_ = json.Unmarshal(p["requestState"], &sentState)
	var sentAnswers map[string]any
	_ = json.Unmarshal(p["inputResponses"], &sentAnswers)
	if sentState != "u-1" || !reflect.DeepEqual(sentAnswers, answers) {
		t.Fatalf("round 2 upstream params: requestState %q inputResponses %v", sentState, sentAnswers)
	}
	if rows := gwOutcomes(gwRows(t, s, v.Slug)); !slices.Equal(rows, []string{"input_required", "ok"}) {
		t.Fatalf("call log %v, want [input_required ok]", rows)
	}
}

// catalogTextOf is the text of a result's one content block.
func catalogTextOf(result map[string]any) string {
	blocks, _ := result["content"].([]any)
	if len(blocks) != 1 {
		return ""
	}
	b, _ := blocks[0].(map[string]any)
	text, _ := b["text"].(string)
	return text
}
