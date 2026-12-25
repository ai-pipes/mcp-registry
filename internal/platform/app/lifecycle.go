package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/crypto"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/leader"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/metrics"
	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Operator-facing texts, copied from the reference v1.0.1:apps/server/src/platform/main.ts and v1.0.1:apps/server/src/platform/bootstrap.ts.
const (
	msgKeyOldSet        = "SECRETS_KEY_OLD is set: key rotation in progress. Run `mcp-registry rotate-secrets-key`, then remove SECRETS_KEY_OLD and restart"
	msgKeyCreated       = "secrets key check created: SECRETS_KEY is now verified at every start"
	msgKeyNeedsRotation = "the secrets key check still opens with SECRETS_KEY_OLD only: run rotate-secrets-key"
	msgKeyMismatch      = `SECRETS_KEY does not match the data in this database; restore the original key (stored secrets cannot be read with this one). See "Recovering from a key mismatch" in the README.`
)

// msgNoOutboxWorker is new in the Go server (the TypeScript one always runs its worker).
const msgNoOutboxWorker = "outbox worker not started: no handler is registered"

// editionOf is the edition the `starting` record names: the binary's, the core when it names none.
func editionOf(o Options) string {
	if o.Edition == "" {
		return migrate.CoreSet
	}
	return o.Edition
}

func newStdoutLogger(level string) *slog.Logger { return logging.New(level, os.Stdout) }

// Run starts the server and blocks until it has stopped. ctx is cancelled to stop it (the entry
// point cancels it with an app.Signal cause on SIGTERM or SIGINT). The result is the process exit
// code: 0 after a clean stop, 1 when the start failed or the shutdown did not finish in time.
//
// A cancelled ctx interrupts the connection to the database and the wait for the migration lock
// (another server is migrating); once migrations are being applied and during the key check it
// does not (a migration is never cut off half way), and a signal that arrives meanwhile stops the
// start before the port is opened. A start stopped this way logs `shutting down` and `stopped`
// and returns 0.
func Run(ctx context.Context, o Options) int {
	logger := loggerOf(o)
	cfg := o.Config

	// First record of every start: a failed start shows which version failed.
	// instance is this process's holder of the leader lease.
	holder := leader.NewHolder()
	logger.InfoContext(ctx, "starting", "version", o.Version, "edition", editionOf(o), "instance", holder)
	if cfg.SecretsKeyOld.IsSet() {
		logger.WarnContext(ctx, msgKeyOldSet)
	}

	// Without an endpoint there is no provider, and pgx gets no tracer at all. The provider is
	// shut down by the last closer: before the modules are assembled nothing opens a span.
	dbOptions := db.Options{
		MaxConns:         cfg.DBPoolMax,
		StatementTimeout: time.Duration(cfg.DBStatementTimeoutMS) * time.Millisecond,
	}
	tracer := kernel.NoTracer
	var provider *tracing.Provider
	if cfg.Tracing.Endpoint != "" {
		var err error
		provider, err = tracing.New(tracingOptions(cfg.Tracing, o.Version, holder, logger))
		if err != nil {
			// The text is fixed and never quotes the endpoint.
			logging.Fatal(logger, err.Error())
			return 1
		}
		tracer = provider.Tracer()
		dbOptions.Tracer = tracing.PgxTracer(tracer)
		// The provider keeps the logger as it was: its own warnings belong to no span.
		logger = slog.New(logging.WithTrace(logger.Handler()))
		logger.InfoContext(ctx, "tracing enabled", "endpointHost", endpointHost(cfg.Tracing.Endpoint), "sampler", cfg.Tracing.Sampler)
	}

	openCtx, cancelOpen := context.WithTimeout(ctx, connectTimeout)
	pool, err := db.Open(openCtx, cfg.DatabaseURL.Reveal(), databasePassword(cfg), dbOptions)
	cancelOpen()
	if err != nil {
		if ctx.Err() != nil {
			return stopBeforeServing(ctx, logger, nil, nil, nil)
		}
		// db.Open's text is fixed and never quotes the address or a password.
		logging.Fatal(logger, err.Error())
		return 1
	}
	switch prepare(ctx, o, logger, pool) {
	case startRefused:
		pool.Close()
		return 1
	case startCancelled:
		return stopBeforeServing(ctx, logger, pool, nil, nil)
	}

	if ctx.Err() != nil {
		// A signal arrived during the start: do not open the port, stop at once.
		return stopBeforeServing(ctx, logger, pool, nil, nil)
	}

	rt, err := newRuntime(cfg, logger, pool, o.Version)
	if err != nil {
		logging.Fatal(logger, "cannot build the runtime", logging.ErrAttr(err))
		pool.Close()
		return 1
	}
	rt.Tracer = tracer
	// The gateway's calls in flight are cancelled when the shutdown begins (and write their
	// transport_error row before the pool closes).
	callsCtx, cancelCalls := context.WithCancel(context.Background())
	defer cancelCalls()
	rt.CallsContext = callsCtx
	// METRICS_PORT: the modules count into the registry its listener serves; without it they count
	// into kernel.NoMetrics.
	var reg *metrics.Registry
	if cfg.MetricsPort > 0 {
		reg, rt.Metrics = metrics.New(o.Version, pool)
	}
	asm, err := assemble(modulesOf(o.modules, rt, o.Extensions))
	if err != nil {
		// The text names an event type or a command, never data.
		logging.Fatal(logger, err.Error())
		pool.Close()
		return 1
	}
	if provider != nil {
		// The last closer, so that the spans of the calls that ended during the stop are exported.
		// The shutdown's limit may have run out, and Shutdown bounds itself.
		asm.closers = append(asm.closers, func(ctx context.Context) error {
			return provider.Shutdown(context.WithoutCancel(ctx))
		})
	}
	// One replica leads: it runs the scheduled jobs, the outbox sweeps and, on this process's
	// first lead, FirstStart. Every replica serves, delivers the outbox and prepares.
	elector := newElector(o, logger, pool, holder, rt.Metrics)
	firstStart := onceFirstStart(logger, asm.firstStart)
	release := elector.Release
	if o.keepLease {
		release = func(context.Context) {}
	}
	leading := elector.TryFirst(ctx)
	// The election renews from here on, also while FirstStart and BeforeServing run (the model may
	// take minutes to load, longer than the lease's TTL); its jobs (and a later first lead's
	// FirstStart) wait for serving, which is closed once the port is open.
	serving := make(chan struct{})
	stopElection := startElection(elector, logger, tracer, firstStart, asm.jobs, serving)
	if leading {
		// After the key check, before the first request: a module's one-time provisioning. A
		// process that does not lead yet (another replica leads, or a holder that died has not
		// let its lease lapse) runs it at the start of its first lead instead.
		firstStart(ctx)
	}
	if ctx.Err() == nil {
		// Slow preparation (the embedding model) is finished before the first request, so the
		// first search equals the settled one and /healthz never waits for it.
		runHooks(ctx, logger, asm.beforeServing, msgBeforeServingPanicked)
	}
	if ctx.Err() != nil {
		// A signal arrived while FirstStart or a BeforeServing hook ran: do not start the worker
		// or open the port.
		// The election stops and the lease is given up as in a shutdown.
		return stopBeforeServing(ctx, logger, pool, []func(context.Context) error{releasingAfter(release, stopElection)}, asm.closers)
	}
	stopWorker := startOutbox(logger, tracer, pool, asm, cfg.EmbedIndexConcurrency, elector.IsLeader)
	stops := []func(context.Context) error{releasingAfter(release, stopElection, stopWorker)}

	ln := o.listener
	if ln == nil {
		ln, err = net.Listen("tcp", "0.0.0.0:"+strconv.Itoa(cfg.Port))
	}
	if err != nil {
		logging.Fatal(logger, "cannot listen on port "+strconv.Itoa(cfg.Port), logging.ErrAttr(err))
		limit, cancel := context.WithTimeout(context.Background(), shutdownLimitOf(o))
		defer cancel()
		_ = stopAllThenClose(limit, stops, asm.closers)
		pool.Close()
		return 1
	}

	var metricsServed chan error
	if reg != nil {
		mln, err := metricsListenerOf(o, cfg.MetricsPort)
		if err != nil {
			logging.Fatal(logger, "cannot listen on METRICS_PORT "+strconv.Itoa(cfg.MetricsPort), logging.ErrAttr(err))
			_ = ln.Close()
			limit, cancel := context.WithTimeout(context.Background(), shutdownLimitOf(o))
			defer cancel()
			_ = stopAllThenClose(limit, stops, asm.closers)
			pool.Close()
			return 1
		}
		msrv := newMetricsServer(reg, logger)
		metricsServed = make(chan error, 1)
		go func() { metricsServed <- msrv.Serve(mln) }()
		// The metrics listener stops with the main one, in the same shutdown.
		stops = append(stops, msrv.Shutdown)
		logger.InfoContext(ctx, "metrics listening", "port", mln.Addr().(*net.TCPAddr).Port)
	}

	// draining turns /readyz to 503 as the first step of the shutdown.
	var draining drain
	srv := newHTTPServer(handler(cfg, logger, tracer, pool, webRootOf(o), asm.routes, asm.prefixes, &draining, asm.paths()), &draining, logger)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.InfoContext(ctx, "listening", "port", ln.Addr().(*net.TCPAddr).Port, "version", o.Version)
	// The jobs start once the port is open.
	close(serving)

	exit := 0
	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down", "signal", signalName(ctx))
	case err := <-served:
		// Serve returns before Shutdown only when the listener broke.
		logger.ErrorContext(ctx, "server stopped unexpectedly", logging.ErrAttr(err))
		exit = 1
	case err := <-metricsServed:
		// Nil (no METRICS_PORT) blocks for good; otherwise as the main listener.
		logger.ErrorContext(ctx, "metrics server stopped unexpectedly", logging.ErrAttr(err))
		exit = 1
	}

	return shutdown(o, logger, srv, pool, &draining, cancelCalls, stops, asm.closers, exit)
}

// databasePassword is the PGPASSWORD_FILE value for db.Open, nil when unset.
func databasePassword(cfg config.Config) *string {
	if !cfg.DatabasePassword.IsSet() {
		return nil
	}
	pw := cfg.DatabasePassword.Reveal()
	return &pw
}

// The records logged when a module's FirstStart or BeforeServing panics; the panic value is never
// part of the record (it may quote values or secrets).
const (
	msgFirstStartPanicked    = "module first start panicked"
	msgBeforeServingPanicked = "module preparation before serving panicked"
)

// runFirstStart runs the modules' FirstStart functions in order. A panic is logged and the start
// goes on.
func runFirstStart(ctx context.Context, logger *slog.Logger, funcs []func(context.Context)) {
	runHooks(ctx, logger, funcs, msgFirstStartPanicked)
}

// runHooks runs funcs in order; a panic is logged as msg (error level, call frames) and the next
// one runs. They run with the audit context's Via set to system (the gateway acting on its own).
func runHooks(ctx context.Context, logger *slog.Logger, funcs []func(context.Context), msg string) {
	ctx = kernel.WithAuditVia(ctx, kernel.AuditViaSystem)
	for _, f := range funcs {
		func() {
			defer func() {
				if recover() != nil {
					logger.ErrorContext(ctx, msg, "stack", logging.PanicFrames())
				}
			}()
			f(ctx)
		}()
	}
}

// startOutbox starts the delivery worker, but only when there is a handler. The worker marks an
// event of a type without a handler as processed (the TypeScript server registers every handler,
// so there it never happens); a Go image pointed at a 1.0.x database must therefore not run one
// before the handlers exist, or it would consume the pending catalog events for good. The merged
// sweep (nil when no module has one) runs from the worker's loop, so without handlers it does not
// run either. assemble has already checked that the table covers every emitted event type.
// Events of one aggregate (the handling module's EventKey) are delivered in order; up to
// concurrency aggregates at once (EMBED_INDEX_CONCURRENCY: indexing is what the handlers spend
// their time on, and more workers than passage slots would only wait for the embedder while
// holding database connections).
func startOutbox(logger *slog.Logger, tracer kernel.Tracer, pool *pgxpool.Pool, asm assembled, concurrency int, leading func() bool) func(context.Context) error {
	handlers, sweep := asm.handlers, asm.sweep
	if len(handlers) == 0 {
		logger.Info(msgNoOutboxWorker)
		return func(context.Context) error { return nil }
	}
	return outbox.StartWorker(outbox.WorkerOptions{
		Pool:        pool,
		Handlers:    handlers,
		Interval:    outboxInterval,
		Logger:      logger,
		Sweep:       sweep,
		Leading:     leading,
		Concurrency: concurrency,
		Key:         asm.eventKey,
		Tracer:      tracer,
	})
}

func callsGraceOf(o Options) time.Duration {
	if o.callsGrace > 0 {
		return o.callsGrace
	}
	return callsGrace
}

func shutdownLimitOf(o Options) time.Duration {
	if o.shutdownTimeout > 0 {
		return o.shutdownTimeout
	}
	return shutdownLimit
}

// stopBeforeServing ends a start that was cancelled before the port was opened: the stops (the
// election, when it runs) at once, then, when they all returned, the closers.
func stopBeforeServing(ctx context.Context, logger *slog.Logger, pool *pgxpool.Pool, stops, closers []func(context.Context) error) int {
	logger.InfoContext(ctx, "shutting down", "signal", signalName(ctx))
	if len(stops) > 0 || len(closers) > 0 {
		// Nothing else was started; release what the modules built (the embedder may be loading).
		limit, cancel := context.WithTimeout(context.Background(), shutdownLimit)
		if err := stopAllThenClose(limit, stops, closers); err != nil {
			logger.ErrorContext(ctx, "shutdown failed", logging.ErrAttr(err))
		}
		cancel()
	}
	if pool != nil {
		pool.Close()
	}
	logger.InfoContext(ctx, "stopped")
	return 0
}

// The texts of the enterprise-downgrade guard (decided ee-downgrade-guard).
const (
	msgEERestrictions     = "this database carries restrictions of the enterprise edition; the core edition would lift them. Start mcp-registry-ee, or set ALLOW_EE_DOWNGRADE=true to start without them"
	msgEEDowngradeAllowed = "ALLOW_EE_DOWNGRADE=true: starting without the enterprise edition's restrictions"
)

// eeVerdict is the guard's answer for one start.
type eeVerdict int

const (
	eeOK     eeVerdict = iota // nothing to say: an ee build, or no active restrictions
	eeWarn                    // restrictions are active and ALLOW_EE_DOWNGRADE=true: start, with a warning
	eeRefuse                  // restrictions are active: do not start
)

// eeGuardVerdict judges a start of the core on a database whose enterprise restrictions may be
// active. It runs before any migration (the query reads to_regclass, so it works on a database
// with no schema yet): a refused core applies nothing. A set named ee passed means that build
// enforces the restrictions itself, so the answer is eeOK. The server and the CLI both use it.
func eeGuardVerdict(ctx context.Context, pool *pgxpool.Pool, sets []migrate.Set, allow bool) (eeVerdict, error) {
	if hasEESet(sets) {
		return eeOK, nil
	}
	active, err := migrate.EERestrictionsActive(context.WithoutCancel(ctx), pool)
	if err != nil || !active {
		return eeOK, err
	}
	if allow {
		return eeWarn, nil
	}
	return eeRefuse, nil
}

func hasEESet(sets []migrate.Set) bool {
	return slices.ContainsFunc(sets, func(s migrate.Set) bool { return s.Name == migrate.EESet })
}

// startOutcome is the result of prepare.
type startOutcome int

const (
	startReady     startOutcome = iota
	startRefused                // the reason is logged
	startCancelled              // ctx was cancelled while waiting for the migration lock
)

// prepare judges the enterprise restrictions (before anything is applied), applies the
// migrations and checks the secrets key. ctx cancels only the wait for the
// migration lock (migrate.Run does not let it interrupt the files it applies); the key check is
// not interrupted.
func prepare(ctx context.Context, o Options, logger *slog.Logger, pool *pgxpool.Pool) startOutcome {
	switch v, err := eeGuardVerdict(ctx, pool, o.MigrationSets, o.Config.AllowEEDowngrade); {
	case err != nil:
		logging.Fatal(logger, "enterprise restrictions check failed", logging.ErrAttr(err))
		return startRefused
	case v == eeRefuse:
		logging.Fatal(logger, msgEERestrictions)
		return startRefused
	case v == eeWarn:
		logger.WarnContext(ctx, msgEEDowngradeAllowed)
	}
	applied, err := applyMigrations(ctx, o.Config, pool, o.MigrationSets)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			return startCancelled
		}
		if text, ok := migrationFailure(err); ok {
			logging.Fatal(logger, text)
		} else {
			logging.Fatal(logger, "migrations failed", logging.ErrAttr(err))
		}
		return startRefused
	}
	if applied == nil {
		applied = []string{}
	}
	logger.InfoContext(ctx, "migrations applied", "applied", applied)

	verdict, err := crypto.Verify(context.WithoutCancel(ctx), pool, crypto.NewKeys(o.Config.SecretsKey.Reveal(), o.Config.SecretsKeyOld.Reveal()))
	if err != nil {
		logging.Fatal(logger, "secrets key check failed", logging.ErrAttr(err))
		return startRefused
	}
	switch verdict {
	case crypto.KeyCheckCreated:
		logger.InfoContext(ctx, msgKeyCreated)
	case crypto.KeyCheckNeedsRotation:
		logger.WarnContext(ctx, msgKeyNeedsRotation)
	case crypto.KeyCheckMismatch:
		logging.Fatal(logger, msgKeyMismatch)
		return startRefused
	}
	return startReady
}

// stopAll runs the stop functions at once and waits for all; the first error is returned.
func stopAll(ctx context.Context, stops ...func(context.Context) error) error {
	errs := make([]error, len(stops))
	var wg sync.WaitGroup
	for i, stop := range stops {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = stop(ctx)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// stopAllThenClose runs the stops at once and waits for all; only when every one returned without
// error the closers run, one after another, and every one is tried. The closers release what the
// stopped parts used (the embedder: a worker still indexing would get a closed embedder with a
// live context and clear the vectors it already has), so they never run beside a stop, and not at
// all when a stop failed or timed out (then something may still be using what they release; the
// process is about to exit). The errors are joined.
func stopAllThenClose(ctx context.Context, stops, closers []func(context.Context) error) error {
	if err := stopAll(ctx, stops...); err != nil {
		return err
	}
	var errs []error
	for _, closer := range closers {
		errs = append(errs, closer(ctx))
	}
	return errors.Join(errs...)
}

// shutdown retires the connections, stops accepting new ones and drains requests while the worker and the scheduler
// stop, all under one limit (the gateway's calls in flight are cancelled after callsGrace); then the closers of the modules run, then the pool is closed, only
// after every one of them has returned (a request or a job in flight still uses it). exit is the
// code to return when it all goes well. Its first step sets draining, so /readyz answers 503
// before the listener closes and while requests drain.
func shutdown(o Options, logger *slog.Logger, srv *http.Server, pool *pgxpool.Pool, draining *drain, cancelCalls func(), stops []func(context.Context) error, closers []func(context.Context) error, exit int) int {
	draining.begun.Store(true)
	// The listener answers a moment longer while its connections retire (drain.stop); the gateway's calls in flight get
	// callsGrace to finish on their own, and the ones still running then are cancelled (an upstream
	// call blocked for minutes would otherwise hold the drain until the limit). Each cancelled call
	// still writes its log row, which needs the pool: the pool is closed below only after every
	// request has returned. The timer is stopped when the shutdown ends earlier, and a shutdown
	// with no connection open is not delayed.
	grace := time.AfterFunc(callsGraceOf(o), cancelCalls)
	defer grace.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownLimitOf(o))
	defer cancel()
	err := stopAllThenClose(ctx, append(stops, func(ctx context.Context) error { return draining.stop(ctx, srv) }), closers)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			logger.Error("shutdown timed out")
		} else {
			logger.Error("shutdown failed", logging.ErrAttr(err))
		}
		// Drop what is still open; the pool is left for the process exit, since closing it waits
		// for the connections that a stuck request or job still holds.
		_ = srv.Close()
		return 1
	}
	pool.Close()
	logger.Info("stopped")
	return exit
}

// leaderLease is the name of the one lease in platform.leases: its holder runs the scheduled jobs,
// the outbox sweeps and FirstStart.
const leaderLease = "leader"

// newElector is the process's elector of the leader lease over pool; the timings are the test
// seams of Options, zero meaning the leader package's.
func newElector(o Options, logger *slog.Logger, pool *pgxpool.Pool, holder string, m kernel.Metrics) *leader.Elector {
	return leader.New(leader.NewPgStore(pool), holder, leader.Options{
		Name: leaderLease, TTL: o.leaseTTL, Renew: o.leaseRenew, Trust: o.leaseTrust,
		Logger: logger, Metrics: m,
	})
}

// onceFirstStart returns the modules' FirstStart hooks as one function that runs them on its
// first call only (a panic logged as msgFirstStartPanicked): once per process, at its first lead.
func onceFirstStart(logger *slog.Logger, funcs []func(context.Context)) func(context.Context) {
	var once sync.Once
	return func(ctx context.Context) {
		once.Do(func() { runFirstStart(ctx, logger, funcs) })
	}
}

// runJobsWhileLeading is the elector's onLead: it waits for serving (closed once the port is
// open), then runs firstStart (nil: none; it runs its hooks once per process, so only the first
// lead runs them, before that lead's jobs), then the scheduler runs the jobs (their at-start runs
// first, at every lead) until ctx ends with the lead, then stops them. The elector waits for it
// to return before it renews again, so it returns as soon as the running jobs have honoured their
// cancelled context, without waiting for a next period.
func runJobsWhileLeading(logger *slog.Logger, tracer kernel.Tracer, firstStart func(context.Context), jobs []scheduler.Job, serving <-chan struct{}) func(ctx context.Context) {
	return func(ctx context.Context) {
		select {
		case <-serving:
		case <-ctx.Done():
			return
		}
		if firstStart != nil {
			firstStart(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		stop := scheduler.Start(logger, tracer, jobs)
		<-ctx.Done()
		_ = stop(context.Background())
	}
}

// startElection runs the elector until stop is called: the jobs (after firstStart, on the first
// lead) run while this process leads, once serving is closed. stop ends the run (cancelling the
// jobs) and waits for it within its context; Release is the caller's, after the worker has
// stopped too.
func startElection(e *leader.Elector, logger *slog.Logger, tracer kernel.Tracer, firstStart func(context.Context), jobs []scheduler.Job, serving <-chan struct{}) (stop func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.Run(ctx, runJobsWhileLeading(logger, tracer, firstStart, jobs, serving))
	}()
	return func(stopCtx context.Context) error {
		cancel()
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return stopCtx.Err()
		}
	}
}

// releasingAfter stops the election and the worker at once and, once both have returned, gives
// the lease up (release: the elector's Release) so another replica can take it at once. When a
// stop fails (a job or a delivery is still running) the lease is kept: it lapses by itself after
// its TTL.
func releasingAfter(release func(context.Context), stops ...func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := stopAll(ctx, stops...); err != nil {
			return err
		}
		release(ctx)
		return nil
	}
}
