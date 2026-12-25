package kernel

import (
	"context"
	"sync/atomic"
)

// JobRun is what the work of one run of a scheduled job tells whoever runs and logs it, besides its
// error: the error itself stays as it is, so its label and its chain are those of the failure. It
// lives as long as the context of that run.
type JobRun struct {
	failure atomic.Pointer[string]
	span    atomic.Pointer[TraceContext]
}

type jobRunKey struct{}

// WithJobRun returns the context of a new run.
func WithJobRun(ctx context.Context) (context.Context, *JobRun) {
	r := &JobRun{}
	return context.WithValue(ctx, jobRunKey{}, r), r
}

// Failure is the error.type given to FailJobRun, "" without one.
func (r *JobRun) Failure() string {
	if f := r.failure.Load(); f != nil {
		return *f
	}
	return ""
}

// FailJobRun is for a job that has logged its own failure and returns nil: the span of the run fails
// with errorType (see Span.Fail) and nothing more is logged. Outside a run it does nothing.
func FailJobRun(ctx context.Context, errorType string) {
	if r, ok := ctx.Value(jobRunKey{}).(*JobRun); ok {
		r.failure.Store(&errorType)
	}
}

// KeepFailedSpan is for work that ends its own root span and leaves the failure to be logged by its
// caller: the span of ctx is the one LogContext gives. The work must end the run with that failure.
// Outside a run or a span it does nothing.
func KeepFailedSpan(ctx context.Context) {
	r, inRun := ctx.Value(jobRunKey{}).(*JobRun)
	if span, ok := ActiveSpanOf(ctx); ok && inRun {
		r.span.Store(&span)
	}
}

// LogContext is the context to log a failed run with: in the span KeepFailedSpan has kept, else ctx
// as it is. It is for that record only: the span has ended.
func LogContext(ctx context.Context) context.Context {
	if r, ok := ctx.Value(jobRunKey{}).(*JobRun); ok {
		if span := r.span.Load(); span != nil {
			return WithActiveSpan(ctx, *span)
		}
	}
	return ctx
}
