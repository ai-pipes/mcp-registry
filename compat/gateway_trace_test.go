//go:build compat

package compat_test

// W3C trace context (design 2026-12-10, Part F; deviation mcp-2026): the image under test reads an
// agent's traceparent and tracestate (from the _meta of a 2026-07-28 request, under deviation
// classic-meta-trace of a classic one too, else from the HTTP headers), forwards them to the
// upstream of the call (headers in both eras, _meta towards a modern upstream), never forwards
// baggage, and names the trace id in the access record. The reference (2.4.0) forwards nothing and
// logs no trace id. Each decided branch has the reference's beside it.

import (
	"encoding/json"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

const (
	traceParent  = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	traceID      = "0af7651916cd43dd8448eb211c80319c"
	traceState   = "congo=t61rcWkgMzE"
	traceBaggage = "userId=alice"
)

// traceCallArgs is call_tool's params for <slug>.echo.
func traceCallArgs(slug string) map[string]any {
	return map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": slug + ".echo", "arguments": map[string]any{"text": "hi"}}}
}

// traceAccessRecord waits for the access record of the request with that id.
func traceAccessRecord(t *testing.T, s *harness.Stack, reqID string) map[string]any {
	t.Helper()
	var found map[string]any
	awaitLogRecords(t, s, "the access record of request "+reqID, func(r map[string]any) bool {
		if r["msg"] == "request" && r["reqId"] == reqID {
			found = r
			return true
		}
		return false
	})
	return found
}

func TestGatewayTraceContext(t *testing.T) {
	s := harness.Shared(t)
	admin := s.Admin(t)
	led := newMCPLedger(t, s)
	anon := s.Anonymous()
	token := s.Member(t, harness.Unique("trace")).Token(t, "trace")
	led.note(token)
	decided := s.Fixed(harness.DevMCP2026)

	t.Run("a modern agent's trace context reaches a modern upstream", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraDual, nil)
		up.Reset()
		body := mcpModernBody(1, "tools/call", traceCallArgs(v.Slug), map[string]any{"traceparent": traceParent, "tracestate": traceState, "baggage": traceBaggage})
		r := mcpPost(t, led, anon, token, body, append(mcpModernHeaders("tools/call"), "Mcp-Name: call_tool")...)
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil {
			t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
		}
		calls := up.Calls()
		if len(calls) != 1 {
			t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
		}
		var meta map[string]any
		_ = json.Unmarshal(calls[0].Meta, &meta)
		h := calls[0].Header
		if h.Get("baggage") != "" || meta["baggage"] != nil {
			t.Fatalf("baggage forwarded: header %q, _meta %v", h.Get("baggage"), meta["baggage"])
		}
		if decided {
			if h.Get("traceparent") != traceParent || h.Get("tracestate") != traceState {
				t.Fatalf("headers traceparent %q tracestate %q, want the agent's", h.Get("traceparent"), h.Get("tracestate"))
			}
			if meta["traceparent"] != traceParent || meta["tracestate"] != traceState {
				t.Fatalf("_meta %v: want the agent's traceparent and tracestate", meta)
			}
		} else if h.Get("traceparent") != "" || h.Get("tracestate") != "" || meta["traceparent"] != nil {
			t.Fatalf("reference: forwarded a trace context: header %q, _meta %v", h.Get("traceparent"), meta)
		}
		rec := traceAccessRecord(t, s, r.Header.Get("X-Request-Id"))
		if decided {
			if rec["traceId"] != traceID {
				t.Fatalf("access record traceId %v, want %s", rec["traceId"], traceID)
			}
		} else if _, ok := rec["traceId"]; ok {
			t.Fatalf("reference: the access record has traceId: %v", rec)
		}
	})

	t.Run("a classic agent's traceparent header reaches a legacy upstream", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraLegacyOnly, nil)
		up.Reset()
		r := mcpPost(t, led, anon, token, mcpClassicBody(1, "tools/call", traceCallArgs(v.Slug)), "traceparent: "+traceParent, "baggage: "+traceBaggage)
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil {
			t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
		}
		calls := up.Calls()
		if len(calls) != 1 {
			t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
		}
		h := calls[0].Header
		if h.Get("baggage") != "" || h.Get("tracestate") != "" {
			t.Fatalf("baggage %q / tracestate %q forwarded", h.Get("baggage"), h.Get("tracestate"))
		}
		if decided {
			for _, req := range up.Requests() {
				if req.Method != "" && req.Header.Get("traceparent") != traceParent {
					t.Fatalf("%s: traceparent %q, want the agent's on every request of the call", req.Method, req.Header.Get("traceparent"))
				}
			}
		} else if h.Get("traceparent") != "" {
			t.Fatalf("reference: forwarded traceparent %q", h.Get("traceparent"))
		}
		rec := traceAccessRecord(t, s, r.Header.Get("X-Request-Id"))
		if decided {
			if rec["traceId"] != traceID {
				t.Fatalf("access record traceId %v, want %s", rec["traceId"], traceID)
			}
		} else if _, ok := rec["traceId"]; ok {
			t.Fatalf("reference: the access record has traceId: %v", rec)
		}
	})

	t.Run("a classic agent's _meta trace context reaches the upstream", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraLegacyOnly, nil)
		up.Reset()
		params := traceCallArgs(v.Slug)
		params["_meta"] = map[string]any{"traceparent": traceParent, "tracestate": traceState, "baggage": traceBaggage}
		r := mcpPost(t, led, anon, token, mcpClassicBody(1, "tools/call", params))
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil {
			t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
		}
		calls := up.Calls()
		if len(calls) != 1 {
			t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
		}
		h := calls[0].Header
		if h.Get("baggage") != "" {
			t.Fatalf("baggage %q forwarded", h.Get("baggage"))
		}
		rec := traceAccessRecord(t, s, r.Header.Get("X-Request-Id"))
		if s.Fixed(harness.DevClassicMetaTrace) {
			if h.Get("traceparent") != traceParent || h.Get("tracestate") != traceState {
				t.Fatalf("headers traceparent %q tracestate %q, want the agent's", h.Get("traceparent"), h.Get("tracestate"))
			}
			if rec["traceId"] != traceID {
				t.Fatalf("access record traceId %v, want %s", rec["traceId"], traceID)
			}
		} else {
			if h.Get("traceparent") != "" || h.Get("tracestate") != "" {
				t.Fatalf("reference: forwarded a trace context: traceparent %q tracestate %q", h.Get("traceparent"), h.Get("tracestate"))
			}
			if _, ok := rec["traceId"]; ok {
				t.Fatalf("reference: the access record has traceId: %v", rec)
			}
		}
	})

	// Control on both images: a traceparent of an unknown version is no trace context.
	t.Run("an invalid traceparent is not forwarded", func(t *testing.T) {
		v, up, _ := erasServer(t, admin, fakes.EraDual, nil)
		up.Reset()
		bad := "ff-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
		r := mcpPost(t, led, anon, token, mcpClassicBody(1, "tools/call", traceCallArgs(v.Slug)), "traceparent: "+bad, "tracestate: "+traceState)
		if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil {
			t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
		}
		for _, req := range up.Requests() {
			if req.Header.Get("traceparent") != "" || req.Header.Get("tracestate") != "" {
				t.Fatalf("%s: traceparent %q tracestate %q forwarded", req.Method, req.Header.Get("traceparent"), req.Header.Get("tracestate"))
			}
		}
		if rec := traceAccessRecord(t, s, r.Header.Get("X-Request-Id")); rec["traceId"] != nil {
			t.Fatalf("access record traceId %v for an invalid traceparent", rec["traceId"])
		}
	})
}
