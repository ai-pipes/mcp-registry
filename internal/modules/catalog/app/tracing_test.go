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
		set    func(h *syncHarness, cancel func())
		cmd    app.SyncCommand
		want   string
		server any
	}{
		"upstream": {func(h *syncHarness, _ func()) { h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout) }, app.SyncCommand{Slug: "alpha"}, "timeout", "alpha"},
		"too many": {func(h *syncHarness, _ func()) {
			h.deps.MaxTools = 0
			h.upstream.tools = []kernel.UpstreamTool{utool("a")}
		}, app.SyncCommand{Slug: "alpha"}, "too_many_tools", "alpha"},
		"credential":   {func(*syncHarness, func()) {}, app.SyncCommand{Slug: "personal"}, "needs_connection", "personal"},
		"unexpected":   {func(h *syncHarness, _ func()) { h.upstream.failure = errBoom{} }, app.SyncCommand{Slug: "alpha"}, kernel.ErrorLabel(errBoom{}), "alpha"},
		"panic":        {func(h *syncHarness, _ func()) { h.upstream.duringFn = func() { panic("private-text") } }, app.SyncCommand{Slug: "alpha"}, "panic", "alpha"},
		"unknown slug": {func(*syncHarness, func()) {}, app.SyncCommand{Principal: &admin, Slug: "typed-by-someone"}, "not_found", nil},
		"cancelled": {func(h *syncHarness, cancel func()) {
			h.upstream.duringFn, h.upstream.failure = cancel, context.Canceled
		}, app.SyncCommand{Slug: "alpha"}, "cancelled", "alpha"},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := newSyncHarness(), tracetest.New()
			h.seed(t, domain.AuthMode{Kind: domain.AuthNone}, "alpha", nil)
			h.seed(t, domain.AuthMode{Kind: domain.AuthPATUser, Header: "Authorization", Template: "Bearer {secret}"}, "personal", nil)
			h.deps.Tracer = r
			root, span := r.StartRoot(ctx, "job catalog-sync", kernel.SpanInternal, kernel.TraceContext{})
			root, cancel := context.WithCancel(root)
			defer cancel()
			c.set(h, cancel)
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
