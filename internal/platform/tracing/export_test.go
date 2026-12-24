package tracing

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// New replaces OpenTelemetry's process-wide error handler, so no test of this package is parallel.

// patience bounds waits that end early when all is well.
const patience = 30 * time.Second

// noPauses are the retry pauses of a test: three attempts at once.
var noPauses = []time.Duration{0, 0}

type received struct {
	method string
	header http.Header
	body   []byte
}

// collector is a fake OTLP receiver; answer (nil: 200) writes the answer to the n-th request.
type collector struct {
	*httptest.Server
	mu       sync.Mutex
	requests []received
}

func newCollector(t *testing.T, answer func(w http.ResponseWriter, n int)) *collector {
	t.Helper()
	c := &collector{}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.requests = append(c.requests, received{r.Method, r.Header.Clone(), body})
		n := len(c.requests)
		c.mu.Unlock()
		if answer != nil {
			answer(w, n)
		}
	}))
	t.Cleanup(c.Close)
	return c
}

// newHangingCollector never answers before the test ends.
func newHangingCollector(t *testing.T) *collector {
	t.Helper()
	release := make(chan struct{})
	c := newCollector(t, func(http.ResponseWriter, int) { <-release })
	t.Cleanup(func() { close(release) }) // before the server's Close, which waits for the handlers
	return c
}

func (c *collector) got() []received {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]received(nil), c.requests...)
}

// export decodes one request's body.
func (r received) export(t *testing.T) *tracepb.TracesData {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(r.body))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	var data tracepb.TracesData
	if err := proto.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return &data
}

// logBuffer is a log the exporter's goroutine may write while the test reads it.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func options(endpoint string, log io.Writer) Options {
	return Options{
		Endpoint: endpoint, ServiceName: "gateway", Version: "9.8.7", Instance: "replica-1",
		Sampler: "parentbased_always_on", SamplerRatio: 1,
		Logger: slog.New(slog.NewJSONHandler(log, nil)),
	}
}

func provider(t *testing.T, o Options, pauses []time.Duration) *Provider {
	t.Helper()
	p, err := newProvider(o, pauses)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

func openAndEnd(p *Provider, spans int) {
	for range spans {
		_, s := p.Tracer().StartRoot(context.Background(), "span", kernel.SpanInternal, kernel.TraceContext{})
		s.End()
	}
}

// flush exports what has ended and returns the export's error.
func flush(p *Provider) error {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	return p.sdk.ForceFlush(ctx)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting: %s", what)
		}
	}
}

// codeOf is the reason of a failed export, "" for none.
func codeOf(err error) string {
	var failure *exportError
	if errors.As(err, &failure) {
		return failure.reason
	}
	return ""
}

func text(attrs []*commonpb.KeyValue, key string) string {
	for _, a := range attrs {
		if a.GetKey() == key {
			return a.GetValue().GetStringValue()
		}
	}
	return ""
}

func TestExportSendsGzippedProtobuf(t *testing.T) {
	c := newCollector(t, nil)
	o := options(c.URL+"/v1/traces", io.Discard)
	o.Headers = []Header{
		{Name: "X-Api-Key", Value: kernel.NewSecret("fake-key")},
		{Name: "Content-Type", Value: kernel.NewSecret("text/plain")}, // cannot break the format
	}
	o.Attributes = map[string]string{"deployment.environment.name": "test", "service.name": "ignored"}
	p := provider(t, o, noPauses)
	openAndEnd(p, 1)
	if err := flush(p); err != nil {
		t.Fatal(err)
	}

	got := c.got()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	r := got[0]
	if r.method != http.MethodPost || r.header.Get("Content-Type") != "application/x-protobuf" || r.header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("%s, type %q, encoding %q", r.method, r.header.Get("Content-Type"), r.header.Get("Content-Encoding"))
	}
	if r.header.Get("X-Api-Key") != "fake-key" {
		t.Fatal("the configured header is missing")
	}
	rs := r.export(t).GetResourceSpans()
	if len(rs) != 1 || len(rs[0].GetScopeSpans()) != 1 || len(rs[0].GetScopeSpans()[0].GetSpans()) != 1 {
		t.Fatalf("export %v", rs)
	}
	if name := rs[0].GetScopeSpans()[0].GetSpans()[0].GetName(); name != "span" {
		t.Fatalf("span %q", name)
	}
	for key, want := range map[string]string{
		"service.name": "gateway", "service.version": "9.8.7", "service.instance.id": "replica-1", "deployment.environment.name": "test",
	} {
		if v := text(rs[0].GetResource().GetAttributes(), key); v != want {
			t.Errorf("%s = %q, want %q", key, v, want)
		}
	}
}

func TestExportRetriesOnlyTemporaryAnswers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []int // the last one repeats
		requests int
		code     string // "": exported
	}{
		{"503 then 200", []int{503, 200}, 2, ""},
		{"429 then 200", []int{429, 200}, 2, ""},
		{"502 and 504 then 200", []int{502, 504, 200}, 3, ""},
		{"three attempts at most", []int{503}, 3, "http_503"},
		{"400", []int{400}, 1, "http_400"},
		{"401", []int{401}, 1, "http_401"},
		{"500", []int{500}, 1, "http_500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCollector(t, func(w http.ResponseWriter, n int) { w.WriteHeader(tc.statuses[min(n, len(tc.statuses))-1]) })
			p := provider(t, options(c.URL, io.Discard), noPauses)
			openAndEnd(p, 1)
			if code := codeOf(flush(p)); code != tc.code {
				t.Errorf("code %q, want %q", code, tc.code)
			}
			got := c.got()
			if len(got) != tc.requests {
				t.Fatalf("%d requests, want %d", len(got), tc.requests)
			}
			for _, r := range got {
				if !bytes.Equal(r.body, got[0].body) || len(r.body) == 0 {
					t.Fatal("a retry sent another body")
				}
			}
		})
	}
}

func TestExportRetriesANetworkError(t *testing.T) {
	c := newCollector(t, func(_ http.ResponseWriter, n int) {
		if n == 1 {
			panic(http.ErrAbortHandler) // drops the connection
		}
	})
	p := provider(t, options(c.URL, io.Discard), noPauses)
	openAndEnd(p, 1)
	if err := flush(p); err != nil {
		t.Fatal(err)
	}
	if n := len(c.got()); n != 2 {
		t.Fatalf("%d requests", n)
	}

	gone := httptest.NewServer(nil)
	gone.Close()
	p = provider(t, options(gone.URL, io.Discard), noPauses)
	openAndEnd(p, 1)
	if code := codeOf(flush(p)); code != "network" {
		t.Fatalf("code %q", code)
	}
}

func TestExportHonoursRetryAfter(t *testing.T) {
	c := newCollector(t, func(w http.ResponseWriter, n int) {
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	p := provider(t, options(c.URL, io.Discard), []time.Duration{time.Hour, time.Hour})
	openAndEnd(p, 1)
	if err := flush(p); err != nil {
		t.Fatal(err)
	}

	for header, want := range map[string]time.Duration{
		"": time.Second, "soon": time.Second, "3": 3 * time.Second, "-1": 0, "86400": 5 * time.Second,
		"Fri, 01 Jan 2100 00:00:00 GMT": 5 * time.Second, "Sat, 01 Jan 2000 00:00:00 GMT": 0,
	} {
		if got := pauseFor(header, time.Second); got != want {
			t.Errorf("Retry-After %q: %v, want %v", header, got, want)
		}
	}
}

func TestExportDoesNotFollowRedirects(t *testing.T) {
	target := newCollector(t, nil)
	c := newCollector(t, func(w http.ResponseWriter, _ int) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	o := options(c.URL, io.Discard)
	o.Headers = []Header{{Name: "X-Api-Key", Value: kernel.NewSecret("fake-key")}}
	p := provider(t, o, noPauses)
	openAndEnd(p, 1)
	if code := codeOf(flush(p)); code != "http_307" {
		t.Fatalf("code %q", code)
	}
	if len(c.got()) != 1 || len(target.got()) != 0 {
		t.Fatalf("%d requests, %d at the redirect's target", len(c.got()), len(target.got()))
	}
}

func TestExportIgnoresProxyVariables(t *testing.T) {
	proxy := newCollector(t, nil)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	// Not a loopback address: Go never sends those through a proxy.
	const endpoint = "http://collector.invalid/v1/traces"
	p := provider(t, options(endpoint, io.Discard), noPauses)
	openAndEnd(p, 1)
	if err := flush(p); err == nil {
		t.Fatal("exported to a host that does not exist")
	}
	if n := len(proxy.got()); n != 0 {
		t.Fatalf("%d requests went to the proxy", n)
	}

	// The control: the variables were in effect. Go reads them once in a process, so with -count
	// only the first run judges the exporter.
	req, err := http.NewRequest(http.MethodPost, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := http.ProxyFromEnvironment(req); err != nil || u == nil {
		t.Fatalf("no proxy for the endpoint: %v, %v", u, err)
	}
}

func TestExportFailureIsLoggedOncePerMinute(t *testing.T) {
	c := newCollector(t, func(w http.ResponseWriter, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "body-of-the-answer")
	})
	var log logBuffer
	o := options(c.URL+"/secret-path", &log)
	o.Headers = []Header{{Name: "X-Api-Key", Value: kernel.NewSecret("fake-key")}}
	p := provider(t, o, noPauses)
	for i := range 5 {
		openAndEnd(p, maxBatch) // a full batch is exported at once
		eventually(t, "the collector's request", func() bool { return len(c.got()) > i })
	}
	_ = p.Shutdown(context.Background())

	out := log.String()
	if strings.Count(out, "\n") != 1 || strings.Count(out, `"msg":"tracing: spans not exported"`) != 1 || !strings.Contains(out, `"code":"http_401"`) {
		t.Fatalf("want one record with the code, got %s", out)
	}
	for _, leak := range []string{strings.TrimPrefix(c.URL, "http://"), "secret-path", "X-Api-Key", "fake-key", "body-of-the-answer"} {
		if strings.Contains(out, leak) {
			t.Error("the record names the address, a header or the answer")
		}
	}
}

func TestErrorLogWritesAgainAfterAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log logBuffer
		h := &errorLog{log: slog.New(slog.NewJSONHandler(&log, nil))}
		count := func() int { return strings.Count(log.String(), "\n") }
		h.Handle(&exportError{reason: "network"}) // the client's own record
		if n := count(); n != 0 {
			t.Fatalf("%d records of an error the client logs", n)
		}
		h.write("a failure", "network")
		time.Sleep(time.Minute - time.Second)
		h.write("a failure", "network")
		if n := count(); n != 1 {
			t.Fatalf("%d records within a minute", n)
		}
		time.Sleep(time.Second)
		h.Handle(io.ErrUnexpectedEOF)
		if out := log.String(); count() != 2 || !strings.Contains(out, "tracing: OpenTelemetry error") || strings.Contains(out, io.ErrUnexpectedEOF.Error()) {
			t.Fatalf("log %s", out)
		}
	})
}

func TestShutdownIsBoundedWhenTheCollectorHangs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		collector func(t *testing.T) *collector
		code      string
	}{
		{"a request without an answer", newHangingCollector, "timeout"},
		{"a retry pause", func(t *testing.T) *collector {
			return newCollector(t, func(w http.ResponseWriter, _ int) { w.WriteHeader(http.StatusServiceUnavailable) })
		}, "http_503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log logBuffer
			p := provider(t, options(tc.collector(t).URL, &log), []time.Duration{time.Hour, time.Hour})
			openAndEnd(p, 1)
			start := time.Now()
			err := p.Shutdown(context.Background())
			if took := time.Since(start); err != nil || took >= 3*time.Second {
				t.Fatalf("shutdown took %v, error %v", took, err)
			}
			// The export itself ends too: no goroutine stays behind.
			eventually(t, "the end of the export", func() bool { return strings.Contains(log.String(), `"code":"`+tc.code+`"`) })
			if took := time.Since(start); took >= requestTimeout {
				t.Fatalf("the export went on for %v, until its own timeout", took)
			}
			if err := p.Shutdown(context.Background()); err != nil {
				t.Fatalf("a second shutdown: %v", err)
			}
		})
	}
}

func TestShutdownFlushes(t *testing.T) {
	c := newCollector(t, nil)
	p := provider(t, options(c.URL, io.Discard), noPauses)
	openAndEnd(p, 1)
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(c.got()); n != 1 {
		t.Fatalf("%d exports", n)
	}
}

func TestSpanStartNeverBlocksOnAFullQueue(t *testing.T) {
	c := newHangingCollector(t)
	p := provider(t, options(c.URL, io.Discard), noPauses)
	openAndEnd(p, maxBatch)
	eventually(t, "the export that hangs", func() bool { return len(c.got()) == 1 })
	start := time.Now()
	openAndEnd(p, 10_000)
	if took := time.Since(start); took >= time.Second {
		t.Fatalf("10,000 spans took %v", took)
	}
}

func TestNewLeavesTheGlobalProviderAlone(t *testing.T) {
	provider(t, options("http://127.0.0.1:1", io.Discard), noPauses)
	_, s := otel.Tracer("a library").Start(context.Background(), "span")
	if s.SpanContext().IsValid() || s.IsRecording() {
		t.Fatal("a library that uses the global provider opens spans")
	}
	if fields := otel.GetTextMapPropagator().Fields(); len(fields) != 0 {
		t.Fatalf("a global propagator: %v", fields)
	}
}

func TestNewRefusesBadOptions(t *testing.T) {
	for name, change := range map[string]func(*Options){
		"sampler":  func(o *Options) { o.Sampler = "sometimes" },
		"endpoint": func(o *Options) { o.Endpoint = "http://user:fake-password@host:port" },
	} {
		o := options("http://127.0.0.1:1", io.Discard)
		change(&o)
		p, err := New(o)
		if err == nil || p != nil {
			t.Fatalf("%s accepted", name)
		}
		if strings.Contains(err.Error(), "fake-password") {
			t.Fatal("the error quotes the endpoint")
		}
	}
}
