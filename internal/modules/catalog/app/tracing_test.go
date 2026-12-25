package app_test

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// tracedUpstream remembers the span each tools/list ran in.
type tracedUpstream struct {
	*fakeUpstream
	spans []kernel.TraceContext
}

func (u *tracedUpstream) ListTools(ctx context.Context, t kernel.UpstreamTarget) (kernel.UpstreamToolList, error) {
	tc, _ := kernel.ActiveSpanOf(ctx)
	u.spans = append(u.spans, tc)
	return u.fakeUpstream.ListTools(ctx, t)
}

func named(r *tracetest.Recorder, name string) []tracetest.Span {
	var out []tracetest.Span
	for _, s := range r.Spans() {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

func TestSyncSpan(t *testing.T) {
	h, r := newSyncHarness(), tracetest.New()
	h.deps.Tracer = r
	up := &tracedUpstream{fakeUpstream: h.upstream}
	h.deps.Upstream = up
	h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, "alpha", nil)
	h.seedTools(t, "alpha", utool("same"), utool("edited"), utool("gone"))
	before := len(r.Spans())
	h.upstream.tools = []kernel.UpstreamTool{utool("same"), utool("edited", func(u *kernel.UpstreamTool) { u.Description = ptr("new") }), utool("new-1"), utool("new-2")}

	root, route := r.StartRoot(ctx, "POST /api/servers/{slug}/sync", kernel.SpanServer, kernel.TraceContext{})
	if _, err := app.SyncServerRecordingFailure(root, h.deps, app.SyncCommand{Principal: &admin, Slug: "alpha"}); err != nil {
		t.Fatal(err)
	}
	spans := r.Spans()[before:]
	want := map[string]any{
		"mcp_registry.server": "alpha", "mcp_registry.sync.added": int64(2), "mcp_registry.sync.changed": int64(1), "mcp_registry.sync.removed": int64(1),
	}
	if len(spans) != 1 || spans[0].Name != "catalog.sync" || spans[0].Kind != kernel.SpanInternal || spans[0].ParentID != route.Context().SpanID() ||
		spans[0].ErrorType != "" || !maps.Equal(spans[0].Attrs, want) {
		t.Fatalf("spans %+v", spans)
	}
	if got := up.spans[len(up.spans)-1]; got.SpanID() != spans[0].SpanID {
		t.Errorf("tools/list ran in %+v", got)
	}
}

func TestSyncSpanOfAFailure(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(h *syncHarness)
		cmd    app.SyncCommand
		want   string
		server any
	}{
		"upstream": {func(h *syncHarness) { h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout) }, app.SyncCommand{Slug: "alpha"}, "timeout", "alpha"},
		"too many": {func(h *syncHarness) {
			h.deps.MaxTools = 0
			h.upstream.tools = []kernel.UpstreamTool{utool("a")}
		}, app.SyncCommand{Slug: "alpha"}, "too_many_tools", "alpha"},
		"credential":   {func(*syncHarness) {}, app.SyncCommand{Slug: "personal"}, "needs_connection", "personal"},
		"unexpected":   {func(h *syncHarness) { h.upstream.failure = errBoom{} }, app.SyncCommand{Slug: "alpha"}, kernel.ErrorLabel(errBoom{}), "alpha"},
		"panic":        {func(h *syncHarness) { h.upstream.duringFn = func() { panic("private-text") } }, app.SyncCommand{Slug: "alpha"}, "panic", "alpha"},
		"unknown slug": {func(*syncHarness) {}, app.SyncCommand{Principal: &admin, Slug: "typed-by-someone"}, "not_found", nil},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := newSyncHarness(), tracetest.New()
			h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, "alpha", nil)
			h.seed(t, domain.AuthMode{Kind: domain.AuthPATUser, Header: "Authorization", Template: "Bearer {secret}"}, "personal", nil)
			h.deps.Tracer = r
			root, span := r.StartRoot(ctx, "job catalog-sync", kernel.SpanInternal, kernel.TraceContext{})
			c.set(h)
			if _, err := app.SyncServerRecordingFailure(root, h.deps, c.cmd); err == nil {
				t.Fatal("no error")
			}
			got := r.Spans()
			if len(got) != 1 || got[0].ErrorType != c.want || got[0].ParentID != span.Context().SpanID() || got[0].Attrs["mcp_registry.server"] != c.server {
				t.Fatalf("spans %+v, want error.type %q", got, c.want)
			}
			if _, counted := got[0].Attrs["mcp_registry.sync.added"]; counted {
				t.Errorf("a failed sync counts tools: %+v", got[0])
			}
		})
	}
}

// The stop, or the end of the lead, fails no synchronisation of the scheduler or the watcher; a
// person's request that was closed is told from one that went well.
func TestSyncSpanOfACancellation(t *testing.T) {
	for name, c := range map[string]struct {
		cmd  app.SyncCommand
		want string
	}{
		"scheduler": {app.SyncCommand{Slug: "alpha"}, ""},
		"watcher":   {app.SyncCommand{Slug: "alpha", Via: app.ViaListChanged}, ""},
		"request":   {app.SyncCommand{Principal: &admin, Slug: "alpha"}, "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := newSyncHarness(), tracetest.New()
			h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, "alpha", nil)
			h.deps.Tracer = r
			root, _ := r.StartRoot(ctx, "root", kernel.SpanInternal, kernel.TraceContext{})
			root, cancel := context.WithCancel(root)
			defer cancel()
			h.upstream.duringFn, h.upstream.failure = cancel, context.Canceled
			if _, err := app.SyncServerRecordingFailure(root, h.deps, c.cmd); !errors.Is(err, context.Canceled) {
				t.Fatalf("err %v", err)
			}
			got := r.Spans()
			if len(got) != 1 || got[0].Name != "catalog.sync" || got[0].ErrorType != c.want {
				t.Fatalf("spans %+v, want error.type %q", got, c.want)
			}
			if _, counted := got[0].Attrs["mcp_registry.sync.added"]; counted {
				t.Errorf("an unfinished sync counts tools: %+v", got[0])
			}
		})
	}
}

// The scheduled run has one catalog.sync per server under the job's span.
func TestSyncAllServersSpans(t *testing.T) {
	h, r := newSyncHarness(), tracetest.New()
	h.deps.Tracer = r
	for _, s := range []string{"alpha", "beta"} {
		h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, s, nil)
	}
	root, job := r.StartRoot(ctx, "job catalog-sync", kernel.SpanInternal, kernel.TraceContext{})
	if _, err := app.SyncAllServers(root, h.deps); err != nil {
		t.Fatal(err)
	}
	got := named(r, "catalog.sync")
	if len(got) != 2 || got[0].ParentID != job.Context().SpanID() || got[1].ParentID != job.Context().SpanID() || got[1].Attrs["mcp_registry.server"] != "beta" {
		t.Fatalf("spans %+v", got)
	}
}

// watch.connect ends as soon as the stream is established, not when it breaks hours later; a
// change it announces starts a trace of its own.
func TestWatchSpans(t *testing.T) {
	h, r := newWatchHarness(t, "alpha"), tracetest.New()
	h.deps.Tracer = r
	up := &tracedUpstream{fakeUpstream: h.upstream}
	h.deps.Upstream = up
	h.run(t)
	s := h.watcher.next(t)
	if len(r.Spans()) != 0 {
		t.Fatalf("ended before the stream was up: %+v", r.Spans())
	}
	s.establish()
	connect := named(r, "watch.connect")
	if len(connect) != 1 || connect[0].ParentID != "" || connect[0].Kind != kernel.SpanInternal || connect[0].ErrorType != "" ||
		!maps.Equal(connect[0].Attrs, map[string]any{"mcp_registry.server": "alpha"}) {
		t.Fatalf("spans %+v", r.Spans())
	}
	if s.span.SpanID() != connect[0].SpanID {
		t.Errorf("the stream was set up in %+v", s.span)
	}
	s.change()
	h.timers.fire(t, domain.WatchDebounce, 2)
	eventually(t, "the sync", func() bool { return len(named(r, "watch.sync")) == 1 })
	sync, inner := named(r, "watch.sync")[0], named(r, "catalog.sync")
	if sync.ParentID != "" || sync.TraceID == connect[0].TraceID || sync.ErrorType != "" || !maps.Equal(sync.Attrs, map[string]any{"mcp_registry.server": "alpha"}) {
		t.Errorf("watch.sync %+v", sync)
	}
	if len(inner) != 1 || inner[0].ParentID != sync.SpanID {
		t.Errorf("catalog.sync %+v under %+v", inner, sync)
	}
	s.finish(kernel.NewUpstreamError(kernel.UpstreamTransport)) // the stream breaks: no failure of the connect
	_ = h.stop()
	if got := named(r, "watch.connect"); got[0].ErrorType != "" {
		t.Errorf("watch.connect %+v", got[0])
	}
}

func TestWatchConnectSpanOfAFailure(t *testing.T) {
	for name, c := range map[string]struct {
		end  error
		want string
	}{
		"transport":    {kernel.NewUpstreamError(kernel.UpstreamTransport), "transport"},
		"unauthorized": {kernel.NewUpstreamError(kernel.UpstreamUnauthorized), "unauthorized"},
		"no stream":    {kernel.ErrNoUpstreamStream, "no_stream"},
		"unexpected":   {errBoom{}, kernel.ErrorLabel(errBoom{})},
		"panic":        {errPanicNow, "panic"},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := newWatchHarness(t, "alpha"), tracetest.New()
			h.deps.Tracer = r
			h.run(t)
			h.watcher.next(t).finish(c.end)
			eventually(t, "the span", func() bool { return len(r.Spans()) == 1 })
			s := r.Spans()[0]
			if s.Name != "watch.connect" || s.ErrorType != c.want {
				t.Fatalf("span %+v", s)
			}
			if errors.Is(c.end, errPanicNow) {
				h.logger.mu.Lock()
				defer h.logger.mu.Unlock()
				if h.logger.span.SpanID() != s.SpanID {
					t.Errorf("the panic's record names %+v", h.logger.span)
				}
			}
		})
	}
}

// A refused credential fails the span; the end of the lead does not.
func TestWatchConnectSpanWithoutAStream(t *testing.T) {
	h, r := newWatchHarness(t), tracetest.New()
	h.deps.Tracer = r
	h.seed(t, domain.AuthMode{Kind: domain.AuthPATUser, Header: "Authorization", Template: "Bearer {secret}"}, "personal", nil)
	h.servers.setRow("personal", func(st *domain.ServerState) { st.ToolsListChanged = ptr(true) })
	h.run(t)
	eventually(t, "the span", func() bool { return len(r.Spans()) == 1 })
	if s := r.Spans()[0]; s.ErrorType != "needs_connection" {
		t.Errorf("span %+v", s)
	}

	h, r = newWatchHarness(t, "alpha"), tracetest.New()
	h.deps.Tracer = r
	h.run(t)
	h.watcher.next(t)
	_ = h.stop()
	if got := r.Spans(); len(got) != 1 || got[0].ErrorType != "" {
		t.Errorf("spans %+v", got)
	}
}

// A panic after the stream was up is logged outside the span, which has ended.
func TestAPanicOfAnOpenStreamNamesNoSpan(t *testing.T) {
	h, r := newWatchHarness(t, "alpha"), tracetest.New()
	h.deps.Tracer = r
	h.logger.span = kernel.TraceContext{Traceparent: "unset"}
	h.run(t)
	s := h.watcher.next(t)
	s.establish()
	s.finish(errPanicNow)
	h.timers.fire(t, 5*time.Second, 1)
	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	if h.logger.span != (kernel.TraceContext{}) {
		t.Errorf("the record names %+v", h.logger.span)
	}
}

// A failed or panicking synchronisation of the watcher fails its root span too.
func TestWatchSyncSpanOfAFailure(t *testing.T) {
	h, r := newWatchHarness(t, "alpha"), tracetest.New()
	h.deps.Tracer = r
	h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTransport)
	h.run(t)
	h.watcher.next(t).change()
	h.timers.fire(t, domain.WatchDebounce, 2)
	eventually(t, "the sync", func() bool { return len(named(r, "watch.sync")) == 1 })
	if s := named(r, "watch.sync")[0]; s.ErrorType != domain.CodeSyncFailed {
		t.Errorf("watch.sync %+v", s)
	}
	if s := named(r, "catalog.sync")[0]; s.ErrorType != "transport" {
		t.Errorf("catalog.sync %+v", s)
	}
}

// The record about an attempt that brought no stream names its watch.connect, so that the failed
// span and the record are found from each other.
func TestRecordsOfAFailedConnectNameItsSpan(t *testing.T) {
	const failed, parked = "upstream watch: stream failed", "upstream watch: no stream"
	for name, c := range map[string]struct {
		end error
		msg string
	}{
		"transport":    {kernel.NewUpstreamError(kernel.UpstreamTransport), failed},
		"panic":        {errPanicNow, failed},
		"unauthorized": {kernel.NewUpstreamError(kernel.UpstreamUnauthorized), parked},
		"no stream":    {kernel.ErrNoUpstreamStream, parked},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := newWatchHarness(t, "alpha"), tracetest.New()
			h.deps.Tracer = r
			h.run(t)
			h.watcher.next(t).finish(c.end)
			eventually(t, "the record", func() bool { return len(h.logger.spansOf(c.msg)) == 1 })
			if got, want := h.logger.spansOf(c.msg)[0], named(r, "watch.connect")[0]; got.SpanID() != want.SpanID || got.TraceID() != want.TraceID {
				t.Errorf("the record names %+v, the span is %+v", got, want)
			}
		})
	}
	t.Run("refused credential", func(t *testing.T) {
		h, r := newWatchHarness(t), tracetest.New()
		h.deps.Tracer = r
		h.seed(t, domain.AuthMode{Kind: domain.AuthPATUser, Header: "Authorization", Template: "Bearer {secret}"}, "personal", nil)
		h.servers.setRow("personal", func(st *domain.ServerState) { st.ToolsListChanged = ptr(true) })
		h.run(t)
		eventually(t, "the record", func() bool { return len(h.logger.spansOf(parked)) == 1 })
		if got, want := h.logger.spansOf(parked)[0], named(r, "watch.connect")[0]; got.SpanID() != want.SpanID {
			t.Errorf("the record names %+v, the span is %+v", got, want)
		}
	})
}

// A stream that broke after it was up belongs to no span: its watch.connect ended long ago. The
// next attempt is a trace of its own and does not hang under the failed one before it.
func TestRecordsOfABrokenStreamNameNoSpan(t *testing.T) {
	h, r := newWatchHarness(t, "alpha"), tracetest.New()
	h.deps.Tracer = r
	h.run(t)
	s := h.watcher.next(t)
	s.establish()
	s.finish(kernel.NewUpstreamError(kernel.UpstreamTransport))
	h.timers.fire(t, 5*time.Second, 1)
	if got := h.logger.spansOf("upstream watch: stream failed"); len(got) != 1 || got[0] != (kernel.TraceContext{}) {
		t.Errorf("the record names %+v", got)
	}
	h.watcher.next(t).finish(kernel.NewUpstreamError(kernel.UpstreamTransport)) // never established
	h.timers.fire(t, 10*time.Second, 2)                                         // the back-off and the reconciling timer
	h.watcher.next(t).finish(kernel.ErrNoUpstreamStream)
	eventually(t, "three attempts", func() bool { return len(named(r, "watch.connect")) == 3 })
	traces := map[string]bool{}
	for _, c := range named(r, "watch.connect") {
		if c.ParentID != "" {
			t.Errorf("span %+v", c)
		}
		traces[c.TraceID] = true
	}
	if len(traces) != 3 {
		t.Errorf("%d traces of three attempts", len(traces))
	}
}
