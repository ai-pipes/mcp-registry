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
// watchable server gets a stream, one whose WatchKey changed (an edit, a status change, any sync,
// the capability) is reopened with the current configuration and credentials, one no longer
// watchable is closed. A stream that fails or ends is reopened after domain.WatchBackoff. The
// credentials are the scheduled sync's: a refused credential, an upstream 401 and an upstream
// without a stream park the server until its key changes while its last sync succeeded.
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
	cancel context.CancelFunc
	done   chan struct{}
	parked atomic.Bool // refused: no stream until the key changes while the last sync succeeded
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
			logWarn(w.deps, "upstream watch: servers not read", "err", kernel.ErrorLabel(err))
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
		key := domain.WatchKeyOf(s)
		if cur, ok := w.listeners[slug]; ok {
			if cur.parked.Load() {
				if cur.key == key || s.LastSyncError() != nil {
					continue
				}
			} else if cur.key == key && w.stillLends(s) {
				continue
			}
			cur.stop()
		}
		w.start(s, key)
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

func (w *watcher) start(s *domain.Server, key domain.WatchKey) {
	ctx, cancel := context.WithCancel(w.ctx)
	l := &listener{key: key, cancel: cancel, done: make(chan struct{})}
	w.listeners[s.Slug()] = l
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer close(l.done)
		w.listen(ctx, l, s)
	}()
}

// listen opens the server's stream again and again until it is parked or its context ends.
func (w *watcher) listen(ctx context.Context, l *listener, s *domain.Server) {
	slug := s.Slug()
	protocol := ""
	if p := s.ProtocolVersion(); p != nil {
		protocol = *p
	}
	failures, logged := 0, false
	for {
		headers, failure, err := headersFor(ctx, w.deps, s, nil)
		if ctx.Err() != nil {
			return
		}
		if failure != "" {
			w.park(l, slug, string(failure))
			return
		}
		var establishedAt atomic.Int64 // unix nanoseconds; 0 = never established
		if err == nil {
			err = w.deps.Watcher.WatchTools(ctx, kernel.UpstreamTarget{
				URL: s.URL(), Headers: headers, Timeout: time.Duration(s.TimeoutMs()) * time.Millisecond,
				MaxResponseBytes: w.deps.MaxResponseBytes, Protocol: protocol,
			}, kernel.UpstreamWatchHandlers{
				Established: func() { establishedAt.Store(w.deps.Clock.Now().UnixNano()) },
				Changed:     func() { w.debouncer(slug).signal() },
			})
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, kernel.ErrNoUpstreamStream) {
				w.park(l, slug, "no_stream")
				return
			}
			if ue, ok := kernel.AsUpstreamError(err); ok && ue.Kind == kernel.UpstreamUnauthorized {
				w.park(l, slug, string(ue.Kind))
				return
			}
		}
		at := establishedAt.Load()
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
			logWarn(w.deps, "upstream watch: stream failed", "server", slug, "err", watchErrLabel(err))
			logged = true
		}
		select {
		case <-ctx.Done():
			return
		case <-w.after(domain.WatchBackoff(failures)):
		}
	}
}

func (w *watcher) park(l *listener, slug, reason string) {
	l.parked.Store(true)
	if w.deps.Logger != nil {
		w.deps.Logger.Info("upstream watch: no stream", "server", slug, "reason", reason)
	}
}

// watchErrLabel names how a stream ended without quoting anything.
func watchErrLabel(err error) string {
	if err == nil {
		return "ended"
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
		// Recorded as the scheduler's run; refusals (a disabled or removed server) change nothing.
		_, _ = SyncServerRecordingFailure(w.ctx, w.deps, SyncCommand{Slug: slug, Via: ViaListChanged})
	}
}
