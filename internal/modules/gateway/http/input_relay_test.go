package http_test

import (
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
)

func modernCallParams(extra map[string]any) map[string]any {
	p := map[string]any{
		"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{"a": 1}},
		"_meta": envelopeWith(`{"elicitation":{}}`, nil),
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func (e *env) modernCall(t *testing.T, extra map[string]any) reply {
	t.Helper()
	return e.post(t, aliceToken, rpcBody(7, "tools/call", modernCallParams(extra)), modernHeaders("tools/call", "Mcp-Name: call_tool")...)
}

// An upstream's input request is answered with resultType input_required, the upstream's
// inputRequests as sent, the gateway's requestState and the server info; never the upstream's _meta.
func TestTheInterimAnswerOfAnInputRequest(t *testing.T) {
	e := newEnv(t)
	e.gw.answer = &gateway.CallToolAnswer{InputRequired: &gateway.InputAnswer{
		InputRequests: json.RawMessage(`{"q":{"method":"elicitation/create","params":{"message":"a b <x>"}}}`),
		RequestState:  kernel.NewSecret("env-1"),
	}}
	r := e.modernCall(t, nil)
	want := `{"result":{"inputRequests":{"q":{"method":"elicitation/create","params":{"message":"a b <x>"}}},"requestState":"env-1","resultType":"input_required","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mcp-registry","version":"1.0.1"}}},"jsonrpc":"2.0","id":7}`
	if r.status != 200 || string(r.body) != want {
		t.Fatalf("%d\n got %s\nwant %s", r.status, r.body, want)
	}
	e.gw.answer = &gateway.CallToolAnswer{InputRequired: &gateway.InputAnswer{RequestState: kernel.NewSecret("env-2")}}
	r = e.modernCall(t, nil)
	if want := `{"result":{"requestState":"env-2","resultType":"input_required","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"mcp-registry","version":"1.0.1"}}},"jsonrpc":"2.0","id":7}`; string(r.body) != want {
		t.Fatalf("no inputRequests:\n got %s\nwant %s", r.body, want)
	}
}

// A modern retry's params reach the service; a classic request's are ignored.
func TestARetryPassesItsParams(t *testing.T) {
	e := newEnv(t)
	r := e.modernCall(t, map[string]any{"inputResponses": json.RawMessage(`{"q":{"action":"accept"}}`), "requestState": "env-1"})
	if r.status != 200 || r.msg.Error != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
	c := e.gw.calls[0]
	if string(c.InputResponses) != `{"q":{"action":"accept"}}` || c.RequestState.Reveal() != "env-1" {
		t.Fatalf("command %+v", c)
	}
	classic := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}, "inputResponses": 3, "requestState": 4}
	if r := e.post(t, aliceToken, rpcBody(8, "tools/call", classic)); r.status != 200 || r.msg.Error != nil {
		t.Fatalf("classic: %d %s", r.status, r.body)
	}
	if c := e.gw.calls[1]; c.InputResponses != nil || c.RequestState.IsSet() {
		t.Fatalf("classic command %+v", c)
	}
}

func TestRetryParamRefusals(t *testing.T) {
	big := make([]byte, 0, 262200)
	big = append(big, `{"q":"`...)
	for len(big) < 262145 {
		big = append(big, 'a')
	}
	big = append(big, `"}`...)
	cases := []struct {
		extra map[string]any
		msg   string
	}{
		{map[string]any{"inputResponses": []int{}}, "invalid inputResponses"},
		{map[string]any{"inputResponses": "x"}, "invalid inputResponses"},
		{map[string]any{"inputResponses": json.RawMessage(big)}, "invalid inputResponses"},
		{map[string]any{"requestState": 5}, "invalid requestState"},
		{map[string]any{"requestState": nil}, "invalid requestState"},
	}
	for _, c := range cases {
		e := newEnvWith(t, func(o *gwhttp.Options) { o.MaxBodyBytes = 1 << 20 })
		r := e.modernCall(t, c.extra)
		if r.status != 200 || r.msg.Error == nil || r.msg.Error.Code != -32602 || r.msg.Error.Message != c.msg || len(e.gw.calls) != 0 {
			t.Errorf("%v: %d %.300s", c.extra, r.status, r.body)
		}
	}
	e := newEnv(t)
	e.gw.err = gateway.ErrInvalidRequestState
	r := e.modernCall(t, map[string]any{"requestState": "forged"})
	if r.msg.Error == nil || r.msg.Error.Code != -32602 || r.msg.Error.Message != "invalid requestState" || string(r.body) != `{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"invalid requestState"}}` {
		t.Fatalf("%s", r.body)
	}
}
