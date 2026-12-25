package leader

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// wait bounds every wait of a test on the elector's goroutine (real time; never reached when the
// elector behaves).
const wait = 10 * time.Second

// fakeTime is the elector's clock and timer source: time moves only by Advance, which fires the
// timers that are then due.
type fakeTime struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	at      time.Time
	ch      chan time.Time
	stopped bool
}

func newFakeTime() *fakeTime {
	return &fakeTime{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
}

func (f *fakeTime) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeTime) newTimer(d time.Duration) (<-chan time.Time, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{at: f.now.Add(d), ch: make(chan time.Time, 1)}
	f.timers = append(f.timers, t)
	return t.ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		t.stopped = true
	}
}

func (f *fakeTime) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	keep := f.timers[:0]
	for _, t := range f.timers {
		switch {
		case t.stopped:
		case !t.at.After(f.now):
			t.ch <- f.now
		default:
			keep = append(keep, t)
		}
	}
	f.timers = keep
}

// fakeStore answers Acquire with the queued answers in order, then with the last one.
type fakeStore struct {
	mu         sync.Mutex
	answers    []answer
	acquires   int
	released   []string
	releaseErr error
	// deadlines records, per Acquire, how long its context had left (-1 without a deadline).
	deadlines []time.Duration
	// during runs inside Acquire, before it answers (to let fake time pass during the call).
	during func()
}

type answer struct {
	held bool
	err  error
}

func (s *fakeStore) answer(a ...answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers = append(s.answers, a...)
}

func (s *fakeStore) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acquires++
	left := time.Duration(-1)
	if d, ok := ctx.Deadline(); ok {
		left = time.Until(d)
	}
	s.deadlines = append(s.deadlines, left)
	if s.during != nil {
		s.during()
	}
	if name != "leader" || holder != "me" || ttl != TTL {
		return false, errors.New("unexpected arguments")
	}
	a := s.answers[0]
	if len(s.answers) > 1 {
		s.answers = s.answers[1:]
	}
	return a.held, a.err
}

func (s *fakeStore) Release(_ context.Context, name, holder string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.released = append(s.released, name+"/"+holder)
	return s.releaseErr
}

func (s *fakeStore) deadline(i int) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadlines[i]
}

func (s *fakeStore) acquired() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acquires
}

// recordingMetrics records LeaseHeld; the rest of kernel.Metrics counts nothing.
type recordingMetrics struct {
	mu   sync.Mutex
	held []string
}

func (*recordingMetrics) CallFinished(string, string, time.Duration) {}
func (*recordingMetrics) UpstreamError(string, string)               {}
func (*recordingMetrics) LimiterHit(string)                          {}
func (*recordingMetrics) CallLogWriteFailed()                        {}
func (*recordingMetrics) EmbedWait(string, time.Duration)            {}

func (m *recordingMetrics) LeaseHeld(name string, held bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if held {
		m.held = append(m.held, name+"=1")
	} else {
		m.held = append(m.held, name+"=0")
	}
}

func (m *recordingMetrics) last() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.held) == 0 {
		return ""
	}
	return m.held[len(m.held)-1]
}

// harness is one elector on a fake store and fake time, with a log buffer, and the runs of onLead.
type harness struct {
	t       *testing.T
	store   *fakeStore
	time    *fakeTime
	metrics *recordingMetrics
	log     *bytes.Buffer
	e       *Elector
	idle    chan struct{}
	leads   chan context.Context
	stopRun context.CancelFunc
	runDone chan struct{}
}

func newHarness(t *testing.T, first ...answer) *harness {
	t.Helper()
	h := &harness{
		t: t, store: &fakeStore{}, time: newFakeTime(), metrics: &recordingMetrics{}, log: &bytes.Buffer{},
		idle: make(chan struct{}, 100), leads: make(chan context.Context, 10),
	}
	h.store.answer(first...)
	logger := slog.New(slog.NewTextHandler(&syncWriter{w: h.log}, nil))
	h.e = New(h.store, "me", Options{Name: "leader", Clock: h.time, Logger: logger, Metrics: h.metrics})
	h.e.newTimer = h.time.newTimer
	h.e.idle = func() { h.idle <- struct{}{} }
	return h
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// run starts Run; onLead records its context and blocks until it is cancelled.
func (h *harness) run() {
	ctx, cancel := context.WithCancel(context.Background())
	h.stopRun = cancel
	h.runDone = make(chan struct{})
	go func() {
		defer close(h.runDone)
		h.e.Run(ctx, func(ctx context.Context) {
			h.leads <- ctx
			<-ctx.Done()
		})
	}()
	h.t.Cleanup(func() {
		cancel()
		<-h.runDone
	})
	h.waitIdle()
}

// waitIdle waits until the elector's loop blocks for its next wake-up.
func (h *harness) waitIdle() {
	h.t.Helper()
	select {
	case <-h.idle:
	case <-time.After(wait):
		h.t.Fatal("the elector did not come back to its wait")
	}
}

// step advances the fake time by d and waits for the elector to handle the wake-up.
func (h *harness) step(d time.Duration) {
	h.t.Helper()
	h.time.Advance(d)
	h.waitIdle()
}

func (h *harness) lead() context.Context {
	h.t.Helper()
	select {
	case ctx := <-h.leads:
		return ctx
	case <-time.After(wait):
		h.t.Fatal("onLead was not called")
		return nil
	}
}

func (h *harness) noLead() {
	h.t.Helper()
	select {
	case <-h.leads:
		h.t.Fatal("onLead was called again")
	default:
	}
}

func cancelled(ctx context.Context) bool { return ctx.Err() != nil }

func TestTryFirstLeadsWhenFree(t *testing.T) {
	h := newHarness(t, answer{held: true})
	if !h.e.TryFirst(context.Background()) {
		t.Fatal("TryFirst = false on a free lease")
	}
	if !h.e.IsLeader() {
		t.Fatal("IsLeader = false after the lease was taken")
	}
	if h.metrics.last() != "leader=1" {
		t.Fatalf("metrics %v", h.metrics.held)
	}
}

func TestTryFirstFollowsWhenHeldElsewhere(t *testing.T) {
	h := newHarness(t, answer{held: false})
	if h.e.TryFirst(context.Background()) || h.e.IsLeader() {
		t.Fatal("led while another replica holds the lease")
	}
	if h.metrics.last() != "leader=0" {
		t.Fatalf("metrics %v", h.metrics.held)
	}
}

func TestTryFirstFollowsWhenTheDatabaseFails(t *testing.T) {
	h := newHarness(t, answer{err: errors.New("connection refused")})
	if h.e.TryFirst(context.Background()) || h.e.IsLeader() {
		t.Fatal("led without a lease")
	}
	if !strings.Contains(h.log.String(), "leader: lease renewal failed") {
		t.Fatalf("no warning in %q", h.log.String())
	}
}

func TestOnLeadRunsWhileLeading(t *testing.T) {
	h := newHarness(t, answer{held: true}, answer{held: true}, answer{held: false})
	h.run()
	ctx := h.lead()
	if !h.e.IsLeader() || cancelled(ctx) {
		t.Fatal("not leading after the first acquire")
	}
	h.step(RenewEvery) // renewed
	if !h.e.IsLeader() || cancelled(ctx) {
		t.Fatal("lost the lead after a successful renewal")
	}
	h.noLead()
	h.step(RenewEvery) // another replica holds it now
	if h.e.IsLeader() {
		t.Fatal("IsLeader after the lease went to another replica")
	}
	if !cancelled(ctx) {
		t.Fatal("onLead's context still live after the lease was lost")
	}
	h.noLead()
	if h.metrics.last() != "leader=0" {
		t.Fatalf("metrics %v", h.metrics.held)
	}
	if got := h.store.acquired(); got != 3 {
		t.Fatalf("acquires = %d, want 3", got)
	}
}

func TestRunAfterTryFirstWaitsForTheNextRenewal(t *testing.T) {
	h := newHarness(t, answer{held: true})
	h.e.TryFirst(context.Background())
	h.run()
	h.lead()
	if got := h.store.acquired(); got != 1 {
		t.Fatalf("acquires = %d, want 1 (Run must not repeat TryFirst's attempt at once)", got)
	}
	h.time.Advance(RenewEvery - time.Second) // nothing due: the elector sleeps on
	if got := h.store.acquired(); got != 1 {
		t.Fatalf("acquires = %d before the renewal is due", got)
	}
	h.step(time.Second)
	if got := h.store.acquired(); got != 2 {
		t.Fatalf("acquires = %d once the renewal is due", got)
	}
}

func TestALeaderThatCannotRenewStepsDownBeforeTheLeaseExpires(t *testing.T) {
	down := errors.New("connection refused")
	h := newHarness(t, answer{held: true}, answer{err: down})
	h.run()
	ctx := h.lead()
	h.step(RenewEvery) // t=5: renewal fails, still trusted
	if !h.e.IsLeader() || cancelled(ctx) {
		t.Fatal("stepped down 5 s after the last successful renewal")
	}
	h.time.Advance(TrustFor - RenewEvery - time.Millisecond) // t=9.999, nothing due
	if !h.e.IsLeader() || cancelled(ctx) {
		t.Fatal("stepped down before TrustFor")
	}
	h.step(time.Millisecond) // t=10: TrustFor after the last success, 5 s before the lease ends
	if h.e.IsLeader() {
		t.Fatal("IsLeader TrustFor after the last successful renewal")
	}
	if !cancelled(ctx) {
		t.Fatal("onLead's context live TrustFor after the last successful renewal")
	}
	if TrustFor >= TTL {
		t.Fatal("TrustFor must end before the lease does")
	}
	if n := strings.Count(h.log.String(), "leader: lease renewal failed"); n != 1 {
		t.Fatalf("renewal failure logged %d times, want once per streak:\n%s", n, h.log.String())
	}
	if !strings.Contains(h.log.String(), "leader: lease lost") {
		t.Fatalf("no loss record in %q", h.log.String())
	}
}

// A renewal that stays unanswered must not keep a replica leading past TrustFor: the elector
// wakes at the deadline even when its renewals are due later.
func TestTheTrustDeadlineWakesTheElector(t *testing.T) {
	h := newHarness(t, answer{held: true}, answer{err: errors.New("timeout")})
	h.e.renew = 8 * time.Second
	h.run()
	ctx := h.lead()
	h.step(8 * time.Second) // t=8: renewal fails
	h.step(2 * time.Second) // t=10: no renewal due, the trust deadline is
	if h.e.IsLeader() || !cancelled(ctx) {
		t.Fatal("still leading at the trust deadline")
	}
	if got := h.store.acquired(); got != 2 {
		t.Fatalf("acquires = %d, want 2", got)
	}
}

func TestRegainingLeadershipRunsOnLeadAgain(t *testing.T) {
	h := newHarness(t, answer{held: true}, answer{held: false}, answer{held: true})
	h.run()
	first := h.lead()
	h.step(RenewEvery)
	if !cancelled(first) {
		t.Fatal("first onLead not cancelled on loss")
	}
	h.step(RenewEvery)
	second := h.lead()
	if cancelled(second) || !h.e.IsLeader() {
		t.Fatal("not leading after regaining the lease")
	}
	if !strings.Contains(h.log.String(), "leader: lease acquired") {
		t.Fatalf("no acquire record in %q", h.log.String())
	}
}

func TestRunReturnsOnceOnLeadHasReturned(t *testing.T) {
	h := newHarness(t, answer{held: true})
	release := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.e.Run(ctx, func(ctx context.Context) {
			<-ctx.Done()
			<-release // onLead takes its time to wind down
		})
	}()
	h.waitIdle()
	cancel()
	select {
	case <-done:
		t.Fatal("Run returned while onLead was still running")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("Run did not return once onLead had")
	}
}

// Each renewal's context ends no later than the leader's trust: a renewal that hangs cannot keep
// onLead running past TrustFor. A follower's attempt is bounded by Renew.
func TestARenewalIsBoundedByTheTrustLeft(t *testing.T) {
	h := newHarness(t, answer{held: true}, answer{err: errors.New("timeout")})
	h.e.renew = 8 * time.Second
	h.run()
	h.lead()
	h.step(8 * time.Second) // t=8: 2 s of trust left
	if got := h.store.acquired(); got != 2 {
		t.Fatalf("acquires = %d, want 2", got)
	}
	if first := h.store.deadline(0); first <= 0 || first > 8*time.Second {
		t.Fatalf("the follower's first attempt had %v, want at most Renew (8 s)", first)
	}
	if renewal := h.store.deadline(1); renewal <= 0 || renewal > 2*time.Second {
		t.Fatalf("the renewal at t=8 had %v, want at most the 2 s of trust left", renewal)
	}
}

// The trust runs from the moment a renewal was sent, not from its answer: a renewal answered
// 3 s later still ends the lead 10 s after it began.
func TestTheTrustRunsFromTheStartOfTheRenewal(t *testing.T) {
	h := newHarness(t, answer{held: true}, answer{err: errors.New("connection refused")})
	h.store.during = func() {
		if h.store.acquires == 1 {
			h.time.Advance(3 * time.Second) // the first answer takes 3 s
		}
	}
	h.run() // t=3 now; the lease was taken by a renewal sent at t=0
	ctx := h.lead()
	h.step(2 * time.Second) // t=5: renewal fails
	if !h.e.IsLeader() {
		t.Fatal("stepped down 5 s after the renewal began")
	}
	h.step(5 * time.Second) // t=10: 10 s after the renewal began, 7 s after it answered
	if h.e.IsLeader() || !cancelled(ctx) {
		t.Fatal("still leading TrustFor after the successful renewal began")
	}
}

func TestReleaseOnStop(t *testing.T) {
	h := newHarness(t, answer{held: true})
	h.e.TryFirst(context.Background())
	h.e.Release(context.Background())
	if len(h.store.released) != 1 || h.store.released[0] != "leader/me" {
		t.Fatalf("released %v", h.store.released)
	}
	if h.e.IsLeader() {
		t.Fatal("IsLeader after Release")
	}
	if h.metrics.last() != "leader=0" {
		t.Fatalf("metrics %v", h.metrics.held)
	}
	// A voluntary release is said as such, not as a lost lead.
	if log := h.log.String(); !strings.Contains(log, "leader: lease released") || strings.Contains(log, "leader: lease lost") {
		t.Fatalf("log %q", log)
	}
}

// A follower that shuts down releases nothing it held: no record of a release or a loss.
func TestAFollowersReleaseSaysNothing(t *testing.T) {
	h := newHarness(t, answer{held: false})
	h.e.TryFirst(context.Background())
	h.e.Release(context.Background())
	if log := h.log.String(); strings.Contains(log, "leader: lease released") || strings.Contains(log, "leader: lease lost") {
		t.Fatalf("log %q", log)
	}
}

func TestNewHolderIsRandomHex(t *testing.T) {
	a, b := NewHolder(), NewHolder()
	if len(a) != 32 || strings.Trim(a, "0123456789abcdef") != "" {
		t.Fatalf("holder %q", a)
	}
	if a == b {
		t.Fatal("two holders are equal")
	}
}

func TestNewAppliesTheDefaults(t *testing.T) {
	e := New(&fakeStore{}, "me", Options{Name: "leader"})
	if e.ttl != TTL || e.renew != RenewEvery || e.trust != TrustFor || e.clock == nil || e.logger == nil || e.metrics == nil {
		t.Fatalf("defaults not applied: %+v", e)
	}
}

func TestNewRefusesAnUnsafeConfiguration(t *testing.T) {
	for name, o := range map[string]Options{
		"no name":              {},
		"trust past the lease": {Name: "x", TTL: 10 * time.Second, Trust: 10 * time.Second},
		"renew past the trust": {Name: "x", Renew: 10 * time.Second, Trust: 10 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("New accepted it")
				}
			}()
			New(&fakeStore{}, "me", o)
		})
	}
}

func TestAFailedReleaseIsLogged(t *testing.T) {
	h := newHarness(t, answer{held: true})
	h.store.releaseErr = errors.New("connection refused")
	h.e.TryFirst(context.Background())
	h.e.Release(context.Background())
	if !strings.Contains(h.log.String(), "leader: lease release failed") || h.e.IsLeader() {
		t.Fatalf("log %q", h.log.String())
	}
}

// The real timers: an elector on short durations leads, renews and keeps leading.
func TestRunOnRealTime(t *testing.T) {
	store := &realStore{}
	e := New(store, "me", Options{Name: "leader", TTL: 300 * time.Millisecond, Renew: 20 * time.Millisecond, Trust: 200 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	led := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.Run(ctx, func(ctx context.Context) {
			close(led)
			<-ctx.Done()
		})
	}()
	select {
	case <-led:
	case <-time.After(wait):
		t.Fatal("never led")
	}
	deadline := time.Now().Add(wait)
	for store.count() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if store.count() < 3 || !e.IsLeader() {
		t.Fatalf("renewals %d, leader %v", store.count(), e.IsLeader())
	}
	cancel()
	<-done
}

type realStore struct {
	mu sync.Mutex
	n  int
}

func (s *realStore) Acquire(context.Context, string, string, time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return true, nil
}

func (*realStore) Release(context.Context, string, string) error { return nil }

func (s *realStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

func (*recordingMetrics) EcosystemFeedPolled(string)       {}
func (*recordingMetrics) EcosystemFeedSucceeded(time.Time) {}
