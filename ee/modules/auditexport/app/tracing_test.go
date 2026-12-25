// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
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
	d.ExportFromStart = true
	sealed(t, d, f, 1, 2, 3)
	d.Tracer = r // from here on: the sealing has a trace of its own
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
		kept  bool // the failure is returned, so the job's runner logs it, in the batch's span
	}{
		"refused":      {func(context.Context) error { return SendError{Reason: "status_503"} }, "", "status_503", false},
		"other":        {func(context.Context) error { return errors.New("private-text") }, "", reasonError, false},
		"not advanced": {func(context.Context) error { return nil }, "advance", kernel.ErrorLabel(errStore), true},
		"not recorded": {func(context.Context) error { return SendError{Reason: "timeout"} }, "failing", "timeout", true},
		"stopped":      {func(ctx context.Context) error { return ctx.Err() }, "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			d, f, r := tracedExport(t)
			f.sinkFail = c.store
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if name == "stopped" {
				cancel()
			}
			ctx, _ = kernel.WithJobRun(ctx)
			_, _ = DeliverPass(ctx, d, sendFunc(c.send))
			if got := r.Spans(); len(got) != 1 || got[0].ErrorType != c.want {
				t.Fatalf("spans %+v, want error.type %q", got, c.want)
			}
			if kept, ok := kernel.ActiveSpanOf(kernel.LogContext(ctx)); ok != c.kept || (ok && kept.SpanID() != r.Spans()[0].SpanID) {
				t.Errorf("the failure is logged in %+v", kept)
			}
		})
	}
}

func TestAPanickingSinkFailsItsSpan(t *testing.T) {
	d, _, r := tracedExport(t)
	ctx, _ := kernel.WithJobRun(context.Background())
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_, _ = DeliverPass(ctx, d, sendFunc(func(context.Context) error { panic("private-text") }))
	}()
	if got := r.Spans(); len(got) != 1 || got[0].ErrorType != "panic" {
		t.Fatalf("spans %+v", got)
	}
	if kept, _ := kernel.ActiveSpanOf(kernel.LogContext(ctx)); kept.SpanID() != r.Spans()[0].SpanID {
		t.Errorf("the panic is logged in %+v", kept)
	}
}

// appendFunc is a chain whose Append is one function.
type appendFunc struct {
	ChainStore
	do func(ctx context.Context) (int, error)
}

func (a appendFunc) Append(ctx context.Context, _ []domain.Record, _ func(Head, []domain.Record) (Plan, error)) (int, error) {
	return a.do(ctx)
}

func TestSealingIsATraceAndAnEmptyPassIsNot(t *testing.T) {
	f, r := &fakeLog{}, tracetest.New()
	d := depsOver(f, true, "fp")
	d.Tracer = r
	f.add(1, 2, 3)
	for range 3 { // the records, then nothing
		if _, err := SealPass(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	got := r.Spans()
	if len(got) != 1 {
		t.Fatalf("spans %+v", got)
	}
	if s := got[0]; s.Name != "audit_export.seal" || s.Kind != kernel.SpanInternal || s.ParentID != "" || s.ErrorType != "" ||
		!maps.Equal(s.Attrs, map[string]any{"mcp_registry.records": int64(3)}) {
		t.Errorf("span %+v", s)
	}
}

func TestAFailedSealFailsItsSpan(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(ctx context.Context) (int, error)
		want string
	}{
		"unverified head": {func(context.Context) (int, error) { return 0, ErrHeadUnverified }, "head_unverified"},
		"key not held":    {func(context.Context) (int, error) { return 0, ErrHeadKeyNotHeld }, "head_key_not_held"},
		"store":           {func(context.Context) (int, error) { return 0, errStore }, kernel.ErrorLabel(errStore)},
		"panic":           {func(context.Context) (int, error) { panic("private-text") }, "panic"},
		"stopped":         {nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx, _ = kernel.WithJobRun(ctx)
			f, r := &fakeLog{}, tracetest.New()
			f.add(1)
			d := depsOver(f, true, "fp")
			if c.do == nil {
				c.do = func(ctx context.Context) (int, error) { cancel(); return 0, ctx.Err() }
			}
			var inside kernel.TraceContext
			d.Tracer, d.Chain = r, appendFunc{do: func(ctx context.Context) (int, error) {
				inside, _ = kernel.ActiveSpanOf(ctx)
				return c.do(ctx)
			}}
			func() {
				defer func() { _ = recover() }()
				if _, err := SealPass(ctx, d); err == nil {
					t.Error("no error")
				}
			}()
			if got := r.Spans(); len(got) != 1 || got[0].ErrorType != c.want || got[0].SpanID != inside.SpanID() {
				t.Fatalf("spans %+v, want error.type %q; sealed in %+v", got, c.want, inside)
			}
			if kept, _ := kernel.ActiveSpanOf(kernel.LogContext(ctx)); (kept == inside) != (c.want != "") {
				t.Errorf("the failure is logged in %+v, the span was %+v", kept, inside)
			}
		})
	}
}
