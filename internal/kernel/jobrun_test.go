package kernel_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

func TestAJobRunKeepsWhatItsWorkTells(t *testing.T) {
	ctx, run := kernel.WithJobRun(context.Background())
	if kernel.LogContext(ctx) != ctx || run.Failure() != "" {
		t.Fatal("a new run tells something")
	}
	kernel.KeepFailedSpan(ctx) // in no span, as with tracing off
	if kernel.LogContext(ctx) != ctx {
		t.Error("a span was kept where there is none")
	}
	inside, span := tracetest.New().StartRoot(ctx, "work", kernel.SpanInternal, kernel.TraceContext{})
	kernel.KeepFailedSpan(inside)
	kernel.FailJobRun(inside, "timeout")
	if got, ok := kernel.ActiveSpanOf(kernel.LogContext(ctx)); !ok || got != span.Context() {
		t.Errorf("the record is in %+v, want %+v", got, span.Context())
	}
	if _, ok := kernel.ActiveSpanOf(ctx); ok {
		t.Error("the context of the run itself holds the span")
	}
	if run.Failure() != "timeout" {
		t.Errorf("failure %q", run.Failure())
	}
	// the next run starts from nothing
	if next, again := kernel.WithJobRun(ctx); kernel.LogContext(next) != next || again.Failure() != "" {
		t.Error("a run inherits another's failure")
	}
}

func TestOutsideAJobRunNothingIsKept(t *testing.T) {
	ctx, _ := tracetest.New().StartRoot(context.Background(), "work", kernel.SpanInternal, kernel.TraceContext{})
	kernel.FailJobRun(ctx, "timeout")
	kernel.KeepFailedSpan(ctx)
	if kernel.LogContext(ctx) != ctx {
		t.Error("the context changed")
	}
}
