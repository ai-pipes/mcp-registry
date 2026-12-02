package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/connections"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func withLimiter(h *harness, l *fakeLimiter) {
	h.d.Concurrency = l
}

// wantBalanced fails unless exactly one slot was taken and it was given back.
func wantBalanced(t *testing.T, l *fakeLimiter) {
	t.Helper()
	asked, acquired, released := l.counts()
	if asked != 1 || acquired != 1 || released != 1 {
		t.Fatalf("limiter asked %d, acquired %d, released %d; want 1, 1, 1", asked, acquired, released)
	}
}

func TestCallToolRefusesWhenThePersonHasTooManyCallsInFlight(t *testing.T) {
	h := newHarness()
	oauthServer(h)
	h.cat.servers["gitea"].DailyLimit = ip(5)
	l := &fakeLimiter{limit: 8, refuse: true}
	withLimiter(h, l)
	res, err := h.call(context.Background(), "gitea.create_issue", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	wantText(t, res, domain.TextTooManyCalls(8))
	wantText(t, res, "Too many calls in progress for you (limit 8). Try again when one finishes.")
	h.wantOneRow(t, domain.OutcomeDeniedQuota)
	if len(h.up.calls) != 0 {
		t.Fatal("upstream was called")
	}
	if len(h.creds.calls) != 0 {
		t.Fatal("credentials were resolved for a refused call")
	}
	if len(h.quota.requests) != 0 {
		t.Fatal("the daily quota was spent for a refused call")
	}
	if l.users[0] != "u-alice" {
		t.Fatalf("limiter asked for %q, want the caller", l.users[0])
	}
}

func TestCallToolChecksArgumentsBeforeTheLimit(t *testing.T) {
	h := newHarness()
	l := &fakeLimiter{limit: 8}
	withLimiter(h, l)
	h.val.bad = &app.ArgsCheck{Path: "/title", Message: "must be string"}
	if _, err := h.call(context.Background(), "gitea.create_issue", `{"title":1}`); err != nil {
		t.Fatal(err)
	}
	h.wantOneRow(t, domain.OutcomeDeniedInvalidArgs)
	if asked, _, _ := l.counts(); asked != 0 {
		t.Fatal("the limiter was asked before the arguments were checked")
	}
}

func TestCallToolChecksTheToolBeforeTheLimit(t *testing.T) {
	h := newHarness()
	l := &fakeLimiter{limit: 8}
	withLimiter(h, l)
	if _, err := h.call(context.Background(), "gitea.nope", `{}`); err != nil {
		t.Fatal(err)
	}
	h.wantOneRow(t, domain.OutcomeDeniedNotFound)
	if asked, _, _ := l.counts(); asked != 0 {
		t.Fatal("the limiter was asked for a tool that is not usable")
	}
}

func TestCallToolHoldsItsSlotWhileUpstreamRunsAndReleasesItAfter(t *testing.T) {
	h := newHarness()
	l := &fakeLimiter{limit: 8}
	withLimiter(h, l)
	var heldDuringCall bool
	h.up.steps = []upstreamStep{{wait: func(context.Context) error {
		_, acquired, released := l.counts()
		heldDuringCall = acquired == 1 && released == 0
		return nil
	}, result: []byte(`{"content":[]}`)}}
	if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
		t.Fatal(err)
	}
	if !heldDuringCall {
		t.Fatal("the slot was not held while upstream ran")
	}
	h.wantOneRow(t, domain.OutcomeOK)
	wantBalanced(t, l)
}

func TestCallToolReleasesItsSlotWhenUpstreamPanics(t *testing.T) {
	h := newHarness()
	l := &fakeLimiter{limit: 8}
	withLimiter(h, l)
	h.up.steps = []upstreamStep{{wait: func(context.Context) error { panic("boom") }}}
	if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err == nil {
		t.Fatal("a panic is an unexpected failure")
	}
	h.wantOneRow(t, domain.OutcomeTransportError)
	wantBalanced(t, l)
}

func TestCallToolReleasesItsSlotWhenTheCallIsCancelled(t *testing.T) {
	t.Run("by the shutdown", func(t *testing.T) {
		h := newHarness()
		base, shutdown := context.WithCancel(context.Background())
		h.d.BaseContext = base
		l := &fakeLimiter{limit: 8}
		withLimiter(h, l)
		started := make(chan struct{})
		h.up.steps = []upstreamStep{{wait: func(c context.Context) error {
			close(started)
			<-c.Done()
			return c.Err()
		}}}
		done := make(chan error, 1)
		go func() {
			_, err := h.call(context.Background(), "gitea.create_issue", `{}`)
			done <- err
		}()
		<-started
		shutdown()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the call was not cancelled")
		}
		h.wantOneRow(t, domain.OutcomeTransportError)
		wantBalanced(t, l)
	})
	t.Run("by the client leaving", func(t *testing.T) {
		h := newHarness()
		l := &fakeLimiter{limit: 8}
		withLimiter(h, l)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := h.call(ctx, "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantBalanced(t, l)
	})
}

func TestCallToolReleasesItsSlotWhenUpstreamTimesOut(t *testing.T) {
	h := newHarness()
	l := &fakeLimiter{limit: 8}
	withLimiter(h, l)
	h.up.steps = []upstreamStep{{err: kernel.NewUpstreamError(kernel.UpstreamTimeout)}}
	if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
		t.Fatal(err)
	}
	h.wantOneRow(t, domain.OutcomeTimeout)
	wantBalanced(t, l)
}

func TestCallToolReleasesItsSlotOnEveryRefusalAfterTheLimit(t *testing.T) {
	for name, setup := range map[string]func(h *harness){
		"needs connection": func(h *harness) {
			oauthServer(h)
			h.creds.results = []connections.CredentialResult{{Failure: connections.FailureNeedsConnection}}
		},
		"daily limit": func(h *harness) {
			h.cat.servers["gitea"].DailyLimit = ip(0)
		},
		"credential error": func(h *harness) {
			oauthServer(h)
			h.creds.err = context.DeadlineExceeded
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			setup(h)
			l := &fakeLimiter{limit: 8}
			withLimiter(h, l)
			_, _ = h.call(context.Background(), "gitea.create_issue", `{}`)
			wantBalanced(t, l)
		})
	}
}
