//go:build integration

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/outbox"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// traceSink is a collector that keeps the decompressed bodies. Names and values are plain bytes in
// protobuf, so they are searched as they are: only internal/platform/tracing may decode them.
type traceSink struct {
	url  string
	mu   sync.Mutex
	body bytes.Buffer
	// unauthorised is set by a request without the configured header.
	unauthorised bool
}

func newTraceSink(t *testing.T) *traceSink {
	t.Helper()
	s := &traceSink{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Errorf("body: %v", err)
			return
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			t.Errorf("body: %v", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.body.Write(raw)
		s.unauthorised = s.unauthorised || r.Header.Get("Authorization") != "fake-export-token"
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *traceSink) has(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Contains(s.body.String(), text)
}

func tracedConfig(url, endpoint string, key []byte) config.Config {
	cfg := baseConfig(url, key)
	cfg.Tracing = config.Tracing{
		Endpoint: endpoint + "/private/v1/traces?tenant=fake-tenant", ServiceName: "mcp-registry",
		Headers: []config.TracingHeader{{Name: "authorization", Value: config.NewSecret("fake-export-token")}},
		Sampler: "always_on", SamplerRatio: 1,
	}
	return cfg
}

// querySpan does what a call of a module does: a query under a span of its own.
func querySpan(t *testing.T, rt Runtime, name string) {
	ctx, span := rt.Tracer.StartRoot(context.Background(), name, kernel.SpanInternal, kernel.TraceContext{})
	defer span.End()
	if _, err := rt.Pool.Exec(ctx, "select 1"); err != nil {
		t.Errorf("query: %v", err)
	}
}

// withModule makes o run one module built from the runtime.
func withModule(build func(Runtime) Module) func(*Options) {
	return func(o *Options) {
		o.modules = func(rt Runtime) []Module { return []Module{build(rt)} }
	}
}

// spanOnClose is a module whose closer opens a span: what a call that ends during the stop does.
func spanOnClose(t *testing.T) func(*Options) {
	return withModule(func(rt Runtime) Module {
		return Module{Closers: []func(context.Context) error{func(context.Context) error {
			querySpan(t, rt, "span-of-the-stop")
			return nil
		}}}
	})
}

func assertExported(t *testing.T, sink *traceSink) {
	t.Helper()
	sink.mu.Lock()
	unauthorised := sink.unauthorised
	sink.mu.Unlock()
	if unauthorised {
		t.Error("a request without the configured header")
	}
	for _, name := range []string{"span-of-the-stop", "db.acquire", "SELECT"} {
		if !sink.has(name) {
			t.Errorf("span %s was not exported", name)
		}
	}
}

func TestWithoutAnEndpointNothingIsTraced(t *testing.T) {
	var rt Runtime
	in := startInstance(t, baseConfig(pgtest.StartURL(t), newKey(t)), withModule(func(r Runtime) Module {
		rt = r
		return Module{}
	}))
	if rt.Tracer != kernel.NoTracer {
		t.Errorf("tracer %T", rt.Tracer)
	}
	if tr := rt.Pool.Config().ConnConfig.Tracer; tr != nil {
		t.Errorf("pgx has a tracer: %T", tr)
	}
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := in.logs.find(t, "tracing enabled"); len(got) != 0 {
		t.Errorf("records %v", got)
	}
}

func TestTracingExportsTheSpansOfTheStop(t *testing.T) {
	sink := newTraceSink(t)
	in := startInstance(t, tracedConfig(pgtest.StartURL(t), sink.url, newKey(t)), spanOnClose(t))

	u, err := url.Parse(sink.url)
	if err != nil {
		t.Fatal(err)
	}
	records := in.logs.find(t, "tracing enabled")
	if len(records) != 1 || records[0]["endpointHost"] != u.Host || records[0]["sampler"] != "always_on" {
		t.Fatalf("records %v", records)
	}
	for _, secret := range []string{"/private", "fake-tenant", "fake-export-token"} {
		if strings.Contains(in.logs.String(), secret) {
			t.Errorf("the log carries %q", secret)
		}
	}

	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	assertExported(t, sink)
	instance, _ := in.logs.find(t, "starting")[0]["instance"].(string)
	if instance == "" || !sink.has(instance) {
		t.Errorf("the instance %q is not in the export", instance)
	}
}

// A closer that used up the shutdown's limit must not cost the spans.
func TestTracingExportsAfterASlowCloser(t *testing.T) {
	sink := newTraceSink(t)
	in := startInstance(t, tracedConfig(pgtest.StartURL(t), sink.url, newKey(t)), func(o *Options) {
		o.shutdownTimeout = 500 * time.Millisecond
		withModule(func(rt Runtime) Module {
			return Module{Closers: []func(context.Context) error{func(ctx context.Context) error {
				<-ctx.Done()
				querySpan(t, rt, "span-of-the-stop")
				return nil
			}}}
		})(o)
	})
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	assertExported(t, sink)
}

func TestTracingExportsWhenTheStartIsStopped(t *testing.T) {
	sink := newTraceSink(t)
	ready := make(chan struct{})
	in := launch(t, tracedConfig(pgtest.StartURL(t), sink.url, newKey(t)), withModule(func(rt Runtime) Module {
		return Module{BeforeServing: func(ctx context.Context) {
			querySpan(t, rt, "span-of-the-stop")
			close(ready)
			<-ctx.Done()
		}}
	}))
	await(t, ready, "BeforeServing")
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	assertExported(t, sink)
}

func TestTracingExportsWhenThePortCannotBeOpened(t *testing.T) {
	sink := newTraceSink(t)
	busy, err := net.Listen("tcp", "0.0.0.0:0") //nolint:gosec // G102: the server binds every interface; the port in use must match it
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = busy.Close() })
	cfg := tracedConfig(pgtest.StartURL(t), sink.url, newKey(t))
	cfg.Port = busy.Addr().(*net.TCPAddr).Port
	in := launch(t, cfg, spanOnClose(t))
	if code := in.exit(); code != 1 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	assertExported(t, sink)
}

func TestACollectorThatIsAwayDoesNotChangeTheExitCode(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	in := startInstance(t, tracedConfig(pgtest.StartURL(t), gone.URL, newKey(t)), spanOnClose(t))
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
}

// recordInSpan is a module that logs once, inside a span, before the port opens. The span is made
// by hand, so that the context has one also with tracing off.
func recordInSpan(span kernel.TraceContext) func(*Options) {
	return withModule(func(rt Runtime) Module {
		return Module{BeforeServing: func(ctx context.Context) {
			rt.Logger.InfoContext(kernel.WithActiveSpan(ctx, span), "record in a span")
		}}
	})
}

// The records of a span carry its ids with tracing on; with tracing off the logger is not wrapped.
func TestRecordsNameTheirSpanOnlyWithTracing(t *testing.T) {
	span := kernel.TraceContext{Traceparent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"}
	url, key := pgtest.StartURL(t), newKey(t)
	for name, c := range map[string]struct {
		cfg         config.Config
		trace, span any
	}{
		"on":  {tracedConfig(url, newTraceSink(t).url, key), span.TraceID(), span.SpanID()},
		"off": {baseConfig(url, key), nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			in := startInstance(t, c.cfg, recordInSpan(span))
			got := in.logs.find(t, "record in a span")
			if len(got) != 1 || got[0]["traceId"] != c.trace || got[0]["spanId"] != c.span {
				t.Errorf("records %v", got)
			}
			if code := in.stop("SIGTERM"); code != 0 {
				t.Fatalf("exit %d", code)
			}
		})
	}
}

// The composed server opens the spans of its routes and of /mcp, none for a probe or a static
// file, and exports nothing of a callback's query.
func TestTheServerTracesItsRoutes(t *testing.T) {
	sink := newTraceSink(t)
	in := startInstance(t, tracedConfig(pgtest.StartURL(t), sink.url, newKey(t)), realModules)
	const callback = "/api/connections/callback"
	for _, path := range []string{"/healthz", "/assets/app.js", callback + "?code=fake-code&state=fake-state", "/api/servers/private-slug", "/mcp"} {
		res, err := http.Get(in.base + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	for _, want := range []string{"GET " + callback, "GET /api/servers/{slug}", "GET /mcp", "mcp_registry.request_id"} {
		if !sink.has(want) {
			t.Errorf("%q was not exported", want)
		}
	}
	for _, never := range []string{"healthz", "assets", "fake-code", "fake-state", "private-slug"} {
		if sink.has(never) {
			t.Errorf("%q was exported", never)
		}
	}
	for _, r := range in.logs.find(t, "request") {
		path, _ := r["path"].(string)
		_, spanned := r["spanId"].(string)
		if want := path != "/healthz" && path != "/assets/app.js"; spanned != want || (r["traceId"] != nil) != want {
			t.Errorf("record %v", r)
		}
	}
}

// The composed server traces its background work.
func TestTheServerTracesItsBackgroundWork(t *testing.T) {
	sink := newTraceSink(t)
	ran := make(chan string, 10)
	work := func(name string) func(context.Context) error {
		return func(context.Context) error { ran <- name; return nil }
	}
	in := startInstance(t, tracedConfig(pgtest.StartURL(t), sink.url, newKey(t)), withModule(func(Runtime) Module {
		return Module{
			Handlers: map[string]outbox.Handler{"t": func(context.Context, map[string]any) error { return nil }},
			Sweeps:   []outbox.Sweep{{Every: time.Hour, Run: work("sweep")}},
			Jobs:     []scheduler.Job{{Name: "stub", Every: time.Hour, Run: work("job")}},
		}
	}))
	for range 2 {
		select {
		case <-ran:
		case <-time.After(30 * time.Second):
			t.Fatal("the job and the sweep did not both run")
		}
	}
	if code := in.stop("SIGTERM"); code != 0 {
		t.Fatalf("exit %d; log:\n%s", code, in.logs.String())
	}
	for _, want := range []string{"job stub", "outbox.sweep"} {
		if !sink.has(want) {
			t.Errorf("%q was not exported", want)
		}
	}
}
