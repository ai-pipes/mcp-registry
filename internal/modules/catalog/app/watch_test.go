package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// errPanicNow makes the fake watcher panic, as the SDK might on bytes the upstream controls; the
// panic value must never reach a record.
var errPanicNow = errors.New("panic now")

const panicValue = "value-from-the-upstream"

// fakeStream is one WatchTools call the test drives.
type fakeStream struct {
	target kernel.UpstreamTarget
	span   kernel.TraceContext // the span it was opened in
	h      kernel.UpstreamWatchHandlers
	end    chan error
	closed chan struct{}
}

func (s *fakeStream) establish()     { s.h.Established() }
func (s *fakeStream) change()        { s.h.Changed() }
func (s *fakeStream) finish(e error) { s.end <- e }

func (s *fakeStream) waitClosed(t *testing.T) {
	t.Helper()
	select {
	case <-s.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("stream not closed")
	}
}

type fakeWatcher struct {
	opened chan *fakeStream
	mu     sync.Mutex
	active int
}

func newFakeWatcher() *fakeWatcher { return &fakeWatcher{opened: make(chan *fakeStream, 100)} }

func (f *fakeWatcher) WatchTools(ctx context.Context, t kernel.UpstreamTarget, h kernel.UpstreamWatchHandlers) error {
	s := &fakeStream{target: t, h: h, end: make(chan error, 1), closed: make(chan struct{})}
	s.span, _ = kernel.ActiveSpanOf(ctx)
	f.mu.Lock()
	f.active++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
		close(s.closed)
	}()
	f.opened <- s
	select {
	case err := <-s.end:
		if errors.Is(err, errPanicNow) {
			panic("upstream bytes: " + panicValue)
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fakeWatcher) activeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeWatcher) next(t *testing.T) *fakeStream {
	t.Helper()
	select {
	case s := <-f.opened:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no stream opened")
		return nil
	}
}

func (f *fakeWatcher) none(t *testing.T) {
	t.Helper()
	select {
	case s := <-f.opened:
		t.Fatalf("a stream opened: %s", s.target.URL)
	case <-time.After(80 * time.Millisecond):
	}
}

// fakeTimers is After: each call is a pending timer the test fires by duration.
type fakeTimers struct {
	mu      sync.Mutex
	pending []fakeTimer
}

type fakeTimer struct {
	d  time.Duration
	ch chan time.Time
}

func (f *fakeTimers) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	f.mu.Lock()
	f.pending = append(f.pending, fakeTimer{d, ch})
	f.mu.Unlock()
	return ch
}

func (f *fakeTimers) count(d time.Duration) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.pending {
		if p.d == d {
			n++
		}
	}
	return n
}

// await waits until n timers of d are pending.
func (f *fakeTimers) await(t *testing.T, d time.Duration, n int) {
	t.Helper()
	eventually(t, "timers of "+d.String(), func() bool { return f.count(d) >= n })
}

// fire waits for n pending timers of d and fires all of that duration.
func (f *fakeTimers) fire(t *testing.T, d time.Duration, n int) {
	t.Helper()
	f.await(t, d, n)
	f.mu.Lock()
	kept := f.pending[:0]
	var fired []fakeTimer
	for _, p := range f.pending {
		if p.d == d {
			fired = append(fired, p)
		} else {
			kept = append(kept, p)
		}
	}
	f.pending = kept
	f.mu.Unlock()
	for _, p := range fired {
		p.ch <- time.Time{}
	}
}

// reconcile fires the reconciling timer and waits until the next one is pending: the pass ran.
func (f *fakeTimers) reconcile(t *testing.T) {
	t.Helper()
	f.fire(t, domain.WatchReconcileEvery, 1)
	f.await(t, domain.WatchReconcileEvery, 1)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type watchHarness struct {
	*syncHarness
	watcher *fakeWatcher
	timers  *fakeTimers
	stop    func() error
}

// newWatchHarness seeds servers with auth none, each watchable unless mut says otherwise.
func newWatchHarness(t *testing.T, slugs ...string) *watchHarness {
	t.Helper()
	h := &watchHarness{syncHarness: newSyncHarness(), watcher: newFakeWatcher(), timers: &fakeTimers{}}
	h.deps.Watcher, h.deps.After = h.watcher, h.timers.after
	for _, s := range slugs {
		h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, s, nil)
		h.servers.setRow(s, func(st *domain.ServerState) { st.ToolsListChanged = ptr(true) })
	}
	return h
}

func (h *watchHarness) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Watch(ctx, h.deps) }()
	var once sync.Once
	var result error
	h.stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case result = <-done:
			case <-time.After(5 * time.Second):
				t.Error("Watch did not return")
			}
		})
		return result
	}
	t.Cleanup(func() { _ = h.stop() })
}

func (h *watchHarness) infos(msg string) [][]any {
	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	var out [][]any
	for _, r := range h.logger.infos {
		if r[0] == msg {
			out = append(out, r)
		}
	}
	return out
}

func (h *watchHarness) warnings(msg string) int {
	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	n := 0
	for _, r := range h.logger.warns {
		if r[0] == msg {
			n++
		}
	}
	return n
}

func TestWatcherStartsForListChangedServers(t *testing.T) {
	h := newWatchHarness(t, "alpha", "beta", "gamma")
	h.servers.setRow("beta", func(st *domain.ServerState) { st.ToolsListChanged = ptr(false) })
	h.servers.setRow("gamma", func(st *domain.ServerState) { st.Status = domain.StatusDisabled })
	h.run(t)
	s := h.watcher.next(t)
	if s.target.URL != "https://mcp.example.com/alpha" || s.target.Timeout != 5*time.Second || s.target.MaxResponseBytes != 1234 {
		t.Fatalf("target %+v", s.target)
	}
	h.timers.reconcile(t)
	h.watcher.none(t)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	if h.watcher.activeCount() != 0 {
		t.Fatal("a stream outlived Watch")
	}
}

func TestWatchWithoutAWatcherOnlyWaits(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.deps.Watcher = nil
	h.run(t)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
}

// A storm of notifications is one synchronisation, as the scheduler's, with via list_changed in
// the catalog sync record and the scheduler's audit record.
func TestWatcherDebouncesAStorm(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.servers.setRow("alpha", func(st *domain.ServerState) { st.ProtocolVersion = ptr("2026-07-28") })
	h.upstream.tools = []kernel.UpstreamTool{utool("added")}
	h.upstream.protocol, h.upstream.listChg = "2026-07-28", true
	h.run(t)
	s := h.watcher.next(t)
	if s.target.Protocol != "2026-07-28" {
		t.Fatalf("protocol %q", s.target.Protocol)
	}
	s.establish()
	for range 100 {
		s.change()
	}
	h.timers.fire(t, domain.WatchDebounce, 2) // the window and the reconciling timer (both 10 s)
	eventually(t, "the sync", func() bool { return len(h.infos("catalog sync")) == 1 })
	rec := h.infos("catalog sync")[0]
	if !contains(rec, "via") || !contains(rec, app.ViaListChanged) {
		t.Fatalf("record %v", rec)
	}
	h.timers.reconcile(t)
	if h.upstream.targetCount() != 1 {
		t.Fatalf("%d syncs", h.upstream.targetCount())
	}
	h.audit.mu.Lock()
	entries := append([]kernel.AuditEntry(nil), h.audit.entries...)
	h.audit.mu.Unlock()
	if len(entries) != 1 || entries[0].Action != "server.sync" || entries[0].ActorID != nil || entries[0].Meta["via"] != "scheduler" {
		t.Fatalf("audit %+v", entries)
	}
}

func TestWatcherSyncsAgainForANotificationDuringASync(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.run(t)
	s := h.watcher.next(t)
	started, release := h.upstream.hold()
	s.change()
	h.timers.fire(t, domain.WatchDebounce, 2)
	<-started
	s.change() // while the sync runs
	release(nil, nil)
	h.timers.await(t, domain.WatchDebounce, 2) // a new window (and the reconciling timer)
	h.timers.fire(t, domain.WatchDebounce, 2)
	eventually(t, "the second sync", func() bool { return h.upstream.targetCount() == 2 })
}

// An edit or another sync owner reopens the stream with the current configuration, a sync that
// changed nothing else keeps it, a disable closes it.
func TestWatcherRestartsOnEditAndSyncOwnerAndStopsOnDisable(t *testing.T) {
	h := newWatchHarness(t)
	secret := "first"
	h.seed(t, domain.AuthMode{Kind: domain.AuthSharedSecret, Header: "Authorization", Template: "Bearer {secret}"}, "alpha", &secret)
	h.servers.setRow("alpha", func(st *domain.ServerState) { st.ToolsListChanged = ptr(true) })
	h.run(t)
	s1 := h.watcher.next(t)
	if got := s1.target.Headers["Authorization"]; got.Reveal() != "Bearer first" {
		t.Fatalf("headers %v", got.Reveal())
	}
	h.timers.reconcile(t)
	h.watcher.none(t)

	sealed, _ := h.deps.Box.Seal("second")
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.Version++
		st.SealedSecret = kernel.NewSecretBytes([]byte(sealed))
	})
	h.timers.reconcile(t)
	s1.waitClosed(t)
	s2 := h.watcher.next(t)
	if got := s2.target.Headers["Authorization"]; got.Reveal() != "Bearer second" {
		t.Fatalf("headers after the edit %v", got.Reveal())
	}

	// a sync that changed only last_sync_at keeps the stream
	h.servers.setRow("alpha", func(st *domain.ServerState) { st.LastSyncAt = ptr(t0.Add(time.Hour)) })
	h.timers.reconcile(t)
	h.watcher.none(t)
	if h.watcher.activeCount() != 1 {
		t.Fatal("the stream was closed by a sync")
	}
	// another sync owner (whose credential a personal-auth stream sends) reopens it
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.LastSyncAt, st.SyncUserID = ptr(t0.Add(2*time.Hour)), ptr("admin-2")
	})
	h.timers.reconcile(t)
	s2.waitClosed(t)
	_ = h.watcher.next(t)

	h.servers.setRow("alpha", func(st *domain.ServerState) { st.Status = domain.StatusDisabled })
	h.timers.reconcile(t)
	eventually(t, "the stream closed", func() bool { return h.watcher.activeCount() == 0 })
	h.watcher.none(t)
}

func TestWatcherBacksOff(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.run(t)
	s := h.watcher.next(t)
	for _, want := range []time.Duration{5, 10, 20, 40, 80, 160, 300, 300} {
		s.finish(kernel.NewUpstreamError(kernel.UpstreamTransport))
		n := 1
		if want*time.Second == domain.WatchReconcileEvery {
			n = 2 // the reconciling timer is pending too
		}
		h.timers.fire(t, want*time.Second, n)
		s = h.watcher.next(t)
	}
	if n := h.warnings("upstream watch: stream failed"); n != 1 {
		t.Fatalf("%d warnings for one streak", n)
	}
	// established and open for 30 s: the streak ends and the stream is reopened at once
	s.establish()
	h.clock.set(t0.Add(domain.WatchStableAfter))
	s.finish(nil)
	s = h.watcher.next(t)
	// a short stream is a failure again, from the first step
	s.establish()
	s.finish(nil)
	h.timers.fire(t, 5*time.Second, 1)
	_ = h.watcher.next(t)
	if n := h.warnings("upstream watch: stream failed"); n != 2 {
		t.Fatalf("%d warnings for two streaks", n)
	}
}

// A refused credential, an upstream 401 and an upstream without a stream park the server until a
// later sync (or a key change) while its last sync succeeded.
func TestWatcherWaitsForTheNextSyncAfterARefusal(t *testing.T) {
	for _, c := range []struct {
		name   string
		reason string
		end    error
	}{
		{"unauthorized", "unauthorized", kernel.NewUpstreamError(kernel.UpstreamUnauthorized)},
		{"no stream", "no_stream", kernel.ErrNoUpstreamStream},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newWatchHarness(t, "alpha")
			h.run(t)
			h.watcher.next(t).finish(c.end)
			eventually(t, "the record", func() bool { return len(h.infos("upstream watch: no stream")) == 1 })
			if rec := h.infos("upstream watch: no stream")[0]; !contains(rec, c.reason) {
				t.Fatalf("record %v", rec)
			}
			h.timers.reconcile(t)
			h.watcher.none(t)
			if h.timers.count(5*time.Second) != 0 {
				t.Fatal("a back-off after a refusal")
			}
			// a failed sync changes the key but proves nothing
			h.servers.setRow("alpha", func(st *domain.ServerState) {
				st.LastSyncAt, st.LastSyncError = ptr(t0.Add(time.Hour)), ptr("down")
			})
			h.timers.reconcile(t)
			h.watcher.none(t)
			// a successful one reopens it
			h.servers.setRow("alpha", func(st *domain.ServerState) {
				st.LastSyncAt, st.LastSyncError = ptr(t0.Add(2*time.Hour)), nil
			})
			h.timers.reconcile(t)
			_ = h.watcher.next(t)
		})
	}
	t.Run("needs connection", func(t *testing.T) {
		h := newWatchHarness(t)
		h.seed(t, oauthMode(), "alpha", nil)
		h.servers.setRow("alpha", func(st *domain.ServerState) { st.ToolsListChanged = ptr(true) })
		h.run(t)
		eventually(t, "the record", func() bool { return len(h.infos("upstream watch: no stream")) == 1 })
		h.watcher.none(t)
		h.creds.tokens["admin-1"] = "tok"
		h.servers.setRow("alpha", func(st *domain.ServerState) {
			st.LastSyncAt, st.SyncUserID = ptr(t0.Add(time.Hour)), ptr("admin-1")
		})
		h.timers.reconcile(t)
		if s := h.watcher.next(t); len(s.target.Headers) == 0 {
			t.Fatal("no credential")
		}
	})
}

// A personal-auth stream whose lender stops being an active admin is closed at the next pass.
func TestWatcherClosesAStreamWhoseLenderIsNoLongerAnAdmin(t *testing.T) {
	h := newWatchHarness(t)
	h.seed(t, oauthMode(), "alpha", nil)
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.ToolsListChanged, st.SyncUserID = ptr(true), ptr("admin-1")
	})
	h.creds.tokens["admin-1"] = "tok"
	h.run(t)
	s := h.watcher.next(t)
	h.timers.reconcile(t)
	h.watcher.none(t)
	h.creds.activeAdmins = map[string]bool{"admin-2": true}
	h.timers.reconcile(t)
	s.waitClosed(t)
	eventually(t, "the park", func() bool { return len(h.infos("upstream watch: no stream")) == 1 })
	h.watcher.none(t)
}

// A failed sync re-judges a personal-auth stream's credential once: still lent, the stream stays;
// the lender's connection gone, the stream is closed and parked (a sync no longer reopens it).
func TestWatcherRejudgesTheCredentialAfterAFailedSync(t *testing.T) {
	h := newWatchHarness(t)
	h.seed(t, oauthMode(), "alpha", nil)
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.ToolsListChanged, st.SyncUserID = ptr(true), ptr("admin-1")
	})
	h.creds.tokens["admin-1"] = "tok"
	h.run(t)
	s := h.watcher.next(t)
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.LastSyncAt, st.LastSyncError = ptr(t0.Add(time.Hour)), ptr("down")
	})
	h.timers.reconcile(t)
	h.timers.reconcile(t)
	h.watcher.none(t)
	if h.watcher.activeCount() != 1 {
		t.Fatal("a failed sync with the credential still lent closed the stream")
	}
	delete(h.creds.tokens, "admin-1")
	h.timers.reconcile(t) // that failed sync is judged already
	h.watcher.none(t)
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.LastSyncAt, st.LastSyncError = ptr(t0.Add(2*time.Hour)), ptr("needs connection")
	})
	h.timers.reconcile(t)
	s.waitClosed(t)
	eventually(t, "the park", func() bool { return len(h.infos("upstream watch: no stream")) == 1 })
	h.watcher.none(t)
}

// An unexpected error reading the credentials backs off like a failed stream.
func TestWatcherBacksOffWhenTheCredentialCannotBeRead(t *testing.T) {
	h := newWatchHarness(t)
	h.seed(t, oauthMode(), "alpha", nil)
	h.servers.setRow("alpha", func(st *domain.ServerState) {
		st.ToolsListChanged, st.SyncUserID = ptr(true), ptr("admin-1")
	})
	h.creds.activeErr = errBoom{}
	h.run(t)
	h.timers.await(t, 5*time.Second, 1)
	if n := h.warnings("upstream watch: stream failed"); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	h.watcher.none(t)
}

func TestWatcherLogsAListFailureOncePerStreak(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	failing := failingList{h.servers}
	h.deps.Servers = failing
	h.run(t)
	h.timers.reconcile(t)
	h.timers.reconcile(t)
	if n := h.warnings("upstream watch: servers not read"); n != 1 {
		t.Fatalf("%d warnings", n)
	}
	h.watcher.none(t)
}

// Watch returns only after its streams and its pending windows ended.
func TestWatchReturnsWhenCancelled(t *testing.T) {
	h := newWatchHarness(t, "alpha", "beta")
	h.run(t)
	a, b := h.watcher.next(t), h.watcher.next(t)
	a.change()
	h.timers.await(t, domain.WatchDebounce, 2)
	if err := h.stop(); err != nil {
		t.Fatal(err)
	}
	a.waitClosed(t)
	b.waitClosed(t)
	if h.watcher.activeCount() != 0 || h.upstream.targetCount() != 0 {
		t.Fatal("work after the end")
	}
}

func (h *watchHarness) errorRecords(msg string) [][]any {
	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	var out [][]any
	for _, r := range h.logger.records {
		if r[0] == msg {
			out = append(out, r)
		}
	}
	return out
}

// noRecordQuotes fails when any record carries the panic's value.
func (h *watchHarness) noRecordQuotes(t *testing.T, value string) {
	t.Helper()
	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	for _, set := range [][][]any{h.logger.records, h.logger.warns, h.logger.infos} {
		for _, r := range set {
			if s := fmt.Sprint(r...); contains(r, value) || strings.Contains(s, value) {
				t.Fatalf("a record quotes the panic: %v", r)
			}
		}
	}
}

// A panic in a listener (the SDK on bytes the upstream controls) is logged with its frames only and
// counts as a failed stream: back-off, then the stream is opened again. The leader survives it.
func TestWatcherSurvivesAPanickingListener(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.deps.PanicFrames = func() []string { return []string{"pkg.f internal/x.go:1"} }
	h.run(t)
	h.watcher.next(t).finish(errPanicNow)
	eventually(t, "the panic record", func() bool { return len(h.errorRecords("upstream watch: listener panicked")) == 1 })
	rec := h.errorRecords("upstream watch: listener panicked")[0]
	if len(rec) != 3 || rec[1] != "stack" || fmt.Sprint(rec[2]) != "[pkg.f internal/x.go:1]" {
		t.Fatalf("record %v", rec)
	}
	if n := h.warnings("upstream watch: stream failed"); n != 1 {
		t.Fatalf("%d stream failed warnings", n)
	}
	h.timers.fire(t, domain.WatchBackoff(1), 1)
	s := h.watcher.next(t)
	// a second panic in the same streak: logged, not warned again, and the back-off grows
	s.finish(errPanicNow)
	eventually(t, "the second record", func() bool { return len(h.errorRecords("upstream watch: listener panicked")) == 2 })
	h.timers.fire(t, domain.WatchBackoff(2), 1)
	_ = h.watcher.next(t)
	h.noRecordQuotes(t, panicValue)
	if n := h.warnings("upstream watch: stream failed"); n != 1 {
		t.Fatalf("%d stream failed warnings", n)
	}
}

// Without the frames seam the record still goes out, with no frames.
func TestWatcherLogsAPanicWithoutFrames(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.run(t)
	h.watcher.next(t).finish(errPanicNow)
	eventually(t, "the panic record", func() bool { return len(h.errorRecords("upstream watch: listener panicked")) == 1 })
	if rec := h.errorRecords("upstream watch: listener panicked")[0]; rec[2] != nil && len(rec[2].([]string)) != 0 {
		t.Fatalf("record %v", rec)
	}
}

// panickingStates panics in SaveSyncState while armed: past the synchronisation's own guard, so the
// panic reaches the debouncer.
type panickingStates struct {
	app.ServerRepository
	armed atomic.Bool
}

func (p *panickingStates) SaveSyncState(ctx context.Context, slug string, rec domain.SyncRecord, audit []kernel.AuditEntry) error {
	if p.armed.Load() {
		panic("upstream bytes: " + panicValue)
	}
	return p.ServerRepository.SaveSyncState(ctx, slug, rec, audit)
}

// A panic in the debouncer's synchronisation is logged and the debouncer goes on: the next notice
// syncs again.
func TestWatcherSurvivesAPanickingSync(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.deps.PanicFrames = func() []string { return []string{"pkg.f internal/x.go:1"} }
	states := &panickingStates{ServerRepository: h.deps.Servers}
	states.armed.Store(true)
	h.deps.Servers = states
	h.upstream.duringFn = func() { panic("upstream bytes: " + panicValue) } // caught by the sync's guard
	h.run(t)
	s := h.watcher.next(t)
	s.change()
	h.timers.fire(t, domain.WatchDebounce, 2)
	eventually(t, "the panic record", func() bool { return len(h.errorRecords("upstream watch: listener panicked")) == 1 })
	states.armed.Store(false)
	h.upstream.mu.Lock()
	h.upstream.duringFn = nil
	h.upstream.mu.Unlock()
	s.change()
	h.timers.fire(t, domain.WatchDebounce, 2) // the window and the reconciling timer
	eventually(t, "the next sync", func() bool { return h.upstream.targetCount() == 2 })
	h.noRecordQuotes(t, panicValue)
}

// A stream reopened after one that had been established syncs the server once (through the
// debouncer): an upstream redeployed with other tools announces nothing about the change it made
// while no stream was open. The first stream, and a reopen after streams that never came up, do not.
func TestWatcherSyncsAfterAReopenedStreamComesBack(t *testing.T) {
	h := newWatchHarness(t, "alpha")
	h.upstream.tools = []kernel.UpstreamTool{utool("added")} // the redeployed upstream's new tool
	h.run(t)
	s := h.watcher.next(t)
	s.establish() // the first stream: no sync
	h.timers.reconcile(t)
	if n := h.timers.count(domain.WatchDebounce); n != 1 { // the reconciling timer alone
		t.Fatalf("%d timers of the window's length after the first stream", n)
	}
	s.finish(kernel.NewUpstreamError(kernel.UpstreamTransport)) // the upstream goes away
	h.timers.fire(t, 5*time.Second, 1)
	s = h.watcher.next(t)
	s.finish(kernel.NewUpstreamError(kernel.UpstreamTransport)) // still down: never established
	h.timers.fire(t, 10*time.Second, 2)                         // the back-off and the reconciling timer
	s = h.watcher.next(t)
	if h.upstream.targetCount() != 0 {
		t.Fatalf("%d syncs before the stream came back", h.upstream.targetCount())
	}
	s.establish() // back
	h.timers.fire(t, domain.WatchDebounce, 2)
	// The record follows the sync, so it is what to wait for.
	eventually(t, "the record of the sync after the reopen", func() bool { return len(h.infos("catalog sync")) == 1 })
	rec := h.infos("catalog sync")[0]
	if !contains(rec, app.ViaListChanged) {
		t.Fatalf("record %v", rec)
	}
	h.timers.reconcile(t)
	if h.upstream.targetCount() != 1 {
		t.Fatalf("%d syncs for one reopen", h.upstream.targetCount())
	}
}
