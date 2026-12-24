package tracing

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// clientMetadata is the service whose spans name no server: an anonymous caller chooses the host (the
// client_id of GET /oauth/authorize), and a span holds only values the gateway knows.
const clientMetadata = "client_metadata"

// Transport makes each request of an outbound HTTP client a span of the span around it; without one
// the request goes through as it is. service says which client it is (mcp_registry.service). The
// result wraps the client's finished transport, so dialing, proxy and timeouts stay the client's;
// it is nil when tracing is off, and the client is then built as without it.
//
// The other side is a third party: it receives no trace context, and the span carries neither the
// path and query nor a header, a body or an error's text.
func Transport(t kernel.Tracer, service string) func(http.RoundTripper) http.RoundTripper {
	if t == nil || t == kernel.NoTracer {
		return nil
	}
	return func(next http.RoundTripper) http.RoundTripper {
		return &transport{next: next, tracer: t, service: service}
	}
}

type transport struct {
	next    http.RoundTripper
	tracer  kernel.Tracer
	service string
}

// RoundTrip implements http.RoundTripper.
func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := kernel.ActiveSpanOf(r.Context()); !ok {
		return t.next.RoundTrip(r)
	}
	method := cmp.Or(r.Method, http.MethodGet)
	attrs := []kernel.SpanAttr{
		kernel.AttrString("mcp_registry.service", t.service),
		kernel.AttrString("http.request.method", method),
	}
	if t.service != clientMetadata {
		attrs = append(attrs, kernel.ServerAttrs(r.URL)...)
	}
	// The span's context is not needed: nothing below opens a span.
	_, span := t.tracer.Start(r.Context(), "HTTP "+method, kernel.SpanClient, attrs...)
	res, err := t.next.RoundTrip(r)
	if err != nil {
		span.Fail(kernel.ErrorLabel(err))
		span.End()
		return res, err
	}
	span.Set(kernel.AttrInt("http.response.status_code", int64(res.StatusCode)))
	if res.StatusCode >= http.StatusInternalServerError {
		span.Fail(strconv.Itoa(res.StatusCode))
	}
	if res.Body == nil {
		span.End()
		return res, nil
	}
	res.Body = &spanBody{ReadCloser: res.Body, span: span}
	return res, nil
}

// spanBody ends the span of its request once: when it is read to its end, fails or is closed.
type spanBody struct {
	io.ReadCloser
	span kernel.Span
	once sync.Once
}

func (b *spanBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.once.Do(func() {
			if !errors.Is(err, io.EOF) {
				b.span.Fail(kernel.ErrorLabel(err))
			}
			b.span.End()
		})
	}
	return n, err
}

func (b *spanBody) Close() error {
	defer b.once.Do(b.span.End)
	return b.ReadCloser.Close()
}
