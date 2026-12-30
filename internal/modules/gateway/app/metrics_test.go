package app_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

// fakeMetrics records every kernel.Metrics call as one line.
type fakeMetrics struct {
	mu    sync.Mutex
	lines []string
	durs  []time.Duration
}

func (m *fakeMetrics) add(s string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lines = append(m.lines, s)
}

func (m *fakeMetrics) CallFinished(server, outcome string, d time.Duration) {
	m.add("call " + server + " " + outcome)
	m.mu.Lock()
	m.durs = append(m.durs, d)
	m.mu.Unlock()
}

func (m *fakeMetrics) UpstreamError(server, kind string) { m.add("upstream " + server + " " + kind) }
func (m *fakeMetrics) LimiterHit(limiter string)         { m.add("limiter " + limiter) }
func (m *fakeMetrics) CallLogWriteFailed()               { m.add("log_failed") }
func (m *fakeMetrics) LeaseHeld(string, bool)            {}
func (m *fakeMetrics) EmbedWait(string, time.Duration)   {}

func (m *fakeMetrics) got() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.lines)
}

func withMetrics(h *harness) *fakeMetrics {
	m := &fakeMetrics{}
	h.d.Metrics = m
	return m
}

func wantMetrics(t *testing.T, m *fakeMetrics, want ...string) {
	t.Helper()
	if got := m.got(); !slices.Equal(got, want) {
		t.Fatalf("metrics %q, want %q", got, want)
	}
}

// Review point 5: an agent naming servers that do not exist must not grow the number of series.
// The server label is set only for a server found in the catalog; denied:not_found carries "".
func TestCallMetricsNeverLabelAnUnknownServer(t *testing.T) {
	cases := map[string]func(h *harness) string{
		"unknown server":           func(_ *harness) string { return "made-up-server.tool" },
		"known server, no tool":    func(_ *harness) string { return "gitea.nope" },
		"no dot":                   func(_ *harness) string { return "nodot" },
		"bad slug":                 func(_ *harness) string { return "Bad.X" },
		"server gone after lookup": func(h *harness) string { delete(h.cat.servers, "gitea"); return "gitea.create_issue" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			m := withMetrics(h)
			ref := setup(h)
			if _, err := h.call(context.Background(), ref, `{}`); err != nil {
				t.Fatal(err)
			}
			wantMetrics(t, m, "call  denied:not_found")
		})
	}
}

func TestEveryOutcomeIsCountedOnce(t *testing.T) {
	t.Run("ok, with its duration", func(t *testing.T) {
		h := newHarness()
		h.clock = &stepClock{t: epoch, steps: []time.Duration{1500 * time.Millisecond}}
		h.rebuild()
		m := withMetrics(h)
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "call gitea ok")
		if len(m.durs) != 1 || m.durs[0] != 1500*time.Millisecond {
			t.Fatalf("duration %v, want 1.5s", m.durs)
		}
	})
	t.Run("upstream error result", func(t *testing.T) {
		h := newHarness()
		m := withMetrics(h)
		h.up.steps = []upstreamStep{okResult(`{"content":[],"isError":true}`)}
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "call gitea upstream_error")
	})
	t.Run("timeout", func(t *testing.T) {
		h := newHarness()
		m := withMetrics(h)
		h.up.steps = []upstreamStep{{err: kernel.NewUpstreamError(kernel.UpstreamTimeout)}}
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "upstream gitea timeout", "call gitea timeout")
	})
	t.Run("invalid arguments", func(t *testing.T) {
		h := newHarness()
		m := withMetrics(h)
		h.val.bad = &app.ArgsCheck{Path: "/title", Message: "must be string"}
		if _, err := h.call(context.Background(), "gitea.create_issue", `{"title":1}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "call gitea denied:invalid_arguments")
	})
	t.Run("daily limit", func(t *testing.T) {
		h := newHarness()
		h.cat.servers["gitea"].DailyLimit = ip(0)
		m := withMetrics(h)
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "limiter quota", "call gitea denied:quota")
	})
	t.Run("calls in flight", func(t *testing.T) {
		h := newHarness()
		withLimiter(h, &fakeLimiter{limit: 8, refuse: true})
		m := withMetrics(h)
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		wantMetrics(t, m, "limiter concurrency", "call gitea denied:quota")
	})
	t.Run("401 retried then expired", func(t *testing.T) {
		h := newHarness()
		oauthServer(h)
		m := withMetrics(h)
		h.up.steps = []upstreamStep{unauthorized()}
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
			t.Fatal(err)
		}
		got := m.got()
		if got[len(got)-1] != "call gitea "+string(h.log.entries[0].Outcome) {
			t.Fatalf("metrics %q end with another call than the logged one", got)
		}
		for _, l := range got[:len(got)-1] {
			if l != "upstream gitea unauthorized" {
				t.Fatalf("metrics %q", got)
			}
		}
	})
	t.Run("unexpected failure", func(t *testing.T) {
		h := newHarness()
		m := withMetrics(h)
		h.cat.toolErr = errors.New("store down")
		if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err == nil {
			t.Fatal("no error")
		}
		wantMetrics(t, m, "call  "+string(domain.OutcomeTransportError))
	})
}

func TestAFailedCallLogWriteIsCounted(t *testing.T) {
	h := newHarness()
	m := withMetrics(h)
	h.log.err = errors.New("db down")
	if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
		t.Fatal(err)
	}
	wantMetrics(t, m, "call gitea ok", "log_failed")
}

// Without Deps.Metrics nothing is counted and nothing breaks.
func TestNoMetricsIsTheDefault(t *testing.T) {
	h := newHarness()
	h.log.err = errors.New("db down")
	if _, err := h.call(context.Background(), "gitea.create_issue", `{}`); err != nil {
		t.Fatal(err)
	}
}

func (m *fakeMetrics) EcosystemFeedPolled(string)       {}
func (m *fakeMetrics) EcosystemFeedSucceeded(time.Time) {}
