package tracing

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The queue of ended spans: what does not fit is dropped.
const (
	maxQueue      = 2048
	maxBatch      = 512
	batchDelay    = 5 * time.Second
	exportTimeout = 30 * time.Second // one batch with its retries; a collector that never answers cuts the third attempt short
)

// shutdownTimeout bounds the last export.
const shutdownTimeout = 2 * time.Second

// spanLimits are the SDK's defaults, stated so that OTEL_SPAN_*_LIMIT and the like, which may be
// meant for another program, cannot cut what a span says.
var spanLimits = sdktrace.SpanLimits{
	AttributeValueLengthLimit:   sdktrace.DefaultAttributeValueLengthLimit,
	AttributeValueDepthLimit:    sdktrace.DefaultAttributeValueDepthLimit,
	AttributeCountLimit:         sdktrace.DefaultAttributeCountLimit,
	EventCountLimit:             sdktrace.DefaultEventCountLimit,
	LinkCountLimit:              sdktrace.DefaultLinkCountLimit,
	AttributePerEventCountLimit: sdktrace.DefaultAttributePerEventCountLimit,
	AttributePerLinkCountLimit:  sdktrace.DefaultAttributePerLinkCountLimit,
}

const scopeName = "github.com/ai-pipes/mcp-registry"

// Options is what New needs; the composition fills it from the configuration.
type Options struct {
	Endpoint                       string // the full URL of the traces endpoint
	Headers                        []Header
	ServiceName, Version, Instance string
	Attributes                     map[string]string // further resource attributes; they win over Version and Instance
	Sampler                        string            // a value of OTEL_TRACES_SAMPLER
	SamplerRatio                   float64           // for the traceidratio samplers
	Logger                         *slog.Logger
}

// Header is one header of an export request.
type Header struct {
	Name  string
	Value kernel.Secret
}

// Provider owns the spans' queue and their exporter.
type Provider struct {
	sdk    *sdktrace.TracerProvider
	client *client
	tracer kernel.Tracer
}

// New builds the provider and starts its export goroutine; it does no I/O. It replaces
// OpenTelemetry's process-wide error handler and logger, which write to stderr past our log. It
// does not set the global provider or propagator: libraries that use them (the MCP SDK) would open
// spans of their own.
func New(o Options) (*Provider, error) { return newProvider(o, retryPauses) }

func newProvider(o Options, pauses []time.Duration) (*Provider, error) {
	if u, err := url.Parse(o.Endpoint); err != nil || u.Host == "" {
		return nil, errors.New("tracing: invalid endpoint") // the parser's error quotes the URL
	}
	sampler, err := samplerOf(o.Sampler, o.SamplerRatio)
	if err != nil {
		return nil, err
	}
	otel.SetLogger(logr.Discard())
	log := &errorLog{log: o.Logger}
	otel.SetErrorHandler(log)

	c := newClient(o.Endpoint, o.Headers, pauses, log)
	exporter, err := otlptrace.New(context.Background(), c)
	if err != nil {
		return nil, err
	}
	sdk := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resourceOf(o)),
		sdktrace.WithSampler(sampler),
		sdktrace.WithRawSpanLimits(spanLimits),
		sdktrace.WithoutPanicRecording(), // a panic's text may quote values
		sdktrace.WithBatcher(exporter,
			sdktrace.WithMaxQueueSize(maxQueue), sdktrace.WithMaxExportBatchSize(maxBatch),
			sdktrace.WithBatchTimeout(batchDelay), sdktrace.WithExportTimeout(exportTimeout)),
	)
	return &Provider{sdk: sdk, client: c, tracer: tracer{sdk.Tracer(scopeName, trace.WithInstrumentationVersion(o.Version))}}, nil
}

func samplerOf(name string, ratio float64) (sdktrace.Sampler, error) {
	switch name {
	case "always_on":
		return sdktrace.AlwaysSample(), nil
	case "always_off":
		return sdktrace.NeverSample(), nil
	case "traceidratio":
		return sdktrace.TraceIDRatioBased(ratio), nil
	case "parentbased_always_on":
		return sdktrace.ParentBased(sdktrace.AlwaysSample()), nil
	case "parentbased_always_off":
		return sdktrace.ParentBased(sdktrace.NeverSample()), nil
	case "parentbased_traceidratio":
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio)), nil
	}
	return nil, errors.New("tracing: unknown sampler")
}

func resourceOf(o Options) *resource.Resource {
	attrs := []attribute.KeyValue{
		attribute.String("service.version", o.Version),
		attribute.String("service.instance.id", o.Instance),
	}
	for name, value := range o.Attributes {
		attrs = append(attrs, attribute.String(name, value))
	}
	// Of two attributes of one name the last one counts.
	return resource.NewSchemaless(append(attrs, attribute.String("service.name", o.ServiceName))...)
}

// Tracer is the port the modules open spans through.
func (p *Provider) Tracer() kernel.Tracer { return p.tracer }

// Shutdown exports the spans that have ended, for at most 2 s, and ends the exporter. It always
// returns nil: a collector that is away must not fail the gateway's stop.
func (p *Provider) Shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, shutdownTimeout)
	defer cancel()
	_ = p.sdk.Shutdown(ctx)
	p.client.abort()
	return nil
}

// tracer implements kernel.Tracer. The parent is read from the kernel's context values and the
// SDK's span is not left in the returned context: a library could open spans through it.
type tracer struct{ sdk trace.Tracer }

// StartRoot implements kernel.Tracer.
func (t tracer) StartRoot(ctx context.Context, name string, kind kernel.SpanKind, remote kernel.TraceContext, attrs ...kernel.SpanAttr) (context.Context, kernel.Span) {
	around, inside := kernel.ActiveSpanOf(ctx)
	if remote.Traceparent == "" {
		return t.open(ctx, name, kind, around, spanContext(around), attrs)
	}
	var links []trace.Link
	if inside {
		links = []trace.Link{{SpanContext: spanContext(around)}}
	}
	return t.open(ctx, name, kind, remote, spanContext(remote).WithRemote(true), attrs, trace.WithLinks(links...))
}

// Start implements kernel.Tracer.
func (t tracer) Start(ctx context.Context, name string, kind kernel.SpanKind, attrs ...kernel.SpanAttr) (context.Context, kernel.Span) {
	parent, ok := kernel.ActiveSpanOf(ctx)
	if !ok {
		return kernel.NoTracer.Start(ctx, name, kind)
	}
	return t.open(ctx, name, kind, parent, spanContext(parent), attrs)
}

// open starts a span under parent, whose SDK form is psc; the zero values start a new trace.
func (t tracer) open(ctx context.Context, name string, kind kernel.SpanKind, parent kernel.TraceContext, psc trace.SpanContext, attrs []kernel.SpanAttr, opts ...trace.SpanStartOption) (context.Context, kernel.Span) {
	opts = append(opts, trace.WithSpanKind(kindOf(kind)), trace.WithAttributes(attributes(attrs)...))
	_, s := t.sdk.Start(trace.ContextWithSpanContext(ctx, psc), name, opts...)
	sc := s.SpanContext()
	own := kernel.TraceContext{
		Traceparent: "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-" + sc.TraceFlags().String(),
		// As it came: no sampler of ours changes it, and the SDK's form of it may differ.
		Tracestate: parent.Tracestate,
	}
	return kernel.WithActiveSpan(ctx, own), span{s, own}
}

// spanContext is the SDK's form of a trace context; the zero value gives the zero value.
func spanContext(tc kernel.TraceContext) trace.SpanContext {
	traceID, err := trace.TraceIDFromHex(tc.TraceID())
	if err != nil {
		return trace.SpanContext{}
	}
	spanID, err := trace.SpanIDFromHex(tc.SpanID())
	if err != nil {
		return trace.SpanContext{}
	}
	flags, err := hex.DecodeString(tc.Traceparent[53:])
	if err != nil {
		return trace.SpanContext{}
	}
	state, _ := trace.ParseTraceState(tc.Tracestate) // one that is not valid is left out of the export
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.TraceFlags(flags[0]), TraceState: state,
	})
}

func kindOf(k kernel.SpanKind) trace.SpanKind {
	switch k {
	case kernel.SpanServer:
		return trace.SpanKindServer
	case kernel.SpanClient:
		return trace.SpanKindClient
	case kernel.SpanConsumer:
		return trace.SpanKindConsumer
	default:
		return trace.SpanKindInternal
	}
}

func attributes(attrs []kernel.SpanAttr) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(attrs))
	for _, a := range attrs {
		switch v := a.Value().(type) {
		case string:
			out = append(out, attribute.String(a.Key(), v))
		case int64:
			out = append(out, attribute.Int64(a.Key(), v))
		case bool:
			out = append(out, attribute.Bool(a.Key(), v))
		}
	}
	return out
}

// span implements kernel.Span.
type span struct {
	sdk trace.Span
	tc  kernel.TraceContext
}

func (s span) Set(attrs ...kernel.SpanAttr) { s.sdk.SetAttributes(attributes(attrs)...) }

func (s span) Fail(errorType string) {
	s.sdk.SetStatus(codes.Error, "")
	s.sdk.SetAttributes(attribute.String("error.type", errorType))
}

func (s span) Context() kernel.TraceContext { return s.tc }

func (s span) End() { s.sdk.End() }
