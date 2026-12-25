package tracing

import (
	"context"
	"encoding/hex"
	"io"
	"maps"
	"testing"

	"go.opentelemetry.io/otel/trace"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

const (
	remoteTrace = "0af7651916cd43dd8448eb211c80319c"
	remoteSpan  = "b7ad6b7169203331"
)

func remote(flags string) kernel.TraceContext {
	return kernel.TraceContext{Traceparent: "00-" + remoteTrace + "-" + remoteSpan + "-" + flags, Tracestate: "vendor=1,other=2"}
}

// exported returns the spans the collector received, in the Recorder's form.
func exported(t *testing.T, c *collector) []tracetest.Span {
	t.Helper()
	kinds := map[tracepb.Span_SpanKind]kernel.SpanKind{
		tracepb.Span_SPAN_KIND_INTERNAL: kernel.SpanInternal, tracepb.Span_SPAN_KIND_SERVER: kernel.SpanServer,
		tracepb.Span_SPAN_KIND_CLIENT: kernel.SpanClient, tracepb.Span_SPAN_KIND_CONSUMER: kernel.SpanConsumer,
	}
	var out []tracetest.Span
	for _, r := range c.got() {
		for _, rs := range r.export(t).GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, s := range ss.GetSpans() {
					kind, ok := kinds[s.GetKind()]
					if !ok {
						t.Fatalf("span %s has the kind %v", s.GetName(), s.GetKind())
					}
					span := tracetest.Span{
						Name: s.GetName(), SpanID: hex.EncodeToString(s.GetSpanId()), ParentID: hex.EncodeToString(s.GetParentSpanId()),
						TraceID: hex.EncodeToString(s.GetTraceId()), Kind: kind, Attrs: map[string]any{},
					}
					for _, a := range s.GetAttributes() {
						switch v := a.GetValue(); a.GetKey() {
						case "text":
							span.Attrs["text"] = v.GetStringValue()
						case "number":
							span.Attrs["number"] = v.GetIntValue()
						case "flag":
							span.Attrs["flag"] = v.GetBoolValue()
						case "error.type":
							span.ErrorType = v.GetStringValue()
						default:
							t.Fatalf("attribute %s", a.GetKey())
						}
					}
					if failed := s.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR; failed != (span.ErrorType != "") || s.GetStatus().GetMessage() != "" {
						t.Fatalf("status %v with error.type %q", s.GetStatus(), span.ErrorType)
					}
					for _, l := range s.GetLinks() {
						span.LinkedSpanIDs = append(span.LinkedSpanIDs, hex.EncodeToString(l.GetSpanId()))
					}
					out = append(out, span)
				}
			}
		}
	}
	return out
}

// wanted is a span of a case: parent and link are names of other spans, or "remote".
type wanted struct {
	parent, link, errorType string
	kind                    kernel.SpanKind
	attrs                   map[string]any
}

// TestTracerFollowsTheParentRules holds the exporter's tracer and the Recorder, which stands in for
// it in the other packages' tests, to the same cases.
func TestTracerFollowsTheParentRules(t *testing.T) {
	none := kernel.TraceContext{}
	background := context.Background()
	for _, tc := range []struct {
		name string
		run  func(tr kernel.Tracer)
		want map[string]wanted
	}{
		{"a child without a span around it is not there", func(tr kernel.Tracer) {
			_, s := tr.Start(background, "child", kernel.SpanClient)
			s.Set(kernel.AttrBool("flag", true))
			s.Fail("timeout")
			s.End()
			_, s = tr.Start(kernel.WithTraceContext(background, remote("01")), "child of an agent", kernel.SpanClient)
			s.End()
		}, map[string]wanted{}},
		{"a root starts a trace", func(tr kernel.Tracer) {
			_, s := tr.StartRoot(kernel.WithTraceContext(background, remote("01")), "root", kernel.SpanConsumer, none, kernel.AttrString("text", "a"))
			s.Set(kernel.AttrInt("number", 7), kernel.AttrBool("flag", true))
			s.End()
			s.Set(kernel.AttrString("text", "late"))
			s.Fail("late")
			s.End()
		}, map[string]wanted{"root": {kind: kernel.SpanConsumer, attrs: map[string]any{"text": "a", "number": int64(7), "flag": true}}}},
		{"children", func(tr kernel.Tracer) {
			ctx, root := tr.StartRoot(background, "root", kernel.SpanServer, none)
			ctx, child := tr.Start(ctx, "child", kernel.SpanInternal)
			_, grandchild := tr.Start(ctx, "grandchild", kernel.SpanClient, kernel.AttrInt("number", 1))
			grandchild.Fail("http_500")
			grandchild.End()
			child.End()
			root.End()
		}, map[string]wanted{
			"root":       {kind: kernel.SpanServer},
			"child":      {parent: "root"},
			"grandchild": {parent: "child", kind: kernel.SpanClient, errorType: "http_500", attrs: map[string]any{"number": int64(1)}},
		}},
		{"a remote parent", func(tr kernel.Tracer) {
			_, s := tr.StartRoot(background, "root", kernel.SpanServer, remote("01"))
			s.End()
		}, map[string]wanted{"root": {parent: "remote", kind: kernel.SpanServer}}},
		{"a remote parent wins and the span around is linked", func(tr kernel.Tracer) {
			ctx, outer := tr.StartRoot(background, "outer", kernel.SpanServer, none)
			ctx, inner := tr.StartRoot(ctx, "inner", kernel.SpanServer, remote("01"))
			_, child := tr.Start(ctx, "child", kernel.SpanInternal)
			child.End()
			inner.End()
			outer.End()
		}, map[string]wanted{
			"outer": {kind: kernel.SpanServer},
			"inner": {parent: "remote", link: "outer", kind: kernel.SpanServer},
			"child": {parent: "inner"},
		}},
		{"a root falls back to the span around it", func(tr kernel.Tracer) {
			ctx, outer := tr.StartRoot(background, "outer", kernel.SpanServer, none)
			_, inner := tr.StartRoot(ctx, "inner", kernel.SpanServer, none)
			inner.End()
			outer.End()
		}, map[string]wanted{"outer": {kind: kernel.SpanServer}, "inner": {parent: "outer", kind: kernel.SpanServer}}},
	} {
		check := func(t *testing.T, spans []tracetest.Span) {
			t.Helper()
			byName := map[string]tracetest.Span{"remote": {SpanID: remoteSpan, TraceID: remoteTrace}}
			for _, s := range spans {
				byName[s.Name] = s
			}
			if len(spans) != len(tc.want) {
				t.Fatalf("spans %+v", spans)
			}
			for name, w := range tc.want {
				got, ok := byName[name]
				if !ok {
					t.Fatalf("no span %s in %+v", name, spans)
				}
				parent, linked := byName[w.parent], byName[w.link]
				if got.ParentID != parent.SpanID || (w.parent != "" && got.TraceID != parent.TraceID) || (w.parent == "" && got.TraceID == remoteTrace) {
					t.Errorf("%s: parent %q, trace %q, want those of %q", name, got.ParentID, got.TraceID, w.parent)
				}
				if (w.link == "") != (len(got.LinkedSpanIDs) == 0) || (w.link != "" && got.LinkedSpanIDs[0] != linked.SpanID) {
					t.Errorf("%s: links %v, want %q", name, got.LinkedSpanIDs, w.link)
				}
				if got.Kind != w.kind || got.ErrorType != w.errorType || !maps.Equal(got.Attrs, w.attrs) {
					t.Errorf("%s: %+v, want %+v", name, got, w)
				}
			}
		}
		t.Run(tc.name+"/recorder", func(t *testing.T) {
			r := tracetest.New()
			tc.run(r)
			check(t, r.Spans())
		})
		t.Run(tc.name+"/exported", func(t *testing.T) {
			c := newCollector(t, nil)
			p := provider(t, options(c.URL, io.Discard), noPauses)
			tc.run(p.Tracer())
			if err := flush(p); err != nil {
				t.Fatal(err)
			}
			check(t, exported(t, c))
		})
	}
}

func TestTracerGivesTheContextOfItsSpan(t *testing.T) {
	c := newCollector(t, nil)
	p := provider(t, options(c.URL, io.Discard), noPauses)
	if ctx, s := p.Tracer().Start(context.Background(), "child", kernel.SpanClient); ctx != context.Background() || s.Context() != (kernel.TraceContext{}) {
		t.Fatalf("a span without a parent: %+v", s.Context())
	}

	ctx, root := p.Tracer().StartRoot(context.Background(), "root", kernel.SpanServer, remote("01"))
	ctx, child := p.Tracer().Start(ctx, "child", kernel.SpanClient)
	tc := child.Context()
	if active, _ := kernel.ActiveSpanOf(ctx); active != tc {
		t.Fatalf("active span %+v, want %+v", active, tc)
	}
	if carried, _ := kernel.TraceContextOf(ctx); carried != tc {
		t.Fatalf("trace context %+v, want %+v", carried, tc)
	}
	if parsed, ok := kernel.ParseTraceContext(tc.Traceparent, tc.Tracestate); !ok || parsed != tc || tc.TraceID() != remoteTrace || tc.Tracestate != "vendor=1,other=2" {
		t.Fatalf("trace context %+v", tc)
	}
	// A library that looks for an OpenTelemetry span in the context must not find ours, or it would
	// open its own spans through it.
	if trace.SpanFromContext(ctx).SpanContext().IsValid() {
		t.Fatal("the context carries an OpenTelemetry span")
	}
	child.End()
	root.End()
	if err := flush(p); err != nil {
		t.Fatal(err)
	}
	for _, s := range c.got()[0].export(t).GetResourceSpans()[0].GetScopeSpans()[0].GetSpans() {
		if s.GetTraceState() != "vendor=1,other=2" {
			t.Errorf("%s: tracestate %q", s.GetName(), s.GetTraceState())
		}
	}
}

func TestAnUnsampledRemoteParentIsNotExported(t *testing.T) {
	c := newCollector(t, nil)
	p := provider(t, options(c.URL, io.Discard), noPauses)
	ctx, root := p.Tracer().StartRoot(context.Background(), "root", kernel.SpanServer, remote("00"))
	_, child := p.Tracer().Start(ctx, "child", kernel.SpanInternal)
	for _, s := range []kernel.Span{root, child} {
		tc, ok := kernel.ParseTraceContext(s.Context().Traceparent, s.Context().Tracestate)
		if !ok || tc.TraceID() != remoteTrace || tc.SpanID() == remoteSpan || tc.Traceparent[53:] != "00" || tc.Tracestate != "vendor=1,other=2" {
			t.Errorf("trace context %+v", s.Context())
		}
		s.End()
	}
	if err := flush(p); err != nil {
		t.Fatal(err)
	}
	if n := len(c.got()); n != 0 {
		t.Fatalf("%d exports", n)
	}
}

func TestSamplers(t *testing.T) {
	none, sampled, unsampled := kernel.TraceContext{}, remote("01"), remote("00")
	for _, tc := range []struct {
		sampler string
		ratio   float64
		want    [3]bool // without a parent, with a sampled one, with an unsampled one
	}{
		{"always_on", 1, [3]bool{true, true, true}},
		{"always_off", 1, [3]bool{false, false, false}},
		{"traceidratio", 1, [3]bool{true, true, true}},
		{"traceidratio", 0, [3]bool{false, false, false}},
		{"parentbased_always_on", 1, [3]bool{true, true, false}},
		{"parentbased_always_off", 1, [3]bool{false, true, false}},
		{"parentbased_traceidratio", 0, [3]bool{false, true, false}},
		{"parentbased_traceidratio", 1, [3]bool{true, true, false}},
	} {
		o := options("http://127.0.0.1:1", io.Discard)
		o.Sampler, o.SamplerRatio = tc.sampler, tc.ratio
		p := provider(t, o, noPauses)
		for i, parent := range []kernel.TraceContext{none, sampled, unsampled} {
			_, s := p.Tracer().StartRoot(context.Background(), "root", kernel.SpanServer, parent) // never ended, so never exported
			flags, err := hex.DecodeString(s.Context().Traceparent[53:])
			if err != nil {
				t.Fatal(err)
			}
			if got := flags[0]&1 == 1; got != tc.want[i] {
				t.Errorf("%s %v, parent %d: sampled %v", tc.sampler, tc.ratio, i, got)
			}
		}
	}
}

// The SDK reads limits of its own from the environment, where they may be meant for another program:
// they must not cut or drop what a span says.
func TestTheEnvironmentDoesNotLimitSpans(t *testing.T) {
	for _, name := range []string{
		"OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT", "OTEL_SPAN_ATTRIBUTE_COUNT_LIMIT", "OTEL_SPAN_LINK_COUNT_LIMIT",
		"OTEL_SPAN_EVENT_COUNT_LIMIT", "OTEL_LINK_ATTRIBUTE_COUNT_LIMIT", "OTEL_EVENT_ATTRIBUTE_COUNT_LIMIT",
	} {
		t.Setenv(name, "1")
	}
	c := newCollector(t, nil)
	p := provider(t, options(c.URL, io.Discard), noPauses)
	ctx, outer := p.Tracer().StartRoot(context.Background(), "outer", kernel.SpanServer, kernel.TraceContext{})
	_, inner := p.Tracer().StartRoot(ctx, "inner", kernel.SpanServer, remote("01"), kernel.AttrString("text", "a whole value"), kernel.AttrInt("number", 7))
	inner.Set(kernel.AttrBool("flag", true))
	inner.End()
	outer.End()
	if err := flush(p); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"text": "a whole value", "number": int64(7), "flag": true}
	got := exported(t, c)
	if len(got) != 2 || !maps.Equal(got[0].Attrs, want) || len(got[0].LinkedSpanIDs) != 1 {
		t.Fatalf("spans %+v, want one with %v and a link", got, want)
	}
}
