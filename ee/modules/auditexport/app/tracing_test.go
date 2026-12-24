// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

// sendFunc is a sink of one function.
type sendFunc func(ctx context.Context) error

func (sendFunc) Name() string                                 { return "webhook" }
func (f sendFunc) Send(ctx context.Context, _ [][]byte) error { return f(ctx) }

// tracedExport is a sink three records behind.
func tracedExport(t *testing.T) (Deps, *fakeLog, *tracetest.Recorder) {
	t.Helper()
	f, r := &fakeLog{}, tracetest.New()
	d, _ := exportDeps(f, &movingClock{t: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}, &bytes.Buffer{})
	d.Tracer, d.ExportFromStart = r, true
	sealed(t, d, f, 1, 2, 3)
	return d, f, r
}

func TestABatchIsATraceAndAnEmptyPassIsNot(t *testing.T) {
	d, _, r := tracedExport(t)
	var inside kernel.TraceContext
	s := sendFunc(func(ctx context.Context) error { inside, _ = kernel.ActiveSpanOf(ctx); return nil })
	for range 3 { // the batch, then nothing
		if _, err := Deliver(context.Background(), d, s); err != nil {
			t.Fatal(err)
		}
	}
	got := r.Spans()
	if len(got) != 1 {
		t.Fatalf("spans %+v", got)
	}
	want := map[string]any{"mcp_registry.sink": "webhook", "mcp_registry.records": int64(3)}
	if b := got[0]; b.Name != "audit_export.batch" || b.Kind != kernel.SpanInternal || b.ParentID != "" || b.ErrorType != "" || !maps.Equal(b.Attrs, want) {
		t.Errorf("span %+v", b)
	}
	if inside.SpanID() != got[0].SpanID {
		t.Errorf("sent in %+v", inside)
	}
}

func TestAFailedBatchFailsItsSpan(t *testing.T) {
	for name, c := range map[string]struct {
		send  func(context.Context) error
		store string // the store call that fails
		want  string
	}{
		"refused":      {func(context.Context) error { return SendError{Reason: "status_503"} }, "", "status_503"},
		"other":        {func(context.Context) error { return errors.New("private-text") }, "", reasonError},
		"not advanced": {func(context.Context) error { return nil }, "advance", kernel.ErrorLabel(errStore)},
		"not recorded": {func(context.Context) error { return SendError{Reason: "timeout"} }, "failing", "timeout"},
		"stopped":      {func(ctx context.Context) error { return ctx.Err() }, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d, f, r := tracedExport(t)
			f.sinkFail = c.store
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if name == "stopped" {
				cancel()
			}
			_, _ = DeliverPass(ctx, d, sendFunc(c.send))
			if got := r.Spans(); len(got) != 1 || got[0].ErrorType != c.want {
				t.Fatalf("spans %+v, want error.type %q", got, c.want)
			}
		})
	}
}

func TestAPanickingSinkFailsItsSpan(t *testing.T) {
	d, _, r := tracedExport(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_, _ = DeliverPass(context.Background(), d, sendFunc(func(context.Context) error { panic("private-text") }))
	}()
	if got := r.Spans(); len(got) != 1 || got[0].ErrorType != "panic" {
		t.Fatalf("spans %+v", got)
	}
}
