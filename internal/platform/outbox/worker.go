package outbox

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	batchSize       = 20
	defaultInterval = time.Second
	// defaultOutcomeTimeout bounds each write that records a delivery's outcome; it starts after
	// the handler returned and survives the worker's own cancellation, otherwise a delivered
	// event would be delivered again. It bounds a claim too.
	defaultOutcomeTimeout = 10 * time.Second
)

// Handler handles one event. It must be idempotent: delivery is at least once.
type Handler func(ctx context.Context, payload map[string]any) error

// Sweep is a periodic job run from the worker loop at most once per Every (first on the first
// pass), after the pass's deliveries. Used to repair what exhausted events left behind.
type Sweep struct {
	Every time.Duration
	Run   func(ctx context.Context) error
}

// WorkerOptions configures StartWorker. Interval <= 0 means one second.
type WorkerOptions struct {
	Pool *pgxpool.Pool
	// Handlers by event type. An event of a type that is not in the table is logged and marked
	// processed, exactly as the TypeScript worker does (there every handler is always registered, so
	// it only happens for a stale type). A caller that has no handlers yet must not start a worker
	// against a database that holds pending events: they would be consumed (see app.startOutbox).
	Handlers map[string]Handler
	Interval time.Duration
	Logger   *slog.Logger
	Sweep    *Sweep
	// Leading reports whether this replica leads (internal/platform/leader): the Sweep runs only
	// while it does, deliveries always. Nil means always leading.
	Leading func() bool
	// Concurrency is the most events of one batch delivered at once; below 1 means 1 (one after
	// another, as before). Events of one Key are always delivered one after another in id order.
	Concurrency int
	// Key names the aggregate an event belongs to (for example a server or an artifact): events of
	// different keys may be delivered at once, events of one key never are. Events whose key is ""
	// share one key. Nil gives every event the same key, so a batch is delivered in id order.
	Key func(typ string, payload map[string]any) string
	// Tracer opens a span per delivery and per sweep; nil: none.
	Tracer kernel.Tracer
}

// clock holds the time seams of the worker; tests replace them. A zero outcomeTimeout means
// defaultOutcomeTimeout.
type clock struct {
	now            func() time.Time
	newTimer       func(d time.Duration) (<-chan time.Time, func())
	outcomeTimeout time.Duration
}

func realClock() clock {
	return clock{
		now: time.Now,
		newTimer: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		},
	}
}

// handlerPanic is the error a panicking handler turns into. The panic value is dropped (it can
// quote values); frames name the call stack as "function file:line".
type handlerPanic struct{ frames []string }

func (handlerPanic) Error() string { return "handler panicked" }

// StartWorker polls the outbox every Interval (first pass at once; a pass that claimed a full batch
// is followed by the next at once) and delivers events to handlers, in id order within each Key and
// up to Concurrency keys at once (one at a time, in id order, by default). A failing handler leaves the row for retry with backoff
// (the last attempt logs an error); an event without a handler is marked processed. stop cancels
// the context handed to handlers, waits for the delivery in flight and returns; nothing is
// delivered after it returns nil. If ctx ends first stop returns ctx.Err(). Safe to call twice.
func StartWorker(o WorkerOptions) (stop func(ctx context.Context) error) {
	return startWorker(o, realClock())
}

func startWorker(o WorkerOptions, clk clock) func(ctx context.Context) error {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	o.Tracer = kernel.TracerOr(o.Tracer)
	if o.Interval <= 0 {
		o.Interval = defaultInterval
	}
	if clk.outcomeTimeout <= 0 {
		clk.outcomeTimeout = defaultOutcomeTimeout
	}
	w := &worker{o: o, clk: clk}
	// Handlers and sweeps act on their own: what they audit has Via system.
	ctx, cancel := context.WithCancel(kernel.WithAuditVia(context.Background(), kernel.AuditViaSystem))
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.loop(ctx)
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

type worker struct {
	o         WorkerOptions
	clk       clock
	lastSweep time.Time
	swept     bool
}

func (w *worker) loop(ctx context.Context) {
	for {
		full := w.tick(ctx)
		w.maybeSweep(ctx)
		if full && ctx.Err() == nil {
			continue // a backlog: claim the next batch without waiting
		}
		ch, stopTimer := w.clk.newTimer(w.o.Interval)
		select {
		case <-ch:
		case <-ctx.Done():
			stopTimer()
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// tick claims one batch and delivers it; it reports whether the batch was full (more may wait).
func (w *worker) tick(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	// Bounded, or one database server that stops answering would end the deliveries of this process.
	cctx, cancel := context.WithTimeout(ctx, w.clk.outcomeTimeout)
	rows, err := claim(cctx, w.o.Pool, batchSize)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			w.o.Logger.ErrorContext(ctx, "outbox: tick failed", logging.ErrAttr(err))
		}
		return false
	}
	// Events of one aggregate (Key) are applied in order, one after another; different aggregates
	// may run at once, up to Concurrency.
	eachGroup(ctx, partition(rows, w.o.Key), w.o.Concurrency, func(ctx context.Context, group []row) {
		for i, r := range group {
			if ctx.Err() != nil {
				w.release(ctx, group[i:]...)
				return
			}
			w.deliver(ctx, r)
		}
	})
	return len(rows) == batchSize
}

// partition splits rows (in id order) into groups of one key each, every group in id order and
// the groups ordered by their first row. Rows whose key is "" share a group; a nil key puts every
// row in one group.
func partition(rows []row, key func(typ string, payload map[string]any) string) [][]row {
	if len(rows) == 0 {
		return nil
	}
	if key == nil {
		return [][]row{rows}
	}
	var groups [][]row
	index := map[string]int{}
	for _, r := range rows {
		k := key(r.typ, r.payload)
		i, ok := index[k]
		if !ok {
			i = len(groups)
			index[k] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], r)
	}
	return groups
}

// eachGroup runs fn for every group, at most n at once (below 1 means 1), the groups started in
// their order, and returns when every fn returned. fn is called for every group even after ctx
// ended, so it can give back the rows it will not deliver.
func eachGroup(ctx context.Context, groups [][]row, n int, fn func(ctx context.Context, group []row)) {
	n = max(n, 1)
	if n == 1 || len(groups) <= 1 {
		for _, g := range groups {
			fn(ctx, g)
		}
		return
	}
	next := make(chan []row)
	var wg sync.WaitGroup
	for range min(n, len(groups)) {
		wg.Go(func() {
			for g := range next {
				fn(ctx, g)
			}
		})
	}
	for _, g := range groups {
		next <- g
	}
	close(next)
	wg.Wait()
}

// release gives back rows this worker claimed but did not deliver; see release in outbox.go.
func (w *worker) release(ctx context.Context, rows ...row) {
	octx, cancel := w.outcomeCtx(ctx)
	defer cancel()
	if err := release(octx, w.o.Pool, rows); err != nil {
		w.o.Logger.ErrorContext(ctx, "outbox: tick failed", logging.ErrAttr(err))
	}
}

// outcomeCtx is the context of one outcome write. Call it after the handler returned, so the
// deadline does not run while the handler works.
func (w *worker) outcomeCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), w.clk.outcomeTimeout)
}

func (w *worker) markProcessed(ctx context.Context, span kernel.Span, id int64) {
	octx, cancel := w.outcomeCtx(ctx)
	defer cancel()
	err := markProcessed(octx, w.o.Pool, id)
	if err != nil {
		span.Fail(kernel.ErrorLabel(err)) // the event will be delivered again
	}
	w.bookkeep(ctx, err)
}

func (w *worker) markFailed(ctx context.Context, id int64, err error) {
	octx, cancel := w.outcomeCtx(ctx)
	defer cancel()
	w.bookkeep(ctx, markFailed(octx, w.o.Pool, id, err))
}

// typeOther stands in a span for an event type nobody handles.
const typeOther = "_OTHER"

// failurePanic is the error.type of a delivery or a sweep that panicked.
const failurePanic = "panic"

// deliver is one attempt, its outcome's write included, in a span of its own that continues the
// trace of the change. An attempt the stop interrupted did not fail.
func (w *worker) deliver(ctx context.Context, r row) {
	id := strconv.FormatInt(r.id, 10)
	h, ok := w.o.Handlers[r.typ]
	typ := r.typ
	if !ok {
		typ = typeOther
	}
	ctx, span := w.o.Tracer.StartRoot(ctx, "outbox.deliver "+typ, kernel.SpanConsumer, r.trace,
		kernel.AttrString("mcp_registry.event.type", typ), kernel.AttrInt("mcp_registry.outbox.id", r.id), kernel.AttrInt("mcp_registry.attempt", int64(r.attempts)))
	defer span.End()
	if !ok {
		w.o.Logger.WarnContext(ctx, "outbox: no handler, skipping", "outboxId", id, "type", r.typ)
		w.markProcessed(ctx, span, r.id)
		return
	}
	err := w.call(ctx, h, r)
	if err == nil {
		w.markProcessed(ctx, span, r.id)
		return
	}
	// A panic is logged whether or not the worker is being stopped: it is a defect either way.
	// Neither the log nor the row's last_error gets the message: it can quote values.
	var hp handlerPanic
	panicked := errors.As(err, &hp)
	if panicked {
		span.Fail(failurePanic)
		w.o.Logger.ErrorContext(ctx, "outbox: handler panicked", "outboxId", id, "type", r.typ, "stack", hp.frames)
	}
	if ctx.Err() != nil {
		// The worker was stopped while the handler ran: not a failed attempt.
		w.release(ctx, r)
		return
	}
	if !panicked {
		span.Fail(kernel.ErrorLabel(err))
	}
	attrs := []any{"outboxId", id, "type", r.typ, "attempts", r.attempts, logging.ErrAttr(err)}
	if r.attempts >= MaxAttempts {
		w.o.Logger.ErrorContext(ctx, "outbox: handler failed, giving up", attrs...)
	} else {
		w.o.Logger.WarnContext(ctx, "outbox: handler failed, will retry", attrs...)
	}
	w.markFailed(ctx, r.id, err)
}

func (w *worker) bookkeep(ctx context.Context, err error) {
	if err != nil {
		w.o.Logger.ErrorContext(ctx, "outbox: tick failed", logging.ErrAttr(err))
	}
}

func (w *worker) call(ctx context.Context, h Handler, r row) (err error) {
	defer func() {
		if recover() != nil {
			err = handlerPanic{frames: logging.PanicFrames()}
		}
	}()
	return h(ctx, r.payload)
}

func (w *worker) maybeSweep(ctx context.Context) {
	s := w.o.Sweep
	if s == nil || s.Run == nil || ctx.Err() != nil {
		return
	}
	if w.o.Leading != nil && !w.o.Leading() {
		// Only the leader sweeps. Nothing is recorded, so a replica that comes to lead sweeps on
		// its next pass.
		return
	}
	now := w.clk.now()
	if w.swept && now.Sub(w.lastSweep) < s.Every {
		return
	}
	w.swept, w.lastSweep = true, now
	ctx, span := w.o.Tracer.StartRoot(ctx, "outbox.sweep", kernel.SpanInternal, kernel.TraceContext{})
	defer span.End()
	if err := w.runSweep(ctx, s); err != nil && !errors.Is(err, context.Canceled) {
		span.Fail(kernel.ErrorLabel(err))
		var hp handlerPanic
		if errors.As(err, &hp) {
			span.Fail(failurePanic)
			w.o.Logger.ErrorContext(ctx, "outbox: sweep panicked", "stack", hp.frames)
		}
		w.o.Logger.WarnContext(ctx, "outbox: sweep failed", logging.ErrAttr(err))
	}
}

func (w *worker) runSweep(ctx context.Context, s *Sweep) (err error) {
	defer func() {
		if recover() != nil {
			err = handlerPanic{frames: logging.PanicFrames()}
		}
	}()
	return s.Run(ctx)
}

// ComposeSweeps merges the sweeps of several modules into the one the worker takes. Each member
// keeps its own Every (the first run is on the first pass); the composite wakes at the shortest
// period and runs the members that are due, one after another, so two sweeps never overlap each
// other or a delivery. A member that returns an error or panics does not stop the others; their
// errors are joined (a panic stays recognisable for the worker's log). Members without Run are
// ignored; no members give nil; one member is returned as it is.
func ComposeSweeps(sweeps ...Sweep) *Sweep { return composeSweeps(time.Now, sweeps) }

func composeSweeps(now func() time.Time, sweeps []Sweep) *Sweep {
	members := make([]Sweep, 0, len(sweeps))
	for _, s := range sweeps {
		if s.Run != nil {
			members = append(members, s)
		}
	}
	if len(members) == 0 {
		return nil
	}
	if len(members) == 1 {
		return &members[0] // the worker gates it already; a second gate on another now() could skip a run
	}
	every := members[0].Every
	for _, s := range members[1:] {
		every = min(every, s.Every)
	}
	last := make([]time.Time, len(members))
	ran := make([]bool, len(members))
	return &Sweep{Every: every, Run: func(ctx context.Context) error {
		var errs []error
		t := now() // once: a slow member does not count against the periods of the ones after it
		for i, s := range members {
			if ran[i] && t.Sub(last[i]) < s.Every {
				continue
			}
			ran[i], last[i] = true, t
			if err := runMember(ctx, s); err != nil {
				errs = append(errs, err)
			}
		}
		switch len(errs) {
		case 0:
			return nil
		case 1:
			return errs[0] // its own label, not a wrapper's
		}
		return newSweepFailures(errs)
	}}
}

// sweepFailures is the error of a composed run in which several members failed. Its message and
// its code list the members' labels (type names, never messages), since the label is what the
// log and the operator see. The members stay reachable through errors.As.
type sweepFailures struct {
	errs   []error
	labels []string
}

func newSweepFailures(errs []error) sweepFailures {
	f := sweepFailures{errs: errs}
	for _, e := range errs {
		f.labels = append(f.labels, kernel.ErrorLabel(e))
	}
	return f
}

func (f sweepFailures) Error() string { return "sweeps failed: " + strings.Join(f.labels, "; ") }

func (f sweepFailures) Unwrap() []error { return f.errs }

// Code is the labels joined and cut to the 32 characters a label code may have (kernel.ErrorLabel
// appends it to the type name).
func (f sweepFailures) Code() string {
	short := make([]string, len(f.labels))
	for i, l := range f.labels {
		typ, _, _ := strings.Cut(l, ": ")
		short[i] = typ[strings.LastIndex(typ, ".")+1:] // without the package, to fit the limit
	}
	code := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, strings.Join(short, "_"))
	return code[:min(len(code), 32)]
}

func runMember(ctx context.Context, s Sweep) (err error) {
	defer func() {
		if recover() != nil {
			err = handlerPanic{frames: logging.PanicFrames()}
		}
	}()
	return s.Run(ctx)
}
