package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
)

// spanWorld is a client that records its spans and a context inside the gateway's span, whose
// parent is an agent's (tracedParent, "a=1").
func spanWorld(t *testing.T) (*Client, *tracetest.Recorder, context.Context, kernel.Span) {
	t.Helper()
	r := tracetest.New()
	remote, _ := kernel.TraceContextOf(traced("a=1"))
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, remote)
	c := New(Options{Tracer: r})
	t.Cleanup(c.Close)
	return c, r, ctx, root
}

// splitSpans is the one client span and its upstream.request spans, in the order of their end; it
// fails when a request ended after the operation or is no child of it.
func splitSpans(t *testing.T, r *tracetest.Recorder) (tracetest.Span, []tracetest.Span) {
	t.Helper()
	spans := r.Spans()
	if len(spans) == 0 {
		t.Fatal("no spans")
	}
	op, reqs := spans[len(spans)-1], spans[:len(spans)-1]
	if op.Kind != kernel.SpanClient {
		t.Fatalf("the last span is not the operation's: %+v", spans)
	}
	for _, s := range reqs {
		if s.Name != "upstream.request" || s.ParentID != op.SpanID || s.Kind != kernel.SpanInternal {
			t.Fatalf("request span %+v of %+v", s, op)
		}
	}
	return op, reqs
}

func opAttrs(t *testing.T, f *fake, version string) map[string]any {
	t.Helper()
	u, err := url.Parse(f.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.ParseInt(u.Port(), 10, 64)
	out := map[string]any{"server.address": u.Hostname(), "server.port": port}
	if version != "" {
		out["mcp.protocol.version"] = version
	}
	return out
}

// told is a request span as "method status error".
func told(reqs []tracetest.Span) []string {
	out := make([]string, 0, len(reqs))
	for _, s := range reqs {
		line := fmt.Sprint(s.Attrs["mcp.method.name"])
		if st, ok := s.Attrs["http.response.status_code"]; ok {
			line += fmt.Sprintf(" %d", st)
		}
		if s.ErrorType != "" {
			line += " " + s.ErrorType
		}
		out = append(out, line)
	}
	return out
}

func wantOp(t *testing.T, op tracetest.Span, name, errorType string, attrs map[string]any) {
	t.Helper()
	if op.Name != name || op.ErrorType != errorType || !reflect.DeepEqual(op.Attrs, attrs) {
		t.Errorf("operation span %+v\nwant %q, error.type %q, %v", op, name, errorType, attrs)
	}
}

func wantTold(t *testing.T, reqs []tracetest.Span, want ...string) {
	t.Helper()
	if got := told(reqs); !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
}

func TestCallToolSpanModern(t *testing.T) {
	c, r, ctx, root := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	tg := target(f, func(tg *kernel.UpstreamTarget) {
		tg.URL = strings.Replace(f.srv.URL, "http://", "http://user-marker:pw-marker@", 1) + "/path-marker?q=query-marker"
	})
	if _, err := c.CallTool(ctx, tg, kernel.UpstreamCall{Name: "echo", Arguments: json.RawMessage(`{"x":"arg-marker"}`)}); err != nil {
		t.Fatal(err)
	}
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tools/call echo", "", opAttrs(t, f, "2026-07-28"))
	if op.ParentID != root.Context().SpanID() {
		t.Errorf("parent %q", op.ParentID)
	}
	wantTold(t, reqs, "server/discover 200", "tools/call 200")
	if dump := fmt.Sprintf("%+v", r.Spans()); strings.Contains(dump, "marker") {
		t.Errorf("private data in the spans: %s", dump)
	}

	// Every request carries the operation's span, not a request's own, and the agent's tracestate.
	for _, q := range f.requests() {
		tp := q.Header.Get("traceparent")
		tc, ok := kernel.ParseTraceContext(tp, "")
		if !ok || tc.SpanID() != op.SpanID || tc.TraceID() != op.TraceID || q.Header.Get("tracestate") != "a=1" {
			t.Errorf("%s: traceparent %q, tracestate %q, span %s", q.RPC, tp, q.Header.Get("tracestate"), op.SpanID)
		}
		meta, _ := paramsOf(t, q)["_meta"].(map[string]any)
		if meta["traceparent"] != tp || meta["tracestate"] != "a=1" {
			t.Errorf("%s: _meta %v", q.RPC, meta)
		}
	}
}

func TestCallToolSpanLegacy(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.sse, c.protocol = true, "2025-06-18" })
	if _, err := c.CallTool(ctx, target(f), kernel.UpstreamCall{Name: "echo"}); err != nil {
		t.Fatal(err)
	}
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tools/call echo", "", opAttrs(t, f, "2025-06-18"))
	// The refused probe is a failed request of an operation that went well.
	wantTold(t, reqs, "server/discover 400 transport", "initialize 200", "tools/call 200")
	for _, q := range f.requests() {
		if tc, _ := kernel.ParseTraceContext(q.Header.Get("traceparent"), ""); tc.SpanID() != op.SpanID {
			t.Errorf("%s: traceparent %q", q.RPC, q.Header.Get("traceparent"))
		}
	}
}

// A stored modern era that turned legacy: the refused call, the re-probe and the call itself.
func TestCallToolSpanShowsTheReprobe(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.session, c.requireSession, c.tsNotInitialized = "s-marker", true, true })
	if _, err := c.CallTool(ctx, modernTarget(f), kernel.UpstreamCall{Name: "echo"}); err != nil {
		t.Fatal(err)
	}
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tools/call echo", "", opAttrs(t, f, protocolVersion))
	wantTold(t, reqs, "tools/call 400 rejected", "server/discover 400 transport", "initialize 200", "tools/call 200")
}

func TestCallToolSpanFailures(t *testing.T) {
	const modern = "2026-07-28"
	for name, c := range map[string]struct {
		set     func(*cfg)
		target  func(*kernel.UpstreamTarget)
		want    kernel.UpstreamErrorKind
		version string
		req     string
	}{
		"unauthorized": {
			set:  func(c *cfg) { c.failOn, c.failStatus = "tools/call", 401 },
			want: kernel.UpstreamUnauthorized, req: "tools/call 401 unauthorized",
		},
		"timeout": {
			set:    func(c *cfg) { c.delay = 5 * time.Second },
			target: func(tg *kernel.UpstreamTarget) { tg.Timeout = 50 * time.Millisecond },
			want:   kernel.UpstreamTimeout, req: "tools/call timeout",
		},
		"too large": {
			set:    func(c *cfg) { c.hugeBody = 4 * mib },
			target: func(tg *kernel.UpstreamTarget) { tg.MaxResponseBytes = 64 << 10 },
			want:   kernel.UpstreamTooLarge, req: "tools/call 200 too_large",
		},
		"server error": {
			set:  func(c *cfg) { c.failOn, c.failStatus, c.failBody = "tools/call", 503, "body-marker" },
			want: kernel.UpstreamTransport, req: "tools/call 503 transport",
		},
		"redirect": {
			set:  func(c *cfg) { c.redirectTo = "http://redirect-marker.invalid/" },
			want: kernel.UpstreamTransport, req: "tools/call 307 transport",
		},
		"no answer": {
			set:  func(c *cfg) { c.drop = true },
			want: kernel.UpstreamTransport, req: "tools/call transport",
		},
		"rejected": {
			set:  func(c *cfg) { c.rpcErr = &rpcErr{-32602, "message-marker"} },
			want: kernel.UpstreamRejected, version: modern, req: "tools/call 200 rejected",
		},
	} {
		t.Run(name, func(t *testing.T) {
			cl, r, ctx, _ := spanWorld(t)
			f := newFake(t)
			f.set(func(cf *cfg) { cf.modern = true; c.set(cf) })
			tg := modernTarget(f)
			if c.target != nil {
				c.target(&tg)
			}
			_, err := cl.CallTool(ctx, tg, kernel.UpstreamCall{Name: "echo"})
			if got := kindOf(t, err).Kind; got != c.want {
				t.Fatalf("kind %q", got)
			}
			op, reqs := splitSpans(t, r)
			wantOp(t, op, "tools/call echo", string(c.want), opAttrs(t, f, c.version))
			wantTold(t, reqs, c.req)
			if dump := fmt.Sprintf("%+v", r.Spans()); strings.Contains(dump, "marker") {
				t.Errorf("upstream text in the spans: %s", dump)
			}
		})
	}
}

// The caller's own end is "cancelled", a deadline of the caller's included, never a timeout of the
// upstream's.
func TestCallToolSpanOfACancelledCall(t *testing.T) {
	for name, end := range map[string]func(context.Context) (context.Context, context.CancelFunc){
		"cancelled": func(ctx context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(50*time.Millisecond, cancel)
			return ctx, cancel
		},
		"the caller's deadline": func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithTimeout(ctx, 50*time.Millisecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, r, ctx, _ := spanWorld(t)
			f := newFake(t)
			f.set(func(c *cfg) { c.modern, c.delay = true, 5*time.Second })
			ctx, cancel := end(ctx)
			defer cancel()
			if _, err := c.CallTool(ctx, modernTarget(f), kernel.UpstreamCall{Name: "echo"}); err == nil {
				t.Fatal("no error")
			}
			op, reqs := splitSpans(t, r)
			wantOp(t, op, "tools/call echo", "cancelled", opAttrs(t, f, ""))
			wantTold(t, reqs, "tools/call cancelled")
		})
	}
	t.Run("before it began", func(t *testing.T) {
		c, r, ctx, _ := spanWorld(t)
		f := newFake(t)
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := c.CallTool(ctx, modernTarget(f), kernel.UpstreamCall{Name: "echo"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		op, reqs := splitSpans(t, r)
		wantOp(t, op, "tools/call echo", "cancelled", opAttrs(t, f, ""))
		wantTold(t, reqs)
	})
}

// The operation's span ends only after the answer's body was drained (waitBodies).
func TestCallToolSpanCoversTheDraining(t *testing.T) {
	r := tracetest.New()
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	defer root.End()
	f := newFake(t)
	f.set(func(c *cfg) { c.modern, c.sse, c.tail = true, true, 2*time.Second })
	tr := &endTimes{Recorder: r, at: map[string]time.Time{}}
	c := New(Options{Tracer: tr})
	defer c.Close()
	if _, err := c.CallTool(ctx, modernTarget(f), kernel.UpstreamCall{Name: "echo"}); err != nil {
		t.Fatal(err)
	}
	if d := tr.at["tools/call echo"].Sub(tr.at["upstream.request"]); d < drainWait {
		t.Errorf("the operation's span ended %v after its request, want the drain of %v inside it", d, drainWait)
	}
}

// endTimes notes when each span ended, by name. One operation at a time.
type endTimes struct {
	*tracetest.Recorder
	at map[string]time.Time
}

func (e *endTimes) Start(ctx context.Context, name string, kind kernel.SpanKind, attrs ...kernel.SpanAttr) (context.Context, kernel.Span) {
	ctx, s := e.Recorder.Start(ctx, name, kind, attrs...)
	return ctx, timedSpan{s, func() { e.at[name] = time.Now() }}
}

type timedSpan struct {
	kernel.Span
	ended func()
}

func (s timedSpan) End() { s.ended(); s.Span.End() }

func TestTaskRequestSpan(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := c.TaskRequest(ctx, modernTarget(f), kernel.TaskMethodGet, json.RawMessage(`{"taskId":"task-marker"}`), nil); err != nil {
		t.Fatal(err)
	}
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tasks/get", "", opAttrs(t, f, "2026-07-28"))
	wantTold(t, reqs, "tasks/get 200")
	if dump := fmt.Sprintf("%+v", r.Spans()); strings.Contains(dump, "marker") {
		t.Errorf("the task id is in the spans: %s", dump)
	}
}

// A task request to an upstream known as legacy sends nothing: no version was spoken.
func TestTaskRequestSpanToALegacyUpstream(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TaskRequest(ctx, target(f), kernel.TaskMethodGet, json.RawMessage(`{"taskId":"1"}`), nil); err == nil {
		t.Fatal("no error")
	}
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tasks/get", "transport", opAttrs(t, f, ""))
	wantTold(t, reqs)
}

func TestListToolsSpan(t *testing.T) {
	for _, modern := range []bool{true, false} {
		t.Run(fmt.Sprintf("modern %v", modern), func(t *testing.T) {
			c, r, ctx, _ := spanWorld(t)
			f := newFake(t)
			f.set(func(c *cfg) { c.modern, c.tools, c.pageSize = modern, rawTools(3), 2 })
			if _, err := c.ListTools(ctx, target(f)); err != nil {
				t.Fatal(err)
			}
			op, reqs := splitSpans(t, r)
			version, want := "2026-07-28", []string{"server/discover 200", "tools/list 200", "tools/list 200"}
			if !modern {
				version, want = protocolVersion, []string{"server/discover 400 transport", "initialize 200", "tools/list 200", "tools/list 200"}
			}
			wantOp(t, op, "tools/list", "", opAttrs(t, f, version))
			wantTold(t, reqs, want...)
			for _, q := range f.requests() {
				if tc, _ := kernel.ParseTraceContext(q.Header.Get("traceparent"), ""); tc.SpanID() != op.SpanID {
					t.Errorf("%s: traceparent %q, want the span of tools/list", q.RPC, q.Header.Get("traceparent"))
				}
				if _, sent := q.Header["Tracestate"]; sent || strings.Contains(string(q.Body), "tracestate") {
					t.Errorf("%s: the caller's tracestate was sent: %v %s", q.RPC, q.Header["Tracestate"], q.Body)
				}
				if meta, _ := paramsOf(t, q)["_meta"].(map[string]any); modern && meta["traceparent"] != q.Header.Get("traceparent") {
					t.Errorf("%s: _meta %v", q.RPC, meta)
				}
			}
			// A call in the same context still carries it.
			listed := len(f.requests())
			if _, err := c.CallTool(ctx, target(f), kernel.UpstreamCall{Name: "echo"}); err != nil {
				t.Fatal(err)
			}
			for _, q := range f.requests()[listed:] {
				if q.HTTP == "POST" && q.Header.Get("tracestate") != "a=1" {
					t.Errorf("%s of a call: tracestate %q", q.RPC, q.Header.Get("tracestate"))
				}
			}
		})
	}
}

// With a tracer and no active span nothing is recorded and the requests are those of tracing off.
func TestNoActiveSpanGivesNoSpans(t *testing.T) {
	r := tracetest.New()
	c := New(Options{Tracer: r})
	defer c.Close()
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := c.ListTools(traced("a=1"), target(f)); err != nil {
		t.Fatal(err)
	}
	listed := len(f.requests())
	if _, err := c.CallTool(traced("a=1"), target(f), kernel.UpstreamCall{Name: "echo"}); err != nil {
		t.Fatal(err)
	}
	for i, q := range f.requests() {
		want := tracedParent
		if i < listed {
			want = ""
		}
		if got := q.Header.Get("traceparent"); got != want {
			t.Errorf("%s: traceparent %q, want %q", q.RPC, got, want)
		}
	}
	if got := r.Spans(); len(got) != 0 {
		t.Errorf("spans %+v", got)
	}
}

func TestServerAttrs(t *testing.T) {
	for raw, want := range map[string]map[string]any{
		"https://mcp.example.com/a?b=c": {"server.address": "mcp.example.com", "server.port": int64(443)},
		"http://u:p@mcp.example.com/":   {"server.address": "mcp.example.com", "server.port": int64(80)},
		"http://[2001:db8::1]:8080/mcp": {"server.address": "2001:db8::1", "server.port": int64(8080)},
		"ftp://mcp.example.com/":        {},
		"http://%zz/":                   {},
		"":                              {},
	} {
		got := map[string]any{}
		for _, a := range serverAttrs(raw) {
			got[a.Key()] = a.Value()
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", raw, got, want)
		}
	}
}

// A panic inside an operation passes through and leaves no span open.
func TestAPanicEndsTheSpan(t *testing.T) {
	c, r, ctx, _ := spanWorld(t)
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_, _ = c.run(ctx, "tools/list", target(f), eraUnknown, false, func(*session) error { panic("marker") })
	}()
	op, reqs := splitSpans(t, r)
	wantOp(t, op, "tools/list", "panic", opAttrs(t, f, ""))
	wantTold(t, reqs, "server/discover 200")
}
