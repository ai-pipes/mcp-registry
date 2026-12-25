//go:build compat

package compat_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

// TestGatewayTracing judges OTEL_EXPORTER_OTLP_ENDPOINT on a stack that sets it (deviation tracing):
// the image under test exports the spans of a call in the trace of the agent that made it, and the
// upstream gets that trace with the span of the gateway's own request. The reference (2.4.0) does
// not know the variable: it exports nothing and forwards no trace context.
func TestGatewayTracing(t *testing.T) {
	collector := fakes.StartCollector(t)
	s := harness.Start(t, harness.Options{Env: map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": collector.Endpoint}})
	admin := s.Admin(t)
	led := newMCPLedger(t, s)
	token := s.Member(t, harness.Unique("tracing")).Token(t, "tracing")
	led.note(token)
	v, up, _ := erasServer(t, admin, fakes.EraLegacyOnly, nil)
	up.Reset()
	r := mcpPost(t, led, s.Anonymous(), token, mcpClassicBody(1, "tools/call", traceCallArgs(v.Slug)), "traceparent: "+traceParent, "tracestate: "+traceState)
	if r.Status != 200 || !r.HasMsg || r.Msg.Error != nil {
		t.Fatalf("tools/call: %d %.300s", r.Status, r.Body)
	}
	calls := up.Calls()
	if len(calls) != 1 {
		t.Fatalf("the upstream saw %d tools/call, want 1", len(calls))
	}
	sent := calls[0].Header.Get("traceparent")
	reqID := r.Header.Get("X-Request-Id")
	rec := traceAccessRecord(t, s, reqID)

	if !s.Fixed(harness.DevTracing) {
		if sent != "" || rec["traceId"] != nil || rec["spanId"] != nil {
			t.Errorf("reference: traceparent %q to the upstream, access record traceId %v spanId %v", sent, rec["traceId"], rec["spanId"])
		}
		// Twice as long as the image under test lets a span wait for its export.
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if n := collector.Requests(); n != 0 {
				t.Fatalf("reference: %d requests to the collector", n)
			}
		}
		return
	}

	const agentSpan = "b7ad6b7169203331" // the parent id of traceParent
	named := func(name string) *fakes.ExportedSpan {
		for _, x := range collector.Spans() {
			if x.TraceID == traceID && x.Name == name {
				return &x
			}
		}
		return nil
	}
	names := []string{"POST /mcp", "tools/call call_tool", "call_tool", "tools/call echo"}
	harness.EventuallyWithin(t, "the spans of the call", time.Minute, func() bool {
		for _, n := range names {
			if named(n) == nil {
				return false
			}
		}
		return true
	})
	// Each is the child of the one before, the first of the agent's span.
	parent := agentSpan
	for _, n := range names {
		x := named(n)
		if x.ParentID != parent {
			t.Errorf("the parent of %q is %s, want %s", n, x.ParentID, parent)
		}
		parent = x.SpanID
	}
	root := named("POST /mcp")
	if root.Attrs["mcp_registry.request_id"] != reqID || rec["traceId"] != traceID || rec["spanId"] != root.SpanID {
		t.Errorf("request %s: the span names %q, the access record traceId %v and spanId %v (the span is %s)",
			reqID, root.Attrs["mcp_registry.request_id"], rec["traceId"], rec["spanId"], root.SpanID)
	}
	if want := "00-" + traceID + "-" + named("tools/call echo").SpanID + "-01"; sent != want || strings.Contains(sent, agentSpan) {
		t.Errorf("the upstream got traceparent %q, want %q", sent, want)
	}
	if got := calls[0].Header.Get("tracestate"); got != traceState {
		t.Errorf("the upstream got tracestate %q, want the agent's", got)
	}
}
