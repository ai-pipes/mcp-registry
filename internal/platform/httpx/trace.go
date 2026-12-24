package httpx

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// spanMethods are the HTTP methods a span names; any other is methodOther, since a client may send
// what it likes.
var spanMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
	http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace,
}

const methodOther = "_OTHER"

// Trace opens the root span of a request, named by its method and by route, the pattern of the
// route that answers (Router.Pattern); "" opens none. The path as sent, the query, the headers and
// the client address never reach the span. Its parent is the traceparent header. It belongs directly
// after RequestID, so that the refusals of all other middleware are seen and the access record names
// the span. A panic is passed on.
func Trace(t kernel.Tracer, route func(*http.Request) string) Middleware {
	return func(next http.Handler) http.Handler {
		if t == kernel.NoTracer {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pattern := route(r)
			if pattern == "" {
				next.ServeHTTP(w, r)
				return
			}
			method := r.Method
			if !slices.Contains(spanMethods, method) {
				method = methodOther
			}
			remote, _ := kernel.ParseTraceContext(r.Header.Get("traceparent"), r.Header.Get("tracestate"))
			ctx, span := t.StartRoot(r.Context(), method+" "+pattern, kernel.SpanServer, remote,
				kernel.AttrString("http.request.method", method),
				kernel.AttrString("http.route", pattern),
				kernel.AttrString("mcp_registry.request_id", RequestIDOf(r)),
			)
			SetLogSpan(r, span.Context())
			rec, ok := w.(*recorder) // RequestID's
			if !ok {
				rec = &recorder{ResponseWriter: w, status: http.StatusOK}
			}
			defer func() {
				v := recover()
				endSpan(span, rec, v)
				if v != nil {
					panic(v)
				}
			}()
			next.ServeHTTP(rec, r.WithContext(ctx))
		})
	}
}

// endSpan ends the span of a request whose handler returned, or panicked with v.
func endSpan(span kernel.Span, rec *recorder, v any) {
	defer span.End()
	status := rec.status // 0: the connection was taken over
	switch {
	case v == http.ErrAbortHandler:
		if !rec.wrote {
			status = 0 // nothing was sent, nor will be
		}
	case v != nil:
		if !rec.wrote {
			status = http.StatusInternalServerError // RequestID's answer
		}
	}
	if status != 0 {
		span.Set(kernel.AttrInt("http.response.status_code", int64(status)))
	}
	switch {
	case v != nil && v != http.ErrAbortHandler:
		span.Fail("panic")
	case status >= http.StatusInternalServerError:
		span.Fail(strconv.Itoa(status))
	}
}
