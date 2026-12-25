package upstream

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

// The requests that set a stream up carry the traceparent of the span around them and never an
// agent's tracestate; the DELETE that ends the session hours later carries nothing. The requests
// with a JSON-RPC answer are spans under it.
func TestWatchForwardsTheSpanWhileItIsSetUp(t *testing.T) {
	for name, c := range map[string]struct {
		modern bool
		spans  []string
	}{
		"modern": {true, []string{"server/discover 200"}},
		"legacy": {false, []string{"server/discover 200 rejected", "initialize 200"}},
	} {
		t.Run(name, func(t *testing.T) {
			cl, r, ctx, around := spanWorld(t)
			u := newWatchUpstream(t, c.modern)
			w := startWatch(ctx, cl, u.target())
			eventually(t, "established", func() bool { return w.established.Load() == 1 })
			setup := len(u.requests())
			close(u.events)
			if err := w.wait(t); err != nil {
				t.Fatal(err)
			}
			if !c.modern {
				eventually(t, "the DELETE", func() bool { return u.deletes.Load() == 1 })
			}
			for i, q := range u.requests() {
				want := around.Context().Traceparent
				if i >= setup {
					want = ""
				}
				if q.Header.Get("traceparent") != want || q.Header.Get("tracestate") != "" {
					t.Errorf("%s %s: traceparent %q, tracestate %q", q.HTTP, q.RPC, q.Header.Get("traceparent"), q.Header.Get("tracestate"))
				}
				if !c.modern || q.HTTP != http.MethodPost {
					continue
				}
				meta, _ := paramsOf(t, q)["_meta"].(map[string]any)
				if _, state := meta["tracestate"]; meta["traceparent"] != want || state {
					t.Errorf("%s: _meta %v", q.RPC, meta)
				}
			}
			got := r.Spans()
			if !slices.Equal(told(got), c.spans) {
				t.Errorf("requests %q, want %q", told(got), c.spans)
			}
			for _, s := range got {
				if s.ParentID != around.Context().SpanID() {
					t.Errorf("span %+v", s)
				}
			}
		})
	}
}

// Without a span of the gateway an agent's context is not forwarded either.
func TestWatchForwardsNothingWithoutASpan(t *testing.T) {
	r := tracetest.New()
	c := New(Options{Tracer: r})
	t.Cleanup(c.Close)
	u := newWatchUpstream(t, true)
	close(u.events)
	if err := c.WatchTools(traced("a=1"), u.target(), kernel.UpstreamWatchHandlers{}); err != nil {
		t.Fatal(err)
	}
	for _, q := range u.requests() {
		meta, _ := paramsOf(t, q)["_meta"].(map[string]any)
		if q.Header.Get("traceparent") != "" || q.Header.Get("tracestate") != "" || meta["traceparent"] != nil {
			t.Errorf("%s: %v, _meta %v", q.RPC, q.Header, meta)
		}
	}
	if got := r.Spans(); len(got) != 0 {
		t.Errorf("spans %+v", got)
	}
}

// ctxTransport keeps the contexts of the stream requests.
type ctxTransport struct {
	inner http.RoundTripper
	seen  []context.Context
}

func (c *ctxTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Context().Value(streamKey{}) != nil {
		c.seen = append(c.seen, r.Context())
	}
	return c.inner.RoundTrip(r)
}

// The request of an open stream lives for hours: its context keeps no span, which has ended.
func TestTheOpenStreamHoldsNoSpan(t *testing.T) {
	for name, modern := range map[string]bool{"modern": true, "legacy": false} {
		t.Run(name, func(t *testing.T) {
			_, _, ctx, _ := spanWorld(t)
			u := newWatchUpstream(t, modern)
			close(u.events)
			tr := &ctxTransport{inner: http.DefaultTransport}
			opCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			op := &operation{ctx: opCtx, cancel: cancel, limit: 1 << 20}
			w := &watching{c: newClient(), op: op, client: &http.Client{Transport: tr}, endpoint: u.url(), setup: time.NewTimer(time.Minute)}
			open := w.legacy
			if modern {
				open = w.listen
			}
			if err := open(); err != nil {
				t.Fatal(err)
			}
			if len(tr.seen) != 1 {
				t.Fatalf("%d stream requests", len(tr.seen))
			}
			if tc, ok := kernel.ActiveSpanOf(tr.seen[0]); ok {
				t.Errorf("the stream's context is in the span %+v", tc)
			}
		})
	}
}

// A probe cut by the setup's limit timed out; the caller did not cancel it.
func TestWatchSetupTimeoutIsATimeout(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.discoverDelay = 2 * time.Second })
	err := c.WatchTools(ctx, target(f, func(tg *kernel.UpstreamTarget) { tg.Timeout = 50 * time.Millisecond }), kernel.UpstreamWatchHandlers{})
	if ue, ok := kernel.AsUpstreamError(err); !ok || ue.Kind != kernel.UpstreamTimeout {
		t.Fatalf("err %v", err)
	}
	if got := told(r.Spans()); !slices.Equal(got, []string{"server/discover timeout"}) {
		t.Errorf("requests %q", got)
	}
}
