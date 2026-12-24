package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

func tracedLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(logging.WithTrace(logging.New("info", buf).Handler()))
}

func stopJobs(t *testing.T, stop func(context.Context) error) {
	t.Helper()
	if err := stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// Every run of a periodic job is a trace of its own, in which the job works.
func TestEveryRunOfAJobIsATrace(t *testing.T) {
	r, timers := tracetest.New(), newFakeTimers()
	inside := make(chan kernel.TraceContext, 2)
	stop := start(nil, r, []Job{{Name: "tidy", Every: time.Hour, Run: func(ctx context.Context) error {
		tc, _ := kernel.ActiveSpanOf(ctx)
		inside <- tc
		return nil
	}}}, timers.newTimer)
	timers.next(t).fire <- time.Time{}
	timers.next(t)
	stopJobs(t, stop)

	spans := r.Spans()
	if len(spans) != 2 || spans[0].TraceID == spans[1].TraceID {
		t.Fatalf("spans %+v", spans)
	}
	for _, s := range spans {
		if s.Name != "job tidy" || s.Kind != kernel.SpanInternal || s.ParentID != "" || s.ErrorType != "" || len(s.Attrs) != 0 {
			t.Errorf("span %+v", s)
		}
		if tc := <-inside; tc.SpanID() != s.SpanID {
			t.Errorf("the job ran in %+v, its span is %s", tc, s.SpanID)
		}
	}
}

func TestAFailedJobFailsItsSpanAndItsRecordsNameIt(t *testing.T) {
	for name, c := range map[string]struct {
		run     func(context.Context) error
		want    string
		records int
	}{
		"error": {func(context.Context) error { return errors.New("password=hunter2") }, "errors.errorString", 1},
		"panic": {func(context.Context) error { panic("password=hunter2") }, "panic", 2},
	} {
		t.Run(name, func(t *testing.T) {
			r, timers := tracetest.New(), newFakeTimers()
			var buf bytes.Buffer
			stop := start(tracedLogger(&buf), r, []Job{{Name: "j", Every: time.Hour, Run: c.run}}, timers.newTimer)
			timers.next(t)
			stopJobs(t, stop)
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != c.records || !strings.Contains(buf.String(), "scheduler: job failed") {
				t.Fatalf("records %q", lines)
			}
			spans := r.Spans()
			if len(spans) != 1 || spans[0].ErrorType != c.want {
				t.Fatalf("spans %+v", spans)
			}
			span := spans[0]
			for _, line := range lines {
				var rec map[string]any
				if err := json.Unmarshal([]byte(line), &rec); err != nil || rec["traceId"] != span.TraceID || rec["spanId"] != span.SpanID {
					t.Errorf("record %s, span %+v", line, span)
				}
			}
		})
	}
}

// A run that the stop interrupts is no failure, as in the log; a panic is one also then.
func TestAJobInterruptedByTheStopDidNotFail(t *testing.T) {
	for name, c := range map[string]struct {
		end  func(ctx context.Context) error
		want string
	}{
		"error": {func(ctx context.Context) error { return ctx.Err() }, ""},
		"panic": {func(context.Context) error { panic("x") }, "panic"},
	} {
		t.Run(name, func(t *testing.T) {
			r := tracetest.New()
			started := make(chan struct{})
			stop := start(tracedLogger(&bytes.Buffer{}), r, []Job{{Name: "j", Every: time.Hour, Run: func(ctx context.Context) error {
				close(started)
				<-ctx.Done()
				return c.end(ctx)
			}}}, newFakeTimers().newTimer)
			recv(t, started, "the run")
			stopJobs(t, stop)
			if spans := r.Spans(); len(spans) != 1 || spans[0].ErrorType != c.want {
				t.Fatalf("spans %+v", spans)
			}
		})
	}
}

// A job that runs until the stop, or opens its spans itself, works in no span of the scheduler.
func TestJobsWithoutASpanOfTheScheduler(t *testing.T) {
	for name, j := range map[string]Job{
		"runs once": {Name: "j"},
		"own spans": {Name: "j", Every: time.Hour, OwnSpans: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := tracetest.New()
			inside := make(chan bool, 1)
			j.Run = func(ctx context.Context) error {
				_, ok := kernel.ActiveSpanOf(ctx)
				inside <- ok
				return errors.New("x")
			}
			stop := start(tracedLogger(&bytes.Buffer{}), r, []Job{j}, newFakeTimers().newTimer)
			if recv(t, inside, "the run") {
				t.Error("the job ran in a span")
			}
			stopJobs(t, stop)
			if spans := r.Spans(); len(spans) != 0 {
				t.Fatalf("spans %+v", spans)
			}
		})
	}
}
