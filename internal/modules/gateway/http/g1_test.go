package http_test

import (
	"strings"
	"testing"
)

const listBatch = `[{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`

// Design Part G1: JSON-RPC batches were removed in 2025-06-18, so an array sent under that revision
// or a later one (any date from it on, unknown ones included) is refused before any element runs.
func TestBatchesAreRefusedFromRevision20250618(t *testing.T) {
	e := newEnv(t)
	for _, v := range []string{"2025-06-18", "2025-11-25", "2026-07-28", " 2025-06-18 ", "2099-01-01"} {
		r := e.post(t, aliceToken, listBatch, "MCP-Protocol-Version: "+v)
		want := `{"jsonrpc":"2.0","error":{"code":-32600,"message":"Bad Request: JSON-RPC batches are not supported in protocol revision ` + strings.TrimSpace(v) + `"},"id":null}`
		if r.status != 400 || r.header.Get("Content-Type") != "application/json" || string(r.body) != want {
			t.Errorf("%q: %d %s", v, r.status, r.body)
		}
	}
	// nothing runs
	r := e.post(t, aliceToken, "["+callElement(1)+"]", "MCP-Protocol-Version: 2025-06-18")
	if r.status != 400 || len(e.gw.calls) != 0 {
		t.Fatalf("a call ran: %d %s, %d calls", r.status, r.body, len(e.gw.calls))
	}
	// the checks before it keep their order: an invalid element, then Accept
	if r := e.post(t, aliceToken, `[{"jsonrpc":"2.0","id":1}]`, "MCP-Protocol-Version: 2025-06-18"); r.status != 400 || !strings.Contains(string(r.body), "batch contains an invalid message") {
		t.Errorf("invalid element: %d %s", r.status, r.body)
	}
	if r := e.post(t, aliceToken, listBatch, "MCP-Protocol-Version: 2025-06-18", "Accept: application/json"); r.status != 406 {
		t.Errorf("Accept: %d %s", r.status, r.body)
	}
	// and it comes before the size cap
	parts := make([]string, 101)
	for i := range parts {
		parts[i] = `{"jsonrpc":"2.0","method":"notifications/x"}`
	}
	if r := e.post(t, aliceToken, "["+strings.Join(parts, ",")+"]", "MCP-Protocol-Version: 2025-06-18"); r.status != 400 || !strings.Contains(string(r.body), "not supported in protocol revision 2025-06-18") {
		t.Errorf("101 elements: %d %s", r.status, r.body)
	}
}

func TestBatchesAreServedBeforeRevision20250618(t *testing.T) {
	e := newEnv(t)
	for _, v := range []string{"", "2025-03-26", "2024-11-05", "2024-10-07"} {
		var hdr []string
		if v != "" {
			hdr = append(hdr, "MCP-Protocol-Version: "+v)
		}
		r := e.post(t, aliceToken, listBatch, hdr...)
		if r.status != 200 || !strings.Contains(string(r.body), "list_servers") {
			t.Errorf("%q: %d %.200s", v, r.status, r.body)
		}
	}
	if r := e.post(t, aliceToken, listBatch, "MCP-Protocol-Version: latest"); r.status != 400 || !strings.Contains(string(r.body), "Unsupported protocol version: latest") {
		t.Errorf("latest: %d %s", r.status, r.body)
	}
}
