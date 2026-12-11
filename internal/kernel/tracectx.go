package kernel

import "context"

// TraceContext is the W3C trace context of an agent's request (2026-07-28 "_meta > OpenTelemetry
// trace context", W3C Trace Context): Traceparent is a valid traceparent, Tracestate the tracestate or "".
// The zero value is "no trace context". The gateway only propagates it: it emits no spans. W3C
// baggage is never carried.
type TraceContext struct {
	Traceparent, Tracestate string
}

// maxTraceState bounds a tracestate (W3C's recommended limit for propagation).
const maxTraceState = 512

// ParseTraceContext judges a traceparent and a tracestate. The traceparent must be version 00 in
// lower-case hex with a non-zero trace id and parent id, else there is no trace context at all (a
// tracestate without a valid traceparent is ignored, as W3C says). A tracestate longer than 512
// characters or with a byte outside 0x20..0x7e is dropped and the traceparent kept.
func ParseTraceContext(parent, state string) (TraceContext, bool) {
	if !validTraceParent(parent) {
		return TraceContext{}, false
	}
	if !validTraceState(state) {
		state = ""
	}
	return TraceContext{Traceparent: parent, Tracestate: state}, true
}

// TraceID is the 32 hex digits of the trace id ("" for the zero value).
func (t TraceContext) TraceID() string {
	if len(t.Traceparent) != 55 {
		return ""
	}
	return t.Traceparent[3:35]
}

func validTraceParent(p string) bool {
	if len(p) != 55 || p[0] != '0' || p[1] != '0' || p[2] != '-' || p[35] != '-' || p[52] != '-' {
		return false
	}
	for _, f := range [][2]int{{3, 35}, {36, 52}, {53, 55}} {
		for i := f[0]; i < f[1]; i++ {
			if c := p[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return !allZero(p[3:35]) && !allZero(p[36:52])
}

func allZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func validTraceState(s string) bool {
	if s == "" || len(s) > maxTraceState {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

type traceKey struct{}

// WithTraceContext returns ctx carrying t; the zero value carries none. The values survive
// context.WithoutCancel, so a call detached from its request keeps its trace context.
func WithTraceContext(ctx context.Context, t TraceContext) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

// TraceContextOf returns the trace context ctx carries (false: none).
func TraceContextOf(ctx context.Context) (TraceContext, bool) {
	t, _ := ctx.Value(traceKey{}).(TraceContext)
	return t, t.Traceparent != ""
}
