package app

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// The leader's onLead runs the scheduler for as long as the lead lasts. The elector waits for it
// to return before it renews again, so a lost lead (or the shutdown) must stop the jobs promptly:
// a job blocked on its context is cancelled and onLead returns at once.
func TestTheLeadsJobsStopPromptlyWhenTheLeadEnds(t *testing.T) {
	started := make(chan struct{}, 1)
	var ended atomic.Bool
	onLead := runJobsWhileLeading(discardLogger(), nil, nil, []scheduler.Job{{Name: "blocked", Every: time.Hour, Run: func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		ended.Store(true)
		return ctx.Err()
	}}}, servingNow())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); onLead(ctx) }()
	select {
	case <-started: // the at-start run of the lead
	case <-time.After(5 * time.Second):
		t.Fatal("the job's at-start run did not begin when the lead began")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("onLead did not return within 1 s after the lead ended")
	}
	if !ended.Load() {
		t.Fatal("onLead returned while the job was still running")
	}
}

// Each lead runs the jobs' at-start runs again: a second lead is a fresh schedule.
func TestEveryLeadRunsTheJobsAtStart(t *testing.T) {
	runs := make(chan struct{}, 4)
	onLead := runJobsWhileLeading(discardLogger(), nil, nil, []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		runs <- struct{}{}
		return nil
	}}}, servingNow())
	for lead := 1; lead <= 2; lead++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); onLead(ctx) }()
		select {
		case <-runs:
		case <-time.After(5 * time.Second):
			t.Fatalf("lead %d: no at-start run", lead)
		}
		cancel()
		<-done
	}
}

// A process whose first attempt did not lead runs FirstStart at the start of its first lead,
// before that lead's jobs, and never again on a later lead.
func TestTheFirstLeadRunsFirstStartOnceBeforeItsJobs(t *testing.T) {
	events := make(chan string, 8)
	first := onceFirstStart(discardLogger(), []func(context.Context){func(context.Context) { events <- "first start" }})
	onLead := runJobsWhileLeading(discardLogger(), nil, first, []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		events <- "job"
		return nil
	}}}, servingNow())
	var got []string
	for lead := 1; lead <= 2; lead++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); onLead(ctx) }()
		for {
			select {
			case e := <-events:
				got = append(got, e)
			case <-time.After(5 * time.Second):
				t.Fatalf("lead %d: no job run; events %v", lead, got)
			}
			if got[len(got)-1] == "job" {
				break
			}
		}
		cancel()
		<-done
	}
	if want := []string{"first start", "job", "job"}; !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

// FirstStart already run (the first attempt led) is not run again by the first onLead; a panic
// in it is logged and the lead's jobs still run.
func TestFirstStartRunsOncePerProcessAndSurvivesAPanic(t *testing.T) {
	var runs atomic.Int32
	logs := &logBuf{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	first := onceFirstStart(logger, []func(context.Context){func(context.Context) {
		runs.Add(1)
		panic("boom")
	}})
	jobRan := make(chan struct{}, 1)
	onLead := runJobsWhileLeading(logger, nil, first, []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		jobRan <- struct{}{}
		return nil
	}}}, servingNow())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); onLead(ctx) }()
	select {
	case <-jobRan:
	case <-time.After(5 * time.Second):
		t.Fatal("the lead's job did not run after FirstStart panicked")
	}
	cancel()
	<-done
	first(context.Background()) // a later call (TryFirst's, or a second lead's) runs nothing
	if n := runs.Load(); n != 1 {
		t.Fatalf("FirstStart ran %d times", n)
	}
	if len(logs.find(t, msgFirstStartPanicked)) != 1 {
		t.Fatalf("log %s", logs.String())
	}
}

// servingNow is a serving channel already closed: the port is open.
func servingNow() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// A lead taken before the port is open (the election renews while the model loads) runs neither
// FirstStart nor a job until serving is closed; a lead that ends first runs nothing.
func TestALeadWaitsForServing(t *testing.T) {
	events := make(chan string, 8)
	first := onceFirstStart(discardLogger(), []func(context.Context){func(context.Context) { events <- "first start" }})
	serving := make(chan struct{})
	onLead := runJobsWhileLeading(discardLogger(), nil, first, []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		events <- "job"
		return nil
	}}}, serving)

	ended, cancelEnded := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); onLead(ended) }()
	time.Sleep(100 * time.Millisecond) //nolint:forbidigo // nothing may run before serving
	cancelEnded()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a lead that ended before serving did not return")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go onLead(ctx)
	time.Sleep(100 * time.Millisecond) //nolint:forbidigo // nothing may run before serving
	select {
	case e := <-events:
		t.Fatalf("%s ran before serving", e)
	default:
	}
	close(serving)
	for _, want := range []string{"first start", "job"} {
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s after serving", want)
		}
	}
}
