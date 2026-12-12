package upstream

import "testing"

// wireErrorOf reads any single JSON-RPC error response, whatever its id (a refusal sent before
// the request was parsed carries "id": null or none), by the exact key names, and nothing else.
func TestWireErrorOfReadsAnyIDByExactKeys(t *testing.T) {
	cases := []struct {
		name string
		body string
		code int
		data string // the raw data expected
		none bool
	}{
		{name: "null id", body: `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Server not initialized"},"id":null}`, code: -32000},
		{name: "absent id", body: `{"jsonrpc":"2.0","error":{"code":-32020,"message":"m"}}`, code: -32020},
		{name: "numeric id", body: `{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"m"}}`, code: -32602},
		{name: "string id", body: `{"jsonrpc":"2.0","id":"a","error":{"code":-32601,"message":"m"}}`, code: -32601},
		{name: "data kept raw", body: `{"jsonrpc":"2.0","id":null,"error":{"code":-32022,"message":"m","data":{"supported": ["2026-07-28"]}}}`, code: -32022, data: `{"supported": ["2026-07-28"]}`},
		{name: "no message", body: `{"jsonrpc":"2.0","id":null,"error":{"code":-32020}}`, code: -32020},
		{name: "ID in the wrong case", body: `{"jsonrpc":"2.0","ID":1,"error":{"code":-32602,"message":"m"}}`, none: true},
		{name: "an unrelated extra key", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"m"},"x":1}`, code: -32602},
		{name: "result and error", body: `{"jsonrpc":"2.0","id":1,"result":{},"error":{"code":-32602}}`, none: true},
		{name: "array id", body: `{"jsonrpc":"2.0","id":[1],"error":{"code":-32602}}`, none: true},
		{name: "Error in the wrong case", body: `{"jsonrpc":"2.0","id":1,"Error":{"code":-32602,"message":"m"}}`, none: true},
		{name: "Code in the wrong case", body: `{"jsonrpc":"2.0","id":1,"error":{"Code":-32602,"message":"m"}}`, none: true},
		{name: "JSONRPC in the wrong case", body: `{"JSONRPC":"2.0","id":1,"error":{"code":-32602,"message":"m"}}`, none: true},
		{name: "another jsonrpc version", body: `{"jsonrpc":"1.0","id":1,"error":{"code":-32602,"message":"m"}}`, none: true},
		{name: "no jsonrpc", body: `{"id":1,"error":{"code":-32602,"message":"m"}}`, none: true},
		{name: "not JSON", body: `Bad Request: no valid session`, none: true},
		{name: "empty", body: ``, none: true},
		{name: "trailing garbage", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602}} x`, none: true},
		{name: "a batch", body: `[{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"m"}}]`, none: true},
		{name: "result only", body: `{"jsonrpc":"2.0","id":1,"result":{}}`, none: true},
		{name: "error null", body: `{"jsonrpc":"2.0","id":1,"error":null}`, none: true},
		{name: "error not an object", body: `{"jsonrpc":"2.0","id":1,"error":"bad"}`, none: true},
		{name: "non-integer code", body: `{"jsonrpc":"2.0","id":1,"error":{"code":-32602.5,"message":"m"}}`, none: true},
		{name: "string code", body: `{"jsonrpc":"2.0","id":1,"error":{"code":"-32602","message":"m"}}`, none: true},
		{name: "no code", body: `{"jsonrpc":"2.0","id":1,"error":{"message":"m"}}`, none: true},
		{name: "object id", body: `{"jsonrpc":"2.0","id":{},"error":{"code":-32602,"message":"m"}}`, none: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := wireErrorOf([]byte(tc.body))
			if tc.none {
				if w != nil {
					t.Fatalf("read %+v, want none", w)
				}
				return
			}
			if w == nil {
				t.Fatal("read none, want a JSON-RPC error")
			}
			if w.code != tc.code || string(w.data) != tc.data {
				t.Fatalf("read code %d data %q, want %d %q", w.code, w.data, tc.code, tc.data)
			}
		})
	}
}
