// Package scheduler runs periodic jobs in the background.
//
// A job either logs its own failure, calls kernel.FailJobRun and returns nil, or returns the error
// and relies on the "scheduler: job failed" record, never both. The composition root closes the pool only after
// the stop function has returned.
package scheduler

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// Job runs at start and then Every after each run ends. A failing run is logged and the
// schedule goes on. Every <= 0 means the job runs once.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
	// OwnSpans is set for a job that opens the spans of its work itself: one that runs until the
	// stop, whose span would never end, or one that mostly polls and finds nothing to do. Work whose
	// error ends the run calls kernel.KeepFailedSpan, so that the record of it names the work's span.
	OwnSpans bool
}

type newTimerFunc func(d time.Duration) (<-chan time.Time, func())

func realTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// Start runs every job in its own goroutine, each run of a periodic one in a span "job <name>" of
// its own (tracer nil: none; see Job.OwnSpans). stop cancels the context handed to jobs and the
// waits between runs, waits for the runs in flight and returns; nothing runs after it returns
// nil. If ctx ends first stop returns ctx.Err(). Safe to call twice.
func Start(logger *slog.Logger, tracer kernel.Tracer, jobs []Job) (stop func(ctx context.Context) error) {
	return start(logger, tracer, jobs, realTimer)
}

func start(logger *slog.Logger, tracer kernel.Tracer, jobs []Job, newTimer newTimerFunc) func(ctx context.Context) error {
	if logger == nil {
		logger = slog.Default()
	}
	tracer = kernel.TracerOr(tracer)
	// A job's audit records say they came from the schedule (Via scheduler).
	ctx, cancel := context.WithCancel(kernel.WithAuditVia(context.Background(), kernel.AuditViaScheduler))
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runJob(ctx, logger, tracer, j, newTimer)
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	var once sync.Once
	return func(stopCtx context.Context) error {
		once.Do(cancel)
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return stopCtx.Err()
		}
	}
}

func runJob(ctx context.Context, logger *slog.Logger, tracer kernel.Tracer, j Job, newTimer newTimerFunc) {
	for {
		if ctx.Err() != nil {
			return
		}
		runOnce(ctx, logger, tracer, j)
		if j.Every <= 0 || ctx.Err() != nil {
			return
		}
		ch, stopTimer := newTimer(j.Every)
		select {
		case <-ch:
		case <-ctx.Done():
			stopTimer()
			return
		}
	}
}

// runOnce is one run in its span, its failure logged there. A job that runs once has no span, as one
// with OwnSpans: such a run may last until the stop.
func runOnce(ctx context.Context, logger *slog.Logger, tracer kernel.Tracer, j Job) {
	if j.Every <= 0 || j.OwnSpans {
		tracer = kernel.NoTracer
	}
	ctx, span := tracer.StartRoot(ctx, "job "+j.Name, kernel.SpanInternal, kernel.TraceContext{})
	defer span.End()
	ctx, told := kernel.WithJobRun(ctx)
	err := run(ctx, j)
	if err == nil {
		if failure := told.Failure(); failure != "" && ctx.Err() == nil {
			span.Fail(failure)
		}
		return
	}
	ctx = kernel.LogContext(ctx)
	// A panic is logged also while stopping: it is a defect either way. An error is not,
	// a job interrupted by the stop fails for that reason.
	var jp jobPanic
	switch {
	case errors.As(err, &jp):
		span.Fail("panic")
		logger.ErrorContext(ctx, "scheduler: job panicked", "job", j.Name, "stack", jp.frames)
	case ctx.Err() != nil:
		return
	default:
		span.Fail(kernel.ErrorLabel(err))
	}
	logger.ErrorContext(ctx, "scheduler: job failed", "job", j.Name, logging.ErrAttr(err))
}

// jobPanic is the error a panicking job turns into. The panic value is dropped (it can quote
// values); frames name the call stack as "function file:line".
type jobPanic struct{ frames []string }

func (jobPanic) Error() string { return "job panicked" }

func run(ctx context.Context, j Job) (err error) {
	defer func() {
		if recover() != nil {
			err = jobPanic{frames: logging.PanicFrames()}
		}
	}()
	return j.Run(ctx)
}
