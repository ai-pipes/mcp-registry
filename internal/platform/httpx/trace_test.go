package httpx_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

const (
	agentParent  = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	agentTraceID = "0af7651916cd43dd8448eb211c80319c"
	agentSpanID  = "b7ad6b7169203331"
)

// requestTo is a request whose escaped path is rawPath, as a connection would carry it.
func requestTo(method, rawPath string) *http.Request {
	r := httptest.NewRequest(method, "/x", nil)
	r.URL.Path, r.URL.RawPath = unescape(rawPath), rawPath
	return r
}

// Pattern names the registered path of the route that answers, for whatever the router serves.
func TestPatternIsTheRouteThatAnswers(t *testing.T) {
	paths := []struct{ method, path string }{
		{"GET", "/api/servers/{slug}"},
		{"GET", "/api/servers/{slug}/tools"},
		{"PUT", "/api/servers/{slug}/tools/{name}/hidden"},
		{"GET", "/api/servers/{slug}/{other}"},
		{"GET", "/api/x/{id}"},
		{"POST", "/api/x/new"},
		{"GET", "/api/tokens"},
		{"DELETE", "/api/tokens/{id}"},
		{"GET", "/api/connections/callback"},
		{"GET", "/healthy"},
	}
	var routes []httpx.Route
	for _, p := range paths {
		routes = append(routes, httpx.Route{
			Method: p.method, Path: p.path, Unguarded: p.path == "/api/connections/callback",
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("X-Route", p.path) }),
		})
	}
	rt := httpx.NewRouter(routes, []httpx.Prefix{
		{Path: "/api/tokens", Middleware: []httpx.Middleware{tag("tokens")}},
		{Path: "/api/connections", Middleware: []httpx.Middleware{tag("connections")}},
		{Path: "/api/connections/deep", Middleware: []httpx.Middleware{tag("deep")}},
	}, httpx.NotFound())
	for _, tc := range []struct{ method, path, want string }{
		{"GET", "/api/servers/gitea", "/api/servers/{slug}"},
		{"HEAD", "/api/servers/gitea", "/api/servers/{slug}"}, // served by GET
		{"GET", "/api/servers/a%2Fb", "/api/servers/{slug}"},  // an escaped slash stays in the segment
		{"GET", "/api/servers/a/tools", "/api/servers/{slug}/tools"},
		{"GET", "/api/servers/a/b", "/api/servers/{slug}/{other}"},
		{"PUT", "/api/servers/a/tools/b/hidden", "/api/servers/{slug}/tools/{name}/hidden"},
		{"GET", "/api/x/new", "/api/x/{id}"}, // the literal route is for POST only
		{"POST", "/api/x/new", "/api/x/new"},
		{"GET", "/healthy", "/healthy"},
		{"GET", "/api/tokens", "/api/tokens"},
		{"DELETE", "/api/tokens/t1", "/api/tokens/{id}"},
		{"GET", "/api/connections/callback", "/api/connections/callback"},
		// Nothing answers but the guards of the prefix.
		{"GET", "/api/tokens/t1", "/api/tokens/*"},
		{"PUT", "/api/tokens", "/api/tokens/*"},
		{"GET", "/api/tokens/", "/api/tokens/*"},
		{"GET", "/api/tokens/x/../y", "/api/tokens/*"},
		{"DELETE", "/api/tokens/%2e%2e", "/api/tokens/*"},
		{"POST", "/api/connections/callback", "/api/connections/*"},
		{"GET", "/api/connections/deep/x", "/api/connections/deep/*"}, // the innermost prefix
		// Neither a route nor a prefix.
		{"DELETE", "/api/servers/gitea", ""},
		{"GET", "/api/servers/%2e%2e", ""},
		{"GET", "/api%2Ftokens", ""},
		{"GET", "/api/tokensx", ""},
		{"GET", "//api/tokens", ""},
		{"GET", "/healthz", ""},
		{"GET", "/assets/app.js", ""},
		{"GET", "/", ""},
	} {
		r := requestTo(tc.method, tc.path)
		if got := rt.Pattern(r); got != tc.want {
			t.Errorf("%s %s: pattern %q, want %q", tc.method, tc.path, got, tc.want)
		}
		w := httptest.NewRecorder()
		rt.ServeHTTP(w, r)
		served, guarded := w.Header().Get("X-Route"), w.Header().Get("X-Trace") != ""
		switch prefix, only := strings.CutSuffix(tc.want, "/*"); {
		case tc.want == "" && (served != "" || guarded || w.Code != 404),
			only && (served != "" || !guarded || !strings.HasPrefix(tc.path, prefix)),
			tc.want != "" && !only && served != tc.want:
			t.Errorf("%s %s: pattern %q, but served by %q (guarded %v, status %d)", tc.method, tc.path, tc.want, served, guarded, w.Code)
		}
	}
}

// traced serves h as /api/servers/{slug} and as the OAuth callback, in production order: Trace
// follows RequestID, the refusals come after it.
func traced(tracer kernel.Tracer, logs io.Writer, h http.HandlerFunc, inner ...httpx.Middleware) http.Handler {
	rt := httpx.NewRouter([]httpx.Route{
		{Method: "GET", Path: "/api/servers/{slug}", Handler: h},
		{Method: "POST", Path: "/api/servers/{slug}", Handler: h},
		{Method: "GET", Path: "/api/connections/callback", Handler: h},
	}, []httpx.Prefix{{Path: "/api/tokens", Middleware: []httpx.Middleware{refuse(401)}}}, httpx.NotFound())
	return httpx.Chain(rt, append([]httpx.Middleware{httpx.RequestID(logging.New("info", logs)), httpx.Trace(tracer, rt.Pattern)}, inner...)...)
}

func serveOne(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func oneSpan(t *testing.T, rec *tracetest.Recorder) tracetest.Span {
	t.Helper()
	spans := rec.Spans()
	if len(spans) != 1 {
		t.Fatalf("%d spans: %+v", len(spans), spans)
	}
	return spans[0]
}

func TestTraceOpensTheSpanOfARoute(t *testing.T) {
	rec := tracetest.New()
	var active kernel.TraceContext
	h := traced(rec, io.Discard, func(w http.ResponseWriter, r *http.Request) {
		active, _ = kernel.ActiveSpanOf(r.Context())
		w.WriteHeader(201)
	})
	r := httptest.NewRequest("GET", "/api/servers/private-slug?q=private-query", nil)
	r.Header.Set("traceparent", agentParent)
	r.Header.Set("tracestate", "vendor=1")
	w := serveOne(h, r)

	s := oneSpan(t, rec)
	if s.Name != "GET /api/servers/{slug}" || s.Kind != kernel.SpanServer || s.ErrorType != "" {
		t.Errorf("span %+v", s)
	}
	want := map[string]any{
		"http.request.method": "GET", "http.route": "/api/servers/{slug}", "http.response.status_code": int64(201),
		"mcp_registry.request_id": w.Header().Get("X-Request-Id"),
	}
	if fmt.Sprint(s.Attrs) != fmt.Sprint(want) {
		t.Errorf("attributes %v, want %v", s.Attrs, want)
	}
	if s.TraceID != agentTraceID || s.ParentID != agentSpanID {
		t.Errorf("parent %s of trace %s", s.ParentID, s.TraceID)
	}
	if active.SpanID() != s.SpanID || active.Tracestate != "vendor=1" {
		t.Errorf("the handler's span is %+v", active)
	}
}

func TestTraceWithoutAValidTraceparentStartsATrace(t *testing.T) {
	rec := tracetest.New()
	h := traced(rec, io.Discard, func(http.ResponseWriter, *http.Request) {})
	r := httptest.NewRequest("GET", "/api/servers/a", nil)
	r.Header.Set("traceparent", "00-bad")
	serveOne(h, r)
	if s := oneSpan(t, rec); s.ParentID != "" || s.Attrs["http.response.status_code"] != int64(200) {
		t.Errorf("span %+v", s)
	}
}

// The refusals of the middleware further in are seen; what has no route has no span.
func TestTraceCoversRefusalsAndSkipsWhatHasNoRoute(t *testing.T) {
	ok := func(http.ResponseWriter, *http.Request) {}
	for _, tc := range []struct {
		method, path, name string
		status             int64
	}{
		{"POST", "/api/servers/a", "POST /api/servers/{slug}", 403}, // CSRF
		{"GET", "/api/tokens/private", "GET /api/tokens/*", 401},
		{"BREW", "/api/tokens/private", "_OTHER /api/tokens/*", 401},
	} {
		rec := tracetest.New()
		serveOne(traced(rec, io.Discard, ok, httpx.CSRF(publicURL)), httptest.NewRequest(tc.method, tc.path, nil))
		s := oneSpan(t, rec)
		method, _, _ := strings.Cut(tc.name, " ")
		if s.Name != tc.name || s.Attrs["http.response.status_code"] != tc.status || s.Attrs["http.request.method"] != method || s.ErrorType != "" {
			t.Errorf("%s %s: %+v", tc.method, tc.path, s)
		}
	}
	rec := tracetest.New()
	h := traced(rec, io.Discard, ok)
	for _, path := range []string{"/healthz", "/", "/assets/app.js", "/api/nothing"} {
		serveOne(h, httptest.NewRequest("GET", path, nil))
	}
	if got := rec.Spans(); len(got) != 0 {
		t.Errorf("spans %+v", got)
	}
}

func TestTraceMarksAServerErrorOnly(t *testing.T) {
	for status, want := range map[int]string{200: "", 302: "", 404: "", 499: "", 500: "500", 503: "503"} {
		rec := tracetest.New()
		serveOne(traced(rec, io.Discard, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }), httptest.NewRequest("GET", "/api/servers/a", nil))
		if s := oneSpan(t, rec); s.ErrorType != want || s.Attrs["http.response.status_code"] != int64(status) {
			t.Errorf("%d: %+v", status, s)
		}
	}
}

func TestTraceEndsTheSpanOfAPanicAndPassesItOn(t *testing.T) {
	rec, logs := tracetest.New(), &bytes.Buffer{}
	w := serveOne(traced(rec, logs, func(http.ResponseWriter, *http.Request) { panic(errors.New("private-text")) }), httptest.NewRequest("GET", "/api/servers/a", nil))
	if w.Code != 500 || errorOf(t, w) != "internal|Internal error" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	s := oneSpan(t, rec)
	if s.ErrorType != "panic" || s.Attrs["http.response.status_code"] != int64(500) || strings.Contains(fmt.Sprint(s), "private-text") {
		t.Errorf("span %+v", s)
	}
	recs := logRecords(t, logs)
	if len(recs) != 2 || recs[0]["msg"] != "unhandled error" || recs[1]["msg"] != "request" {
		t.Fatalf("records %v", recs)
	}
	for _, r := range recs {
		if r["traceId"] != s.TraceID || r["spanId"] != s.SpanID {
			t.Errorf("record %v, span %+v", r, s)
		}
	}
	if stack := fmt.Sprint(recs[0]["stack"]); !strings.Contains(stack, "TestTraceEndsTheSpanOfAPanicAndPassesItOn.func") {
		t.Errorf("the panicking handler is not in %s", stack)
	}
}

// An aborted request is no error of the gateway; a status that was never sent is not reported.
func TestTraceOfAnAbortedRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		h      http.HandlerFunc
		status any
	}{
		"before the answer": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, nil},
		"during the answer": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("part"))
			panic(http.ErrAbortHandler)
		}, int64(200)},
	} {
		rec := tracetest.New()
		func() {
			defer func() {
				if v := recover(); v != http.ErrAbortHandler {
					t.Errorf("%s: recovered %v", name, v)
				}
			}()
			serveOne(traced(rec, io.Discard, tc.h), httptest.NewRequest("GET", "/api/servers/a", nil))
		}()
		if s := oneSpan(t, rec); s.ErrorType != "" || s.Attrs["http.response.status_code"] != tc.status {
			t.Errorf("%s: %+v", name, s)
		}
	}
}

func TestTraceKeepsStreaming(t *testing.T) {
	rec := tracetest.New()
	srv := httptest.NewServer(traced(rec, io.Discard, func(w http.ResponseWriter, _ *http.Request) {
		if _, ok := w.(http.Flusher); !ok {
			t.Error("the writer is not an http.Flusher")
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}))
	if res, err := http.Get(srv.URL + "/api/servers/a"); err == nil {
		_ = res.Body.Close()
	}
	srv.Close()
	oneSpan(t, rec)
}

// The code and the state of an OAuth callback are credentials.
func TestTraceNeverCarriesTheQuery(t *testing.T) {
	rec := tracetest.New()
	serveOne(traced(rec, io.Discard, func(http.ResponseWriter, *http.Request) {}), httptest.NewRequest("GET", "/api/connections/callback?code=fake-code&state=fake-state", nil))
	s := oneSpan(t, rec)
	if text := fmt.Sprintf("%+v", s); strings.Contains(text, "fake-code") || strings.Contains(text, "fake-state") || s.Name != "GET /api/connections/callback" {
		t.Errorf("span %s", text)
	}
}

// The access record names the gateway's own span, also after a handler read an agent's trace id;
// without tracing it is the agent's trace id alone.
func TestAccessLogNamesTheSpan(t *testing.T) {
	const other = "11111111111111111111111111111111"
	h := func(_ http.ResponseWriter, r *http.Request) { httpx.SetLogTrace(r, other) }
	rec, logs := tracetest.New(), &bytes.Buffer{}
	serveOne(traced(rec, logs, h), httptest.NewRequest("GET", "/api/servers/a", nil))
	s := oneSpan(t, rec)
	if r := logRecords(t, logs)[0]; r["traceId"] != s.TraceID || r["spanId"] != s.SpanID {
		t.Errorf("record %v, span %+v", r, s)
	}

	logs.Reset()
	serveOne(traced(kernel.NoTracer, logs, h), httptest.NewRequest("GET", "/api/servers/a", nil))
	r := logRecords(t, logs)[0]
	if _, ok := r["spanId"]; ok || r["traceId"] != other {
		t.Errorf("without tracing: %v", r)
	}

	// Without tracing the record of a panic names no trace.
	logs.Reset()
	serveOne(traced(kernel.NoTracer, logs, func(w http.ResponseWriter, r *http.Request) { h(w, r); panic("x") }), httptest.NewRequest("GET", "/api/servers/a", nil))
	if r := logRecords(t, logs)[0]; r["msg"] != "unhandled error" || r["traceId"] != nil || r["spanId"] != nil {
		t.Errorf("without tracing: %v", r)
	}
	httpx.SetLogSpan(httptest.NewRequest("GET", "/", nil), kernel.TraceContext{Traceparent: agentParent}) // outside RequestID: nothing
}
