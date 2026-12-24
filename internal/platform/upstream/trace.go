package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The spans of an operation. One client span covers the whole of it (run), and its trace context is
// what the upstream receives; under it, one internal span per JSON-RPC request with an answer
// (callWith), which is propagated to nobody.
//
// error.type of both is a kernel.UpstreamErrorKind or one of the two words below. On a request's
// span "rejected" is a JSON-RPC error whatever the HTTP status, and "transport" every other request
// without a usable answer (a refusal by status alone too: http.response.status_code tells). A
// legacy upstream refuses the era probe, so a failed server/discover inside a good operation is
// ordinary.
const (
	// failureCancelled is the caller's own cancellation or deadline.
	failureCancelled = "cancelled"
	// failurePanic is a panic that passed through the span.
	failurePanic = "panic"
)

// errOperationTimeout is the cause of an operation's own deadline, which tells it from its caller's.
var errOperationTimeout = errors.New("upstream operation timed out")

// endSpan ends a span, failed when failure is not "".
func endSpan(span kernel.Span, failure string) {
	if failure != "" {
		span.Fail(failure)
	}
	span.End()
}

// operationFailure is the error.type of what an operation returned.
func operationFailure(err error) string {
	if err == nil {
		return ""
	}
	if ue, ok := kernel.AsUpstreamError(err); ok {
		return string(ue.Kind)
	}
	return failureCancelled // the only failure of an operation that is no UpstreamError
}

// requestFailure is the error.type of one request of the operation, judged in classify's order.
func requestFailure(op *operation, err error) string {
	if err == nil {
		return ""
	}
	_, _, isRPC := rpcErrorOf(err, op)
	switch {
	case op.tooLarge.Load():
		return string(kernel.UpstreamTooLarge)
	case op.answered.Load() == http.StatusUnauthorized:
		return string(kernel.UpstreamUnauthorized)
	case errors.Is(context.Cause(op.ctx), errOperationTimeout):
		return string(kernel.UpstreamTimeout)
	case op.ctx.Err() != nil:
		return failureCancelled
	case isRPC:
		return string(kernel.UpstreamRejected)
	}
	return string(kernel.UpstreamTransport)
}

// serverAttrs are server.address and server.port of an upstream's URL, and nothing else of it; none
// for a URL no request can go to.
func serverAttrs(endpoint string) []kernel.SpanAttr {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	var port int64
	switch u.Scheme {
	case "http":
		port = 80
	case "https":
		port = 443
	default:
		return nil
	}
	if p, err := strconv.ParseUint(u.Port(), 10, 16); err == nil {
		port = int64(p)
	}
	return []kernel.SpanAttr{kernel.AttrString("server.address", u.Hostname()), kernel.AttrInt("server.port", port)}
}
