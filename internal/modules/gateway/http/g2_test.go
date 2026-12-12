package http_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// An initialize with invalid params is Invalid params (-32602, design Part G2), with the message
// the parameter check gives; single and in a batch.
func TestInitializeWithInvalidParamsIsInvalidParams(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":5,"capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":[],"clientInfo":{"name":"x","version":"1"}}}`,
	} {
		r := e.post(t, aliceToken, body)
		if r.status != 200 || !r.hasMsg || r.msg.Error == nil || r.msg.Error.Code != -32602 || !strings.Contains(r.msg.Error.Message, "invalid_type") {
			t.Errorf("%s: %d %s", body, r.status, r.body)
		}
	}
	r := e.post(t, aliceToken, `[{"jsonrpc":"2.0","id":9,"method":"initialize"},{"jsonrpc":"2.0","id":10,"method":"ping"}]`)
	var got []rpcMessage
	if err := json.Unmarshal(r.body, &got); err != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
	for _, m := range got {
		if m.ID == float64(9) && (m.Error == nil || m.Error.Code != -32602) {
			t.Errorf("batch initialize: %s", r.body)
		}
	}
}
