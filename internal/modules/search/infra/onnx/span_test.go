package onnx

import (
	"context"
	"maps"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

func wantWait(t *testing.T, s tracetest.Span, root kernel.Span, lane, errorType string) {
	t.Helper()
	if s.Name != "search.embed.wait" || s.Kind != kernel.SpanInternal || s.ParentID != root.Context().SpanID() ||
		s.ErrorType != errorType || !maps.Equal(s.Attrs, map[string]any{"lane": lane}) {
		t.Errorf("span %+v, want search.embed.wait of lane %q, error.type %q", s, lane, errorType)
	}
}

// tracedEmbedder has one slot, held by a passage embedded outside any span (which makes no span).
func tracedEmbedder(t *testing.T) (*Embedder, *gatedSession, *tracetest.Recorder, chan error) {
	t.Helper()
	e, _, sess := gatedEmbedder(t, 1, 1)
	r := tracetest.New()
	e.tracer = r
	first := make(chan error, 1)
	go func() { _, err := e.EmbedPassage(context.Background(), "p"); first <- err }()
	waitEntered(t, sess, 1)
	return e, sess, r, first
}

// The span is open while the query waits for the slot and ended once the model runs.
func TestTheWaitSpanCoversTheWaitForASlot(t *testing.T) {
	e, sess, r, first := tracedEmbedder(t)
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanInternal, kernel.TraceContext{})
	second := make(chan error, 1)
	go func() { _, err := e.EmbedQuery(ctx, "q"); second <- err }()
	eventually(t, "the query queued", func() bool { q, _ := waiting(e); return q == 1 })
	if got := r.Spans(); len(got) != 0 {
		t.Fatalf("ended while the query still waits: %+v", got)
	}
	sess.gate <- struct{}{}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	waitEntered(t, sess, 1) // the query's run has begun and is held by the gate
	spans := r.Spans()
	if len(spans) != 1 {
		t.Fatalf("spans during the run: %+v", spans)
	}
	wantWait(t, spans[0], root, "query", "")
	sess.gate <- struct{}{}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

func TestACancelledWaitFailsItsSpan(t *testing.T) {
	e, sess, r, first := tracedEmbedder(t)
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanInternal, kernel.TraceContext{})
	ctx, cancel := context.WithCancel(ctx)
	second := make(chan error, 1)
	go func() { _, err := e.EmbedPassage(ctx, "p2"); second <- err }()
	eventually(t, "the passage queued", func() bool { _, p := waiting(e); return p == 1 })
	cancel()
	if err := <-second; err == nil {
		t.Fatal("no error")
	}
	spans := r.Spans()
	if len(spans) != 1 {
		t.Fatalf("spans %+v", spans)
	}
	wantWait(t, spans[0], root, "passage", kernel.ErrorLabel(context.Canceled))
	sess.gate <- struct{}{}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestTheTracerComesFromTheOptions(t *testing.T) {
	r := tracetest.New()
	if e := newEmbedderWith(nil, Options{Tracer: r}); e.tracer != kernel.Tracer(r) {
		t.Errorf("tracer %T", e.tracer)
	}
	if e := newEmbedderWith(nil, Options{}); e.tracer != kernel.NoTracer {
		t.Errorf("tracer %T, want NoTracer", e.tracer)
	}
}
