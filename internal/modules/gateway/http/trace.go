package http

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// metaTraceOf is the W3C trace context of a 2026-07-28 _meta (nil for a classic message): a valid
// traceparent with that _meta's tracestate. baggage is never read (spec "_meta > OpenTelemetry trace
// context" names it; the gateway does not forward it).
func metaTraceOf(meta map[string]json.RawMessage) (kernel.TraceContext, bool) {
	var parent, state string
	if json.Unmarshal(meta["traceparent"], &parent) != nil {
		return kernel.TraceContext{}, false
	}
	_ = json.Unmarshal(meta["tracestate"], &state) // not a string: none
	return kernel.ParseTraceContext(parent, state)
}

// useTrace judges the trace context of the message being served (design Part F): that of its
// 2026-07-28 _meta (nil for a classic one), else the traceparent and tracestate headers (the first
// value of each, both eras). Each source is a pair: a _meta traceparent never takes a header's
// tracestate. With tracing off the access record names its trace id; with it on, the HTTP span's.
func (x *exchange) useTrace(meta map[string]json.RawMessage) {
	tc, ok := metaTraceOf(meta)
	x.metaTrace = tc
	if !ok {
		tc, ok = kernel.ParseTraceContext(x.r.Header.Get("traceparent"), x.r.Header.Get("tracestate"))
	}
	x.trace = tc
	if ok {
		httpx.SetLogTrace(x.r, tc.TraceID())
	}
}

// traced serves one JSON-RPC request inside a span of its own: a child of the agent's span when the
// message's _meta names one (the HTTP span is then a link), else of the HTTP span. While serve runs,
// spanCtx and trace are the span's; with tracing off both stay as they are.
func (x *exchange) traced(m message, serve func() outcome) outcome {
	name, attrs := x.describe(m)
	ctx, span := x.h.tracer.StartRoot(x.r.Context(), name, kernel.SpanServer, x.metaTrace, attrs...)
	outerCtx, outerTrace := x.spanCtx, x.trace
	x.spanCtx = ctx
	if tc := span.Context(); tc.Traceparent != "" {
		x.trace = tc
	}
	returned := false
	defer func() {
		if !returned {
			span.Fail("panic")
		}
		span.End()
		x.spanCtx, x.trace = outerCtx, outerTrace
	}()
	o := serve()
	returned = true
	switch {
	case o.unexpected:
		span.Fail("internal_error")
	case o.err != nil:
		span.Fail(strconv.Itoa(o.err.Code))
	}
	return o
}

// describe is the name and the attributes of a request's span. The method, the tool and the revision
// are the agent's words, so each is named only when the gateway knows it.
func (x *exchange) describe(m message) (string, []kernel.SpanAttr) {
	name := "_OTHER"
	if slices.Contains(gatewayMethods, m.method) || x.h.surface.serves(m.method) {
		name = m.method
	}
	attrs := []kernel.SpanAttr{kernel.AttrString("mcp.method.name", name)}
	if x.headerVersion == modernRevision || slices.Contains(headerRevisions, x.headerVersion) {
		attrs = append(attrs, kernel.AttrString("mcp.protocol.version", x.headerVersion))
	}
	if tool, ok := m.nameOf(); ok && m.method == "tools/call" && x.h.surface.lists(tool) {
		name += " " + tool
		attrs = append(attrs, kernel.AttrString("gen_ai.tool.name", tool))
	}
	return name, attrs
}

// traceAttrs are the log attributes naming the trace id, none without a trace context.
func (x *exchange) traceAttrs() []any {
	if x.trace.Traceparent == "" {
		return nil
	}
	return []any{"traceId", x.trace.TraceID()}
}
