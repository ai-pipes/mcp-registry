package kernel_test

import (
	"context"
	"maps"
	"net/url"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const agentParent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func TestNoTracerLeavesTheContextAlone(t *testing.T) {
	agent, ok := kernel.ParseTraceContext(agentParent, "a=1")
	if !ok {
		t.Fatal("parse")
	}
	ctx := kernel.WithTraceContext(context.Background(), agent)
	starts := map[string]func() (context.Context, kernel.Span){
		"root": func() (context.Context, kernel.Span) {
			return kernel.NoTracer.StartRoot(ctx, "r", kernel.SpanServer, agent, kernel.AttrBool("b", true))
		},
		"child": func() (context.Context, kernel.Span) {
			return kernel.TracerOr(nil).Start(ctx, "c", kernel.SpanInternal)
		},
	}
	for name, start := range starts {
		ctx2, span := start()
		if ctx2 != ctx {
			t.Errorf("%s: the context changed", name)
		}
		if got, _ := kernel.TraceContextOf(ctx2); got != agent {
			t.Errorf("%s: trace context %+v", name, got)
		}
		if _, ok := kernel.ActiveSpanOf(ctx2); ok {
			t.Errorf("%s: an agent's trace context is not an active span", name)
		}
		span.Set(kernel.AttrString("k", "v"))
		span.Fail("x")
		if span.Context() != (kernel.TraceContext{}) {
			t.Errorf("%s: span context %+v", name, span.Context())
		}
		span.End()
	}
}

func TestWithActiveSpanSetsTheTraceContext(t *testing.T) {
	own := kernel.TraceContext{Traceparent: agentParent, Tracestate: "a=1"}
	ctx := context.WithoutCancel(kernel.WithActiveSpan(context.Background(), own))
	if got, ok := kernel.ActiveSpanOf(ctx); !ok || got != own {
		t.Fatalf("active %+v %v", got, ok)
	}
	if got, ok := kernel.TraceContextOf(ctx); !ok || got != own {
		t.Fatalf("trace context %+v %v", got, ok)
	}
}

func TestSpanAttr(t *testing.T) {
	for _, c := range []struct {
		attr  kernel.SpanAttr
		value any
	}{
		{kernel.AttrString("k", "v"), "v"},
		{kernel.AttrInt("k", 7), int64(7)},
		{kernel.AttrBool("k", true), true},
	} {
		if c.attr.Key() != "k" || c.attr.Value() != c.value {
			t.Errorf("%q=%#v, want %#v", c.attr.Key(), c.attr.Value(), c.value)
		}
	}
}

func TestSpanID(t *testing.T) {
	tc, ok := kernel.ParseTraceContext(agentParent, "")
	if !ok || tc.SpanID() != "b7ad6b7169203331" {
		t.Fatalf("span id %q", tc.SpanID())
	}
	if got := (kernel.TraceContext{}).SpanID(); got != "" {
		t.Fatalf("zero value: %q", got)
	}
}

func TestServerAttrsAreTheAddressAndThePortAlone(t *testing.T) {
	for raw, want := range map[string]map[string]any{
		"https://idp.example/a?b=c":     {"server.address": "idp.example", "server.port": int64(443)},
		"http://u:p@idp.example/":       {"server.address": "idp.example", "server.port": int64(80)},
		"http://[2001:db8::1]:8080/mcp": {"server.address": "2001:db8::1", "server.port": int64(8080)},
		"ftp://idp.example/":            {},
		"":                              {},
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]any{}
		for _, a := range kernel.ServerAttrs(u) {
			got[a.Key()] = a.Value()
		}
		if !maps.Equal(got, want) {
			t.Errorf("%q: %v, want %v", raw, got, want)
		}
	}
}
