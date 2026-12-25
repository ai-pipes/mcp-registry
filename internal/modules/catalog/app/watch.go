package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// ViaListChanged is the "via" of the catalog sync log record of a synchronisation the watcher
// started; its audit record stays the scheduler's.
const ViaListChanged = "list_changed"

// Watch follows the tool-list changes of every watchable server (domain.Watchable) and syncs a
// server as the scheduler WatchDebounce after its upstream announced a change (design Part H).
// It blocks until ctx ends (the end of the lead) and returns nil once every stream and pending
// synchronisation it started has ended. Without Deps.Watcher it only waits.
//
// Every WatchReconcileEvery (and at once) it compares its streams with the stored servers: a new
// watchable server gets a stream, one whose WatchKey changed (an edit, a status change, another
// sync owner, the capability; not a sync that changed only last_sync_at) is reopened with the
// current configuration and credentials, one no longer watchable is closed. A stream that fails or
// ends is reopened after domain.WatchBackoff; once a reopened stream is established again, the
// server is synced (through its debouncer) if an earlier stream of the same listener had been
// established, since the upstream announces nothing it changed while no stream was open (a
// redeploy). The credentials are the scheduled sync's: a refused credential, an upstream 401 and
// an upstream without a stream park the server until a later sync (or a key change) while its
// last sync succeeded. A panic in the watcher's own goroutines is
// logged as "upstream watch: listener panicked" (frames only) and counts as a failed stream.
func Watch(ctx context.Context, deps Deps) error {
	if deps.Watcher == nil {
		<-ctx.Done()
		return nil
	}
	w := &watcher{deps: deps, ctx: ctx, listeners: map[string]*listener{}, debouncers: map[string]*debouncer{}}
	defer w.wg.Wait()
	for {
		w.reconcile()
		select {
		case <-ctx.Done():
			for _, l := range w.listeners {
				l.cancel()
			}
			return nil
		case <-w.after(domain.WatchReconcileEvery):
		}
	}
}

type watcher struct {
	deps        Deps
	ctx         context.Context
	wg          sync.WaitGroup
	listeners   map[string]*listener // by slug; touched by the reconciling goroutine only
	listFailing bool

	mu         sync.Mutex
	debouncers map[string]*debouncer
}

// listener is one server's stream loop under one WatchKey.
type listener struct {
	key    domain.WatchKey
	synced time.Time // the server's last_sync_at when it started: a parked listener waits for a later one
	judged time.Time // the failed sync whose credential credentialHolds judged last (reconciling goroutine only)
	cancel context.CancelFunc
	done   chan struct{}
	parked atomic.Bool // refused: no stream until a later sync (or a key change) while the last sync succeeded
}

func (l *listener) stop() {
	l.cancel()
	<-l.done
}

func (w *watcher) after(d time.Duration) <-chan time.Time {
	if w.deps.After != nil {
		return w.deps.After(d)
	}
	return time.After(d)
}

func (w *watcher) reconcile() {
	listing, err := w.deps.Servers.List(w.ctx)
	if err != nil {
		if w.ctx.Err() == nil && !w.listFailing {
			logWarn(w.ctx, w.deps, "upstream watch: servers not read", "err", kernel.ErrorLabel(err))
		}
		w.listFailing = w.ctx.Err() == nil
		return
	}
	w.listFailing = false
	watched := map[string]bool{}
	for _, l := range listing {
		s := l.Server
		if !domain.Watchable(s) {
			continue
		}
		slug := s.Slug()
		watched[slug] = true
		key, synced := domain.WatchKeyOf(s), lastSyncOf(s)
		if cur, ok := w.listeners[slug]; ok {
			if cur.parked.Load() {
				// parked until the next successful sync (or a change of the key after one)
				if (cur.key == key && cur.synced.Equal(synced)) || s.LastSyncError() != nil {
					continue
				}
			} else if cur.key == key && w.stillLends(s) && w.credentialHolds(cur, s, synced) {
				continue
			}
			cur.stop()
		}
		w.start(s, key, synced)
	}
	for slug, l := range w.listeners {
		if !watched[slug] {
			l.stop()
			delete(w.listeners, slug)
		}
	}
}

// stillLends re-judges, on every pass, the lender of a personal-auth server's open stream: a sync
// owner who is no longer an active admin (disabled, demoted, suspended) has the stream closed and
// reopened, which parks it (needs_connection). An error reading it keeps the stream.
func (w *watcher) stillLends(s *domain.Server) bool {
	if s.Auth().CredentialSource() != domain.SourcePersonal {
		return true
	}
	owner := s.SyncCredentialsOwner(nil)
	if owner == nil {
		return false
	}
	active, err := w.deps.Credentials.IsActiveAdmin(w.ctx, *owner)
	return err != nil || domain.MayLend(owner, active)
}

// lastSyncOf is the start of the server's last synchronisation attempt (zero: none).
func lastSyncOf(s *domain.Server) time.Time {
	if at := s.LastSyncAt(); at != nil {
		return *at
	}
	return time.Time{}
}

// credentialHolds re-judges a personal-auth stream's credential once after each failed sync (a
// needs_connection there may mean the lender disconnected): refused, the stream is reopened, which
// parks it. A successful sync, or a failed one already judged, keeps the stream as it is.
func (w *watcher) credentialHolds(l *listener, s *domain.Server, synced time.Time) bool {
	if s.Auth().CredentialSource() != domain.SourcePersonal || s.LastSyncError() == nil || l.judged.Equal(synced) {
		return true
	}
	l.judged = synced
	_, failure, err := headersFor(w.ctx, w.deps, s, nil)
	return failure == "" || err != nil
}

func (w *watcher) start(s *domain.Server, key domain.WatchKey, synced time.Time) {
	ctx, cancel := context.WithCancel(w.ctx)
	l := &listener{key: key, synced: synced, cancel: cancel, done: make(chan struct{})}
	w.listeners[s.Slug()] = l
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer close(l.done)
		defer func() {
			if recover() != nil { // a panic outside an attempt: the stream ends, the next pass decides
				var frames []string
				if w.deps.PanicFrames != nil {
					frames = w.deps.PanicFrames()
				}
				w.logPanic(ctx, frames)
			}
		}()
		w.listen(ctx, l, s)
	}()
}

// reasonNoStream names an upstream that offers no change stream.
const reasonNoStream = "no_stream"

// listen opens the server's stream again and again until it is parked or its context ends.
func (w *watcher) listen(ctx context.Context, l *listener, s *domain.Server) {
	slug := s.Slug()
	protocol := ""
	if p := s.ProtocolVersion(); p != nil {
		protocol = *p
	}
	failures, logged, wasUp := 0, false, false
	for {
		var establishedAt atomic.Int64 // unix nanoseconds; 0 = never established
		report, failure, err := w.attempt(ctx, s, protocol, &establishedAt, wasUp)
		if ctx.Err() != nil {
			return
		}
		if failure != "" {
			w.park(report, l, slug, string(failure))
			return
		}
		if errors.Is(err, kernel.ErrNoUpstreamStream) {
			w.park(report, l, slug, reasonNoStream)
			return
		}
		if ue, ok := kernel.AsUpstreamError(err); ok && ue.Kind == kernel.UpstreamUnauthorized {
			w.park(report, l, slug, string(ue.Kind))
			return
		}
		at := establishedAt.Load()
		wasUp = wasUp || at != 0
		var lasted time.Duration
		if at != 0 {
			lasted = w.deps.Clock.Now().Sub(time.Unix(0, at))
		}
		failures = domain.NextWatchFailures(failures, at != 0, lasted)
		if failures == 0 {
			logged = false // a healthy stream ended: a later failure starts a new streak
			continue
		}
		if !logged {
			logWarn(report, w.deps, "upstream watch: stream failed", "server", slug, "err", watchErrLabel(err))
			logged = true
		}
		select {
		case <-ctx.Done():
			return
		case <-w.after(domain.WatchBackoff(failures)):
		}
	}
}

// errListenerPanicked ends an attempt whose credential read or stream panicked (bytes the upstream
// controls reach the SDK there): it counts as a failed stream and goes into back-off.
var errListenerPanicked = errors.New("listener panicked")

// attempt reads the credential and follows one stream. The span watch.connect, a trace of its own,
// covers it until the stream is established or the attempt has failed, never the open stream. report
// is the context of the records about how the attempt ended, and of nothing else: in watch.connect
// when no stream came of it, else in no span. resync signals the server's debouncer once
// the stream is established (a stream of this listener had been up before). A panic in either is
// logged as "upstream watch: listener panicked" (frames only) and returned as errListenerPanicked.
func (w *watcher) attempt(ctx context.Context, s *domain.Server, protocol string, establishedAt *atomic.Int64, resync bool) (report context.Context, failure domain.SyncFailure, err error) {
	slug := s.Slug()
	connect, span := kernel.TracerOr(w.deps.Tracer).StartRoot(ctx, "watch.connect", kernel.SpanInternal, kernel.TraceContext{}, kernel.AttrString("mcp_registry.server", slug))
	defer func() {
		if establishedAt.Load() != 0 {
			report = ctx
			return // ended by Established
		}
		report = connect
		if reason := connectFailure(failure, err); reason != "" && ctx.Err() == nil {
			span.Fail(reason)
		}
		span.End()
	}()
	defer func() {
		if recover() != nil {
			var frames []string
			if w.deps.PanicFrames != nil {
				frames = w.deps.PanicFrames()
			}
			logCtx := connect
			if establishedAt.Load() != 0 {
				logCtx = ctx
			}
			w.logPanic(logCtx, frames)
			failure, err = "", errListenerPanicked
		}
	}()
	headers, failure, err := headersFor(connect, w.deps, s, nil)
	if failure != "" || err != nil || ctx.Err() != nil {
		return connect, failure, err
	}
	return ctx, "", w.deps.Watcher.WatchTools(connect, kernel.UpstreamTarget{
		URL: s.URL(), Headers: headers, Timeout: time.Duration(s.TimeoutMs()) * time.Millisecond,
		MaxResponseBytes: w.deps.MaxResponseBytes, Protocol: protocol,
	}, kernel.UpstreamWatchHandlers{
		Established: func() {
			establishedAt.Store(w.deps.Clock.Now().UnixNano())
			span.End()
			if resync {
				w.debouncer(slug).signal() // changes made while no stream was open were never announced
			}
		},
		Changed: func() { w.debouncer(slug).signal() },
	})
}

// connectFailure is the error.type of an attempt that brought no stream; "" when it was none.
func connectFailure(failure domain.SyncFailure, err error) string {
	switch {
	case failure != "":
		return string(failure)
	case err == nil:
		return ""
	case errors.Is(err, errListenerPanicked):
		return failurePanic
	case errors.Is(err, kernel.ErrNoUpstreamStream):
		return reasonNoStream
	}
	return watchErrLabel(err)
}

// logPanic records a recovered panic of the watcher's own goroutines: the call frames only, never
// the value. Deps.PanicFrames is called by the deferred function itself (it skips its caller's frame).
func (w *watcher) logPanic(ctx context.Context, frames []string) {
	logError(ctx, w.deps, "upstream watch: listener panicked", "stack", frames)
}

func (w *watcher) park(ctx context.Context, l *listener, slug, reason string) {
	l.parked.Store(true)
	if w.deps.Logger != nil {
		w.deps.Logger.InfoContext(ctx, "upstream watch: no stream", "server", slug, "reason", reason)
	}
}

// watchErrLabel names how a stream ended without quoting anything.
func watchErrLabel(err error) string {
	if err == nil {
		return "ended"
	}
	if errors.Is(err, errListenerPanicked) {
		return "panicked"
	}
	if ue, ok := kernel.AsUpstreamError(err); ok {
		return string(ue.Kind)
	}
	return kernel.ErrorLabel(err)
}

// debouncer turns a server's change notifications into synchronisations: the first signal opens a
// WatchDebounce window, signals within it join it, a signal during the synchronisation opens one
// more window after it. It outlives the server's streams (a reopened stream keeps the window).
type debouncer struct{ signals chan struct{} }

func (d *debouncer) signal() {
	select {
	case d.signals <- struct{}{}:
	default: // one is pending already
	}
}

func (w *watcher) debouncer(slug string) *debouncer {
	w.mu.Lock()
	defer w.mu.Unlock()
	if d, ok := w.debouncers[slug]; ok {
		return d
	}
	d := &debouncer{signals: make(chan struct{}, 1)}
	w.debouncers[slug] = d
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.debounce(slug, d)
	}()
	return d
}

func (w *watcher) debounce(slug string, d *debouncer) {
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-d.signals:
		}
		select {
		case <-w.ctx.Done():
			return
		case <-w.after(domain.WatchDebounce):
		}
		select {
		case <-d.signals: // joined the window
		default:
		}
		w.syncChanged(slug)
	}
}

// syncChanged runs the watcher's synchronisation of slug, in a trace of its own; a panic is logged as
// the listener's and the debouncer goes on waiting for the next signal.
func (w *watcher) syncChanged(slug string) {
	ctx, span := kernel.TracerOr(w.deps.Tracer).StartRoot(w.ctx, "watch.sync", kernel.SpanInternal, kernel.TraceContext{}, kernel.AttrString("mcp_registry.server", slug))
	defer span.End()
	defer func() {
		if recover() != nil {
			var frames []string
			if w.deps.PanicFrames != nil {
				frames = w.deps.PanicFrames()
			}
			span.Fail(failurePanic)
			w.logPanic(ctx, frames)
		}
	}()
	// Recorded as the scheduler's run; refusals (a disabled or removed server) change nothing.
	_, err := SyncServerRecordingFailure(ctx, w.deps, SyncCommand{Slug: slug, Via: ViaListChanged})
	if de, ok := kernel.AsDomainError(err); ok { // anything else is the end of the lead
		span.Fail(de.Code)
	}
}
