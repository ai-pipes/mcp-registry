package kernel

import (
	"context"
	"net/url"
	"strconv"
)

// SpanKind is the OpenTelemetry span kind.
type SpanKind int

// The span kinds the gateway opens.
const (
	SpanInternal SpanKind = iota
	SpanServer
	SpanClient
	SpanConsumer
)

// SpanAttr is one attribute of a span. A value is known to the gateway or enumerated: never an
// argument, a result, a query, a secret, a person, a whole URL or an error text.
type SpanAttr struct {
	name  string
	value any
}

// AttrString is a text attribute.
func AttrString(key, value string) SpanAttr { return SpanAttr{key, value} }

// AttrInt is an integer attribute.
func AttrInt(key string, value int64) SpanAttr { return SpanAttr{key, value} }

// AttrBool is a boolean attribute.
func AttrBool(key string, value bool) SpanAttr { return SpanAttr{key, value} }

// Key is the attribute's name.
func (a SpanAttr) Key() string { return a.name }

// Value is a string, an int64 or a bool.
func (a SpanAttr) Value() any { return a.value }

// ServerAttrs are server.address and server.port of the server a request to u goes to, and nothing
// else of the URL; none for a URL no HTTP request can go to.
func ServerAttrs(u *url.URL) []SpanAttr {
	var port int64
	switch u.Scheme {
	case "http":
		port = 80
	case "https":
		port = 443
	}
	if port == 0 || u.Hostname() == "" {
		return nil
	}
	if p, err := strconv.ParseUint(u.Port(), 10, 16); err == nil {
		port = int64(p)
	}
	return []SpanAttr{AttrString("server.address", u.Hostname()), AttrInt("server.port", port)}
}

// Tracer is the narrow port through which the modules open spans (implemented by
// internal/platform/tracing, the only package that imports OpenTelemetry). A method that opens a
// span returns a context in which TraceContextOf gives its Context; one that opens none returns ctx
// as it is.
type Tracer interface {
	// StartRoot opens a span that needs no span around it: a received request, a job, a delivery.
	// Parent: remote when it is set, else the span of ctx, else none (a new trace). With both,
	// the span of ctx is attached as a link.
	StartRoot(ctx context.Context, name string, kind SpanKind, remote TraceContext, attrs ...SpanAttr) (context.Context, Span)
	// Start opens a child of the span of ctx; without one it does nothing.
	Start(ctx context.Context, name string, kind SpanKind, attrs ...SpanAttr) (context.Context, Span)
}

// Span is one open span.
type Span interface {
	Set(attrs ...SpanAttr)
	// Fail sets the status Error and error.type, which is a code of a bounded set or an
	// ErrorLabel; never a message.
	Fail(errorType string)
	// Context is zero for a span that is not there.
	Context() TraceContext
	End()
}

// NoTracer is tracing turned off: it leaves the context as it is.
var NoTracer Tracer = noTracer{}

// TracerOr is t, or NoTracer when t is nil.
func TracerOr(t Tracer) Tracer {
	if t == nil {
		return NoTracer
	}
	return t
}

type noTracer struct{}

func (noTracer) StartRoot(ctx context.Context, _ string, _ SpanKind, _ TraceContext, _ ...SpanAttr) (context.Context, Span) {
	return ctx, noSpan{}
}

func (noTracer) Start(ctx context.Context, _ string, _ SpanKind, _ ...SpanAttr) (context.Context, Span) {
	return ctx, noSpan{}
}

type noSpan struct{}

func (noSpan) Set(...SpanAttr)       {}
func (noSpan) Fail(string)           {}
func (noSpan) Context() TraceContext { return TraceContext{} }
func (noSpan) End()                  {}
