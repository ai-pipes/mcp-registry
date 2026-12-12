package http

import (
	"encoding/json"
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// traceOf is the W3C trace context of a request (design Part F): a valid traceparent of the
// 2026-07-28 _meta (nil for a classic message) with that _meta's tracestate, else the traceparent
// and tracestate headers (the first value of each, both eras). Each source is a pair: a _meta
// traceparent never takes a header's tracestate. baggage is never read (spec "_meta >
// OpenTelemetry trace context" names it; the gateway does not forward it).
func traceOf(meta map[string]json.RawMessage, h http.Header) (kernel.TraceContext, bool) {
	var parent, state string
	if json.Unmarshal(meta["traceparent"], &parent) == nil {
		_ = json.Unmarshal(meta["tracestate"], &state) // not a string: none
		if tc, ok := kernel.ParseTraceContext(parent, state); ok {
			return tc, true
		}
	}
	return kernel.ParseTraceContext(h.Get("traceparent"), h.Get("tracestate"))
}

// useTrace judges the trace context of the message being served (meta: its 2026-07-28 _meta, nil
// for a classic one) and names its trace id in the access record.
func (x *exchange) useTrace(meta map[string]json.RawMessage) {
	tc, ok := traceOf(meta, x.r.Header)
	x.trace = tc
	if ok {
		httpx.SetLogTrace(x.r, tc.TraceID())
	}
}

// traceAttrs are the log attributes naming the trace id, none without a trace context.
func (x *exchange) traceAttrs() []any {
	if x.trace.Traceparent == "" {
		return nil
	}
	return []any{"traceId", x.trace.TraceID()}
}
