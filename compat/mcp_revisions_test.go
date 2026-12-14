//go:build compat

package compat_test

// The inbound /mcp of MCP 2026-07-28 and the classic-era fixes (design 2026-12-10, Parts B and G;
// deviation mcp-2026): JSON-RPC batches refused under a revision that removed them, Invalid params
// for an invalid initialize, subscriptions/listen acknowledged and ended at once, and the _meta
// keys of a 2026-07-28 request. Each decided branch has the reference's (2.4.0) beside it.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// mcpModernBody is a 2026-07-28 request: params with the per-request envelope plus extra _meta keys.
func mcpModernBody(id any, method string, params map[string]any, extraMeta map[string]any) string {
	meta := map[string]any{
		"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "raw", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	for k, v := range extraMeta {
		meta[k] = v
	}
	p := map[string]any{"_meta": meta}
	for k, v := range params {
		p[k] = v
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": p})
	return string(b)
}

func mcpModernHeaders(method string) []string {
	return []string{"MCP-Protocol-Version: 2026-07-28", "Mcp-Method: " + method}
}

// mcpBatchAnswers reads the answer to a batch: the messages of an event stream, a JSON array, or one
// JSON object (a refusal).
func mcpBatchAnswers(t *testing.T, ct string, body []byte) []rpcMessage {
	t.Helper()
	if mcpIsStream(ct) {
		msgs, _ := mcpMessages(t, ct, body)
		return msgs
	}
	var list []rpcMessage
	if json.Unmarshal(body, &list) == nil {
		return list
	}
	var one rpcMessage
	if err := json.Unmarshal(body, &one); err != nil {
		t.Fatalf("not JSON-RPC (%s): %.300s", ct, body)
	}
	return []rpcMessage{one}
}

// mcpStreamEvents are the JSON payloads of the message events of an event stream, raw.
func mcpStreamEvents(body []byte) []map[string]any {
	var out []map[string]any
	for _, event := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n\n") {
		var data []string
		for _, line := range strings.Split(event, "\n") {
			if rest, ok := strings.CutPrefix(line, "data:"); ok {
				data = append(data, strings.TrimPrefix(rest, " "))
			}
		}
		var m map[string]any
		if p := strings.Join(data, "\n"); strings.TrimSpace(p) != "" && json.Unmarshal([]byte(p), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestMCPProtocolRevisions(t *testing.T) {
	s := harness.Shared(t)
	led := newMCPLedger(t, s)
	anon := s.Anonymous()
	token := s.Member(t, harness.Unique("mcp-revisions")).Token(t, "revisions")
	led.note(token)
	post := func(body string, hdr ...string) (int, string, []byte) {
		h := append([]string{"Authorization: Bearer " + token, mcpJSON, mcpAccept}, hdr...)
		resp := anon.Do(t, "POST", "/mcp", body, h...)
		led.record(resp.Body)
		return resp.Status, resp.Header.Get("Content-Type"), resp.Body
	}

	t.Run("a batch under a revision that removed batches", func(t *testing.T) {
		batch := "[" + mcpClassicBody(2, "tools/list", nil) + "]"
		// control: without the header a batch is served by both images
		status, ct, body := post(batch)
		if msgs := mcpBatchAnswers(t, ct, body); status != 200 || len(msgs) != 1 || !slices.Equal(mcpToolNames(msgs[0].Result), mcpExpectedTools(s)) {
			t.Fatalf("a batch without the header: %d %.300s", status, body)
		}
		status, ct, body = post(batch, "MCP-Protocol-Version: 2025-06-18")
		msgs := mcpBatchAnswers(t, ct, body)
		if s.Fixed(harness.DevMCP2026) {
			if status != 400 || len(msgs) != 1 || msgs[0].Error == nil || msgs[0].Error.Code != -32600 ||
				msgs[0].Error.Message != "Bad Request: JSON-RPC batches are not supported in protocol revision 2025-06-18" {
				t.Fatalf("a batch under 2025-06-18: %d %.300s, want 400 -32600", status, body)
			}
		} else if status != 200 || len(msgs) != 1 || !slices.Equal(mcpToolNames(msgs[0].Result), mcpExpectedTools(s)) {
			t.Fatalf("a batch under 2025-06-18 (reference): %d %.300s, want it served", status, body)
		}
	})

	t.Run("initialize with invalid params", func(t *testing.T) {
		r := mcpPost(t, led, anon, token, mcpClassicBody(1, "initialize", map[string]any{}))
		want := -32603
		if s.Fixed(harness.DevMCP2026) {
			want = -32602
		}
		if r.Status != 200 || !r.HasMsg || r.Msg.Error == nil || r.Msg.Error.Code != want || r.Msg.Error.Message == "" {
			t.Fatalf("initialize with params {}: %d %.300s, want error %d", r.Status, r.Body, want)
		}
	})

	t.Run("subscriptions/listen", func(t *testing.T) {
		body := mcpModernBody("listen-1", "subscriptions/listen", map[string]any{"notifications": map[string]any{"toolsListChanged": true}}, nil)
		status, ct, raw := post(body, mcpModernHeaders("subscriptions/listen")...)
		if !s.Fixed(harness.DevMCP2026) {
			var m rpcMessage
			if status != 404 || json.Unmarshal(raw, &m) != nil || m.Error == nil || m.Error.Code != -32601 {
				t.Fatalf("subscriptions/listen (reference): %d %.300s, want 404 -32601", status, raw)
			}
			return
		}
		events := mcpStreamEvents(raw)
		if status != 200 || !mcpIsStream(ct) || len(events) != 2 {
			t.Fatalf("subscriptions/listen: %d %s %.400s, want an event stream of two messages", status, ct, raw)
		}
		ack, _ := events[0]["params"].(map[string]any)
		ackMeta, _ := ack["_meta"].(map[string]any)
		filter, _ := ack["notifications"].(map[string]any)
		if events[0]["method"] != "notifications/subscriptions/acknowledged" || ackMeta["io.modelcontextprotocol/subscriptionId"] != "listen-1" || filter == nil || len(filter) != 0 {
			t.Errorf("acknowledgment: %v", events[0])
		}
		result, _ := events[1]["result"].(map[string]any)
		meta, _ := result["_meta"].(map[string]any)
		if events[1]["id"] != "listen-1" || result["resultType"] != "complete" || meta["io.modelcontextprotocol/subscriptionId"] != "listen-1" {
			t.Errorf("completion: %v", events[1])
		}
	})

	// Control on both images: a known log level and unknown _meta keys do not change the answer.
	t.Run("a log level and unknown _meta keys are accepted", func(t *testing.T) {
		body := mcpModernBody(5, "tools/list", nil, map[string]any{"io.modelcontextprotocol/logLevel": "debug", "com.example/x": 1})
		r := mcpPost(t, led, anon, token, body, mcpModernHeaders("tools/list")...)
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil || !slices.Equal(mcpToolNames(r.Msg.Result), mcpExpectedTools(s)) {
			t.Fatalf("tools/list with logLevel: %d %.300s", r.Status, r.Body)
		}
	})

	t.Run("a log level that is no level", func(t *testing.T) {
		body := mcpModernBody(6, "tools/list", nil, map[string]any{"io.modelcontextprotocol/logLevel": "verbose"})
		r := mcpPost(t, led, anon, token, body, mcpModernHeaders("tools/list")...)
		if s.Fixed(harness.DevMCP2026) {
			if r.Status != 400 || !r.HasMsg || r.Msg.Error == nil || r.Msg.Error.Code != -32602 || !strings.Contains(r.Msg.Error.Message, "io.modelcontextprotocol/logLevel") {
				t.Fatalf("logLevel verbose: %d %.300s, want 400 -32602 naming the key", r.Status, r.Body)
			}
		} else if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil || !slices.Equal(mcpToolNames(r.Msg.Result), mcpExpectedTools(s)) {
			t.Fatalf("logLevel verbose (reference): %d %.300s, want it ignored", r.Status, r.Body)
		}
	})
}
