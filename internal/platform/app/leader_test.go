package app

import (
	"context"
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
	onLead := runJobsWhileLeading(discardLogger(), []scheduler.Job{{Name: "blocked", Every: time.Hour, Run: func(ctx context.Context) error {
		started <- struct{}{}
		<-ctx.Done()
		ended.Store(true)
		return ctx.Err()
	}}})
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
	onLead := runJobsWhileLeading(discardLogger(), []scheduler.Job{{Name: "j", Every: time.Hour, Run: func(context.Context) error {
		runs <- struct{}{}
		return nil
	}}})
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
