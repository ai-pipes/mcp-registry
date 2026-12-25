// Package leader elects one replica of the gateway as the leader through a lease row in
// platform.leases (one row per lease name).
//
// The lease is taken or renewed for TTL by one statement whose times are the database's now(), so
// the replicas' clocks never decide who holds it. The holder renews every RenewEvery and counts
// itself the leader only while its last successful renewal began less than TrustFor ago: a
// replica that cannot reach the database steps down TrustFor after the last renewal that reached
// it, before the lease can pass to another replica (TTL after that renewal). No advisory lock and
// no connection is held between renewals: a session-level lock does not survive a pooler in
// transaction mode, and each renewal takes a pooled connection for one statement.
package leader

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// The lease's timing: taken for TTL, renewed every RenewEvery, trusted for TrustFor after the
// start of the last successful renewal. RenewEvery < TrustFor < TTL: a renewal that fails still
// leaves time for the next one, and the leader steps down TTL - TrustFor before another replica
// can take the lease.
const (
	TTL        = 15 * time.Second
	RenewEvery = 5 * time.Second
	TrustFor   = 10 * time.Second
)

// releaseBound bounds Release's statement: it runs at shutdown, where an unreachable database must
// not hold the stop up (the lease then ends by itself after TTL).
const releaseBound = 2 * time.Second

// Store takes or renews the lease name for holder for ttl, and gives it up; every time is the
// database's now().
type Store interface {
	// Acquire takes the lease when it is free or expired, or renews it when holder holds it, and
	// reports whether holder holds it now. It must return (with an error) once ctx ends: the
	// elector bounds each attempt by what is left of its trust, and an attempt that outlived that
	// bound would keep a stepped-down replica waiting while another one takes the lease.
	Acquire(ctx context.Context, name, holder string, ttl time.Duration) (held bool, err error)
	// Release ends the lease at once when holder holds it, and does nothing otherwise. It must
	// return once ctx ends.
	Release(ctx context.Context, name, holder string) error
}

// Options configure an Elector. Name is required; zero durations take TTL, RenewEvery and
// TrustFor; a nil Clock is the system clock, a nil Logger slog.Default(), nil Metrics count
// nothing.
type Options struct {
	Name              string
	TTL, Renew, Trust time.Duration
	Clock             kernel.Clock
	Logger            *slog.Logger
	Metrics           kernel.Metrics
}

// NewHolder returns a fresh holder identity: 16 random bytes in hex. One per process.
func NewHolder() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never fails (it panics instead)
	return hex.EncodeToString(b)
}

type newTimerFunc func(d time.Duration) (<-chan time.Time, func())

func realTimer(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// Elector holds the lease Name for one process. TryFirst, Run, IsLeader and Release may be called
// from different goroutines.
type Elector struct {
	store   Store
	holder  string
	name    string
	ttl     time.Duration
	renew   time.Duration
	trust   time.Duration
	clock   kernel.Clock
	logger  *slog.Logger
	metrics kernel.Metrics

	newTimer newTimerFunc
	idle     func() // test hook: called each time Run is about to wait

	mu          sync.Mutex
	lastOK      time.Time // start of the last successful renewal; zero when not held
	lastAttempt time.Time // start of the last attempt; zero before the first
	failing     bool      // the last attempt failed (one warning per streak)
	reported    *bool     // the last state reported to the metrics and the log
}

// New returns an Elector for holder over store. It panics on a configuration that could let two
// replicas lead at once (no name, Trust not below TTL, Renew not below Trust): a programming error.
func New(store Store, holder string, opts Options) *Elector {
	e := &Elector{
		store: store, holder: holder, name: opts.Name,
		ttl: orDefault(opts.TTL, TTL), renew: orDefault(opts.Renew, RenewEvery), trust: orDefault(opts.Trust, TrustFor),
		clock: opts.Clock, logger: opts.Logger, metrics: kernel.MetricsOr(opts.Metrics),
		newTimer: realTimer,
	}
	if e.clock == nil {
		e.clock = kernel.SystemClock{}
	}
	if e.logger == nil {
		e.logger = slog.Default()
	}
	switch {
	case e.name == "":
		panic("leader: a lease needs a name")
	case e.trust >= e.ttl:
		panic("leader: Trust must be shorter than TTL")
	case e.renew >= e.trust:
		panic("leader: Renew must be shorter than Trust")
	}
	return e
}

func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

// TryFirst makes one attempt to take the lease, synchronously, and reports whether this process
// leads now. Run then renews from there.
func (e *Elector) TryFirst(ctx context.Context) bool {
	e.attempt(ctx)
	leading, why := e.state()
	e.report(ctx, leading, why)
	return leading
}

// IsLeader reports whether this process leads: the last successful renewal began less than Trust
// ago (and the lease was not lost or released since).
func (e *Elector) IsLeader() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.leadingLocked(e.clock.Now())
}

// state is IsLeader with the reason a lead is not held: held_elsewhere (the last answer said
// another replica holds it, or none came yet) or not_renewed (no renewal succeeded for Trust).
func (e *Elector) state() (bool, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.leadingLocked(e.clock.Now()) {
		return true, ""
	}
	if e.lastOK.IsZero() {
		return false, "held_elsewhere"
	}
	return false, "not_renewed"
}

func (e *Elector) leadingLocked(now time.Time) bool {
	return !e.lastOK.IsZero() && now.Sub(e.lastOK) < e.trust
}

// Run renews the lease every Renew (at once when no attempt was made yet) until ctx ends. While
// this process leads, onLead runs in its own goroutine with a context that is cancelled when the
// lead is lost; a lead gained again runs onLead again, after the previous run returned. Run
// returns once ctx has ended and onLead has returned. It does not release the lease: Release does.
func (e *Elector) Run(ctx context.Context, onLead func(ctx context.Context)) {
	var lead *leadRun
	stopLead := func() {
		if lead != nil {
			lead.stop()
			lead = nil
		}
	}
	defer stopLead()
	follow := func() {
		leading, why := e.state()
		e.report(ctx, leading, why)
		switch {
		case leading && lead == nil:
			lead = startLead(ctx, onLead)
		case !leading && lead != nil:
			stopLead()
		}
	}
	for {
		if ctx.Err() != nil {
			return
		}
		follow()
		if e.renewalDue() {
			e.attempt(ctx)
			follow()
		}
		ch, stopTimer := e.newTimer(e.nextWake())
		if e.idle != nil {
			e.idle()
		}
		select {
		case <-ch:
		case <-ctx.Done():
			stopTimer()
			return
		}
	}
}

// leadRun is one run of onLead: stop cancels its context and waits for it to return.
type leadRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func startLead(parent context.Context, onLead func(ctx context.Context)) *leadRun {
	ctx, cancel := context.WithCancel(parent)
	r := &leadRun{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		onLead(ctx)
	}()
	return r
}

func (r *leadRun) stop() {
	r.cancel()
	<-r.done
}

// renewalDue reports whether Renew has passed since the last attempt began (or none was made).
func (e *Elector) renewalDue() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastAttempt.IsZero() || !e.clock.Now().Before(e.lastAttempt.Add(e.renew))
}

// nextWake is the time until the next renewal or, when leading, the end of the trust if that
// comes first.
func (e *Elector) nextWake() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now()
	wake := e.lastAttempt.Add(e.renew)
	if e.leadingLocked(now) {
		if until := e.lastOK.Add(e.trust); until.Before(wake) {
			wake = until
		}
	}
	return max(wake.Sub(now), 0)
}

// attempt takes or renews the lease once. The statement is bounded by Renew and, while leading,
// by what is left of the trust: a renewal that answers after that would not extend it.
func (e *Elector) attempt(ctx context.Context) {
	e.mu.Lock()
	start := e.clock.Now()
	e.lastAttempt = start
	bound := e.renew
	if e.leadingLocked(start) {
		bound = min(bound, e.lastOK.Add(e.trust).Sub(start))
	}
	e.mu.Unlock()

	actx, cancel := context.WithTimeout(ctx, bound)
	held, err := e.store.Acquire(actx, e.name, e.holder, e.ttl)
	cancel()

	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case err != nil:
		if !e.failing && ctx.Err() == nil {
			e.logger.WarnContext(ctx, "leader: lease renewal failed", "lease", e.name, logging.ErrAttr(err))
		}
		e.failing = true
	case held:
		e.failing = false
		e.lastOK = start
	default:
		e.failing = false
		e.lastOK = time.Time{}
	}
}

// report records a change of the lead in the log and the metrics (the first call always reports).
func (e *Elector) report(ctx context.Context, leading bool, why string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.reported != nil && *e.reported == leading {
		return
	}
	first := e.reported == nil
	e.reported = &leading
	e.metrics.LeaseHeld(e.name, leading)
	switch {
	case leading:
		e.logger.InfoContext(ctx, "leader: lease acquired", "lease", e.name)
	case !first:
		e.logger.InfoContext(ctx, "leader: lease lost", "lease", e.name, "reason", why)
	}
}

// Release gives the lease up (so another replica can take it at once) and stops counting this
// process as the leader; when it was leading, it logs `leader: lease released` (not a lost lead).
// Call it after Run has returned. A failure is logged: the lease then
// ends by itself after TTL.
func (e *Elector) Release(ctx context.Context) {
	e.mu.Lock()
	e.lastOK = time.Time{}
	wasLeading := e.reported != nil && *e.reported
	if e.reported == nil || wasLeading {
		e.reported = new(bool)
		e.metrics.LeaseHeld(e.name, false)
	}
	if wasLeading {
		// Given up on purpose, not lost: said apart from a lost lead.
		e.logger.InfoContext(ctx, "leader: lease released", "lease", e.name)
	}
	e.mu.Unlock()
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseBound)
	defer cancel()
	if err := e.store.Release(rctx, e.name, e.holder); err != nil {
		e.logger.WarnContext(ctx, "leader: lease release failed", "lease", e.name, logging.ErrAttr(err))
	}
}
