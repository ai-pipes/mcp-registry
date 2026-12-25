package tracetest_test

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

var _ kernel.Tracer = (*tracetest.Recorder)(nil)

func remote(t *testing.T) kernel.TraceContext {
	t.Helper()
	tc, ok := kernel.ParseTraceContext("00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "vendor=1")
	if !ok {
		t.Fatal("parse")
	}
	return tc
}

func TestRecorderStartsNoChildWithoutAParent(t *testing.T) {
	r := tracetest.New()
	// An agent's trace context alone is no span of the gateway.
	for _, ctx := range []context.Context{context.Background(), kernel.WithTraceContext(context.Background(), remote(t))} {
		ctx2, span := r.Start(ctx, "child", kernel.SpanClient)
		if ctx2 != ctx || span.Context() != (kernel.TraceContext{}) {
			t.Fatalf("context changed or span %+v", span.Context())
		}
		span.End()
	}
	if got := r.Spans(); len(got) != 0 {
		t.Fatalf("spans %+v", got)
	}
}

func TestRecorderRootAndChild(t *testing.T) {
	r := tracetest.New()
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{}, kernel.AttrString("a", "1"))
	if got, _ := kernel.TraceContextOf(ctx); got != root.Context() {
		t.Fatalf("trace context %+v, span %+v", got, root.Context())
	}
	if got, ok := kernel.ActiveSpanOf(ctx); !ok || got != root.Context() {
		t.Fatalf("active span %+v", got)
	}
	childCtx, child := r.Start(ctx, "child", kernel.SpanClient, kernel.AttrBool("b", true))
	if got, _ := kernel.TraceContextOf(childCtx); got != child.Context() {
		t.Fatalf("child context %+v", got)
	}
	if _, ok := kernel.ParseTraceContext(child.Context().Traceparent, ""); !ok {
		t.Fatalf("invalid traceparent %q", child.Context().Traceparent)
	}
	child.Set(kernel.AttrInt("n", 2))
	child.Fail("timeout")
	child.End()
	child.Set(kernel.AttrInt("late", 1))
	child.Fail("late")
	child.End()
	root.End()

	got := r.Spans()
	if len(got) != 2 || got[0].Name != "child" || got[1].Name != "root" {
		t.Fatalf("spans in the order of their end: %+v", got)
	}
	c, p := got[0], got[1]
	if p.ParentID != "" || p.Kind != kernel.SpanServer || p.ErrorType != "" || !maps.Equal(p.Attrs, map[string]any{"a": "1"}) {
		t.Fatalf("root %+v", p)
	}
	if c.ParentID != p.SpanID || c.TraceID != p.TraceID || c.SpanID == p.SpanID || c.SpanID != child.Context().SpanID() ||
		c.TraceID != child.Context().TraceID() || c.Kind != kernel.SpanClient || c.ErrorType != "timeout" ||
		!maps.Equal(c.Attrs, map[string]any{"b": true, "n": int64(2)}) || len(c.LinkedSpanIDs) != 0 {
		t.Fatalf("child %+v", c)
	}
}

func TestRecorderRemoteParentWinsAndLinksTheAmbientSpan(t *testing.T) {
	r := tracetest.New()
	ctx, ambient := r.StartRoot(context.Background(), "http", kernel.SpanServer, kernel.TraceContext{})
	ctx2, mcp := r.StartRoot(ctx, "mcp", kernel.SpanServer, remote(t))
	_, inner := r.Start(ctx2, "inner", kernel.SpanInternal)
	inner.End()
	mcp.End()
	ambient.End()

	got := r.Spans()
	in, m, amb := got[0], got[1], got[2]
	if m.ParentID != "b7ad6b7169203331" || m.TraceID != "0af7651916cd43dd8448eb211c80319c" ||
		!slices.Equal(m.LinkedSpanIDs, []string{amb.SpanID}) {
		t.Fatalf("remote parent: %+v", m)
	}
	if in.ParentID != m.SpanID || in.TraceID != m.TraceID {
		t.Fatalf("inner %+v", in)
	}
	if mcp.Context().Tracestate != "vendor=1" || inner.Context().Tracestate != "vendor=1" {
		t.Fatalf("tracestate %q %q", mcp.Context().Tracestate, inner.Context().Tracestate)
	}
}

func TestRecorderRootFallsBackToTheSpanOfTheContext(t *testing.T) {
	r := tracetest.New()
	ctx, outer := r.StartRoot(context.Background(), "outer", kernel.SpanServer, kernel.TraceContext{})
	_, nested := r.StartRoot(ctx, "nested", kernel.SpanConsumer, kernel.TraceContext{})
	_, other := r.StartRoot(context.Background(), "other", kernel.SpanInternal, kernel.TraceContext{})
	nested.End()
	other.End()
	outer.End()

	got := r.Spans()
	if got[0].ParentID != got[2].SpanID || got[0].TraceID != got[2].TraceID || len(got[0].LinkedSpanIDs) != 0 {
		t.Fatalf("nested %+v", got[0])
	}
	if got[1].ParentID != "" || got[1].TraceID == got[2].TraceID {
		t.Fatalf("a new trace: %+v", got[1])
	}
}

func TestRecorderIsSafeForConcurrentUse(t *testing.T) {
	r := tracetest.New()
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanInternal, kernel.TraceContext{})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, s := r.Start(ctx, "child", kernel.SpanInternal)
			s.Set(kernel.AttrBool("b", true))
			root.Set(kernel.AttrBool("r", true))
			s.End()
			_ = r.Spans()
		})
	}
	wg.Wait()
	root.End()
	ids := map[string]bool{}
	for _, s := range r.Spans() {
		ids[s.SpanID] = true
	}
	if len(ids) != 21 {
		t.Fatalf("%d distinct ids", len(ids))
	}
}
