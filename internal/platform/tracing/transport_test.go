package tracing_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
)

// marker stands in every part of a request, an answer and an error that a span must not show.
const marker = "MARKER-PRIVATE"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// underSpan is a context inside a span of r.
func underSpan(t *testing.T, r *tracetest.Recorder) (context.Context, kernel.Span) {
	t.Helper()
	ctx, root := r.StartRoot(t.Context(), "root", kernel.SpanServer, kernel.TraceContext{})
	return ctx, root
}

func markedRequest(ctx context.Context, t *testing.T, base string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/"+marker+"?q="+marker, strings.NewReader(marker))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", marker)
	return req
}

// theSpan is the only ended span; none of its texts holds the marker.
func theSpan(t *testing.T, r *tracetest.Recorder) tracetest.Span {
	t.Helper()
	got := r.Spans()
	if len(got) != 1 {
		t.Fatalf("%d ended spans, want 1", len(got))
	}
	for k, v := range got[0].Attrs {
		if s, ok := v.(string); ok && strings.Contains(s, marker) {
			t.Errorf("attribute %s shows private data", k)
		}
	}
	if strings.Contains(got[0].Name+got[0].ErrorType, marker) {
		t.Error("the name or the error type shows private data")
	}
	return got[0]
}

func TestTransportOpensAClientSpanUntilTheBodyIsClosed(t *testing.T) {
	var headers http.Header
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("X-Private", marker)
		_, _ = io.WriteString(w, marker)
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseInt(u.Port(), 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	for _, service := range []string{"oidc", "oauth", "client_metadata", "embedder", "audit_webhook"} {
		r := tracetest.New()
		ctx, root := underSpan(t, r)
		req := markedRequest(ctx, t, srv.URL)
		sent := req.Header.Clone()
		res, err := (&http.Client{Transport: tracing.Transport(r, service)(http.DefaultTransport)}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(r.Spans()); n != 0 {
			t.Fatalf("%d spans ended before the body was read", n)
		}
		_ = res.Body.Close()
		_ = res.Body.Close()

		s := theSpan(t, r)
		if s.Name != "HTTP POST" || s.Kind != kernel.SpanClient || s.ParentID != root.Context().SpanID() || s.ErrorType != "" {
			t.Errorf("span %+v", s)
		}
		want := map[string]any{
			"mcp_registry.service": service, "http.request.method": "POST", "http.response.status_code": int64(200),
		}
		// An anonymous client chooses the host of a metadata document: no attribute shows it.
		if service != "client_metadata" {
			want["server.address"], want["server.port"] = "127.0.0.1", port
		}
		if !maps.Equal(s.Attrs, want) {
			t.Errorf("attributes %v, want %v", s.Attrs, want)
		}
		if body != marker || headers.Get("Authorization") != marker {
			t.Error("the request did not arrive as it was sent")
		}
		if headers.Get("Traceparent") != "" || headers.Get("Tracestate") != "" || headers.Get("Baggage") != "" {
			t.Error("a trace context was sent to a third party")
		}
		if !maps.EqualFunc(req.Header, sent, func(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }) {
			t.Error("the caller's request was changed")
		}
		root.End()
	}
}

func TestTransportEndsTheSpanWhenTheBodyIsReadToItsEnd(t *testing.T) {
	r := tracetest.New()
	ctx, _ := underSpan(t, r)
	res := answered(ctx, t, r, 200, io.NopCloser(strings.NewReader(marker)))
	b, err := io.ReadAll(res.Body)
	if err != nil || string(b) != marker {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
	theSpan(t, r)
	_ = res.Body.Close()
	theSpan(t, r)
}

// answered sends a request whose answer has the given status and body.
func answered(ctx context.Context, t *testing.T, r *tracetest.Recorder, status int, body io.ReadCloser) *http.Response {
	t.Helper()
	rt := tracing.Transport(r, "oauth")(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: body}, nil
	}))
	res, err := rt.RoundTrip(markedRequest(ctx, t, "https://idp.example"))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// An OAuth refusal (4xx) is an answer; only a 5xx fails the span.
func TestTransportFailsTheSpanOfAServerError(t *testing.T) {
	for status, want := range map[int]string{200: "", 302: "", 400: "", 401: "", 499: "", 500: "500", 503: "503"} {
		r := tracetest.New()
		ctx, _ := underSpan(t, r)
		_ = answered(ctx, t, r, status, http.NoBody).Body.Close()
		s := theSpan(t, r)
		if s.ErrorType != want || s.Attrs["http.response.status_code"] != int64(status) || s.Attrs["server.port"] != int64(443) {
			t.Errorf("%d: error type %q, attributes %v", status, s.ErrorType, s.Attrs)
		}
	}
}

func TestTransportEndsTheSpanAtOnceOnAnError(t *testing.T) {
	r := tracetest.New()
	ctx, _ := underSpan(t, r)
	cause := errors.New(marker)
	rt := tracing.Transport(r, "oidc")(roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, cause }))
	res, err := rt.RoundTrip(markedRequest(ctx, t, "http://idp.example"))
	if res != nil {
		_ = res.Body.Close()
	}
	if res != nil || !errors.Is(err, cause) {
		t.Fatal("the transport's error did not come through")
	}
	s := theSpan(t, r)
	if _, has := s.Attrs["http.response.status_code"]; has || s.ErrorType != kernel.ErrorLabel(cause) {
		t.Errorf("error type %q, attributes %v", s.ErrorType, s.Attrs)
	}
}

// brokenBody gives some bytes, then an error.
type brokenBody struct{ err error }

func (b brokenBody) Read(p []byte) (int, error) { return copy(p, "ab"), b.err }
func (brokenBody) Close() error                 { return nil }

func TestTransportFailsTheSpanOfABrokenBody(t *testing.T) {
	r := tracetest.New()
	ctx, _ := underSpan(t, r)
	res := answered(ctx, t, r, 200, brokenBody{io.ErrUnexpectedEOF})
	n, err := res.Body.Read(make([]byte, 8))
	if n != 2 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%d, %v", n, err)
	}
	_ = res.Body.Close()
	if s := theSpan(t, r); s.ErrorType != kernel.ErrorLabel(io.ErrUnexpectedEOF) {
		t.Errorf("error type %q", s.ErrorType)
	}
}

// Without a span around it the inner transport gets the very request and its answer goes back as it is.
func TestTransportWithoutASpanDoesNothing(t *testing.T) {
	r := tracetest.New()
	agent, ok := kernel.ParseTraceContext("00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "")
	if !ok {
		t.Fatal("parse")
	}
	for _, ctx := range []context.Context{t.Context(), kernel.WithTraceContext(t.Context(), agent)} {
		req := markedRequest(ctx, t, "http://idp.example")
		want := &http.Response{StatusCode: 200, Body: http.NoBody}
		res, err := tracing.Transport(r, "oidc")(roundTripFunc(func(got *http.Request) (*http.Response, error) {
			if got != req {
				t.Error("another request")
			}
			return want, nil
		})).RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res != want || res.Body != http.NoBody {
			t.Error("another answer")
		}
	}
	if n := len(r.Spans()); n != 0 {
		t.Errorf("%d spans", n)
	}
}

func TestTransportIsNilWhenTracingIsOff(t *testing.T) {
	if tracing.Transport(nil, "oidc") != nil || tracing.Transport(kernel.NoTracer, "oidc") != nil {
		t.Error("a client would be wrapped with tracing off")
	}
}
