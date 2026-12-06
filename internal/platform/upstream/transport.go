package upstream

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/netguard"
)

// operation is the state of one upstream operation: its deadline, what the HTTP layer saw and the
// byte budget. Nothing in it outlives the operation.
type operation struct {
	ctx     context.Context // the operation's deadline; cancelled when the byte limit is passed
	cancel  context.CancelFunc
	headers kernel.UpstreamHeaders
	limit   int64

	bytes        atomic.Int64
	tooLarge     atomic.Bool
	unauthorized atomic.Bool
	protocol     atomic.Pointer[string]

	// The response bodies handed out and not yet read to the end or closed (see waitBodies).
	mu      sync.Mutex
	open    int
	drained chan struct{} // closed when open drops to zero; nil while nobody waits
}

// drainWait bounds how long the end of an operation waits for its responses' bodies (see
// waitBodies). The SDK hands an SSE answer on as soon as its event is parsed and reads the rest of
// the body (the final chunk, usually a packet that follows within a millisecond) only afterwards, in
// a goroutine of its own; cancelling the operation before that read made the HTTP layer drop the
// connection instead of returning it to the pool.
const drainWait = 10 * time.Millisecond

func (op *operation) bodyOpened() {
	op.mu.Lock()
	op.open++
	op.mu.Unlock()
}

func (op *operation) bodyDone() {
	op.mu.Lock()
	defer op.mu.Unlock()
	if op.open--; op.open == 0 && op.drained != nil {
		close(op.drained)
		op.drained = nil
	}
}

// waitBodies waits until every response body of the operation was read to its end or closed, at
// most drainWait, and not past the operation's own end (its deadline, the caller's cancellation,
// the byte limit): only then may the operation's context be cancelled without abandoning a
// connection whose answer had in fact been received whole.
func (op *operation) waitBodies() {
	op.mu.Lock()
	if op.open == 0 {
		op.mu.Unlock()
		return
	}
	if op.drained == nil {
		op.drained = make(chan struct{})
	}
	ch := op.drained
	op.mu.Unlock()
	t := time.NewTimer(drainWait)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-op.ctx.Done():
	}
}

// The dialer of a guarded transport: http.DefaultTransport's own values.
const (
	dialTimeout   = 30 * time.Second
	dialKeepAlive = 30 * time.Second
)

var (
	errTooLarge = errors.New("response exceeds the size limit")
	errRedirect = errors.New("redirect refused")
	errNoDelete = errors.New("sessions are not ended")
)

// replyKey marks the context of a request that answers a request of the server.
type replyKey struct{}

// guard is the RoundTripper of the operation's http.Client. It is the only place where the
// target's headers are added, so every request of the session carries them and nothing else of
// the caller's. It refuses redirects, notes a 401, counts the bytes of every response and stops
// the operation as soon as they pass the limit.
type guard struct {
	op    *operation
	inner http.RoundTripper
}

// protocolHeaders are the headers only the protocol sets: a target's value for them is ignored (the
// TypeScript SDK overwrites Accept, Content-Type, Mcp-Session-Id and Mcp-Protocol-Version the same
// way; Content-Length and Host belong to the HTTP layer, which fetch refuses to let a caller set).
var protocolHeaders = map[string]bool{
	"Accept":               true,
	"Content-Type":         true,
	"Content-Length":       true,
	"Host":                 true,
	"Transfer-Encoding":    true,
	"Mcp-Protocol-Version": true,
	"Mcp-Session-Id":       true,
}

func (g *guard) RoundTrip(req *http.Request) (*http.Response, error) {
	op := g.op
	if req.Method == http.MethodDelete {
		// The TypeScript client never ends a session, and an upstream that does not answer would
		// hold every operation: nothing is sent.
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errNoDelete
	}
	r := req.Clone(req.Context())
	keys := make([]string, 0, len(op.headers))
	for k := range op.headers {
		keys = append(keys, k)
	}
	sort.Strings(keys) // names that differ only in case: the same winner every time
	for _, k := range keys {
		if !protocolHeaders[http.CanonicalHeaderKey(k)] {
			r.Header.Set(k, op.headers[k].Reveal())
		}
	}
	if pv := op.protocol.Load(); pv != nil {
		r.Header.Set("Mcp-Protocol-Version", *pv)
	}

	resp, err := g.inner.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		op.unauthorized.Store(true)
	}
	if r.Context().Value(replyKey{}) != nil {
		// An answer to a request of the server is best effort: whatever comes back is read by
		// nobody and cannot fail the operation (the SDK would break the connection on a refusal).
		_ = resp.Body.Close()
		return &http.Response{
			Status: "202 Accepted", StatusCode: http.StatusAccepted, Proto: resp.Proto, ProtoMajor: resp.ProtoMajor, ProtoMinor: resp.ProtoMinor,
			Header: http.Header{}, Body: http.NoBody, Request: req,
		}, nil
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, errRedirect
	}
	if resp.ContentLength >= 0 && op.bytes.Load()+resp.ContentLength > op.limit {
		op.tooLarge.Store(true)
		op.cancel()
		_ = resp.Body.Close()
		return nil, errTooLarge
	}
	op.bodyOpened()
	resp.Body = &countingBody{op: op, rc: resp.Body}
	return resp, nil
}

// countingBody counts a response's bytes against the operation's budget and tells the operation
// when the body is done: read to its end (the HTTP layer has then returned the connection to the
// pool) or closed, whichever comes first.
type countingBody struct {
	op *operation
	rc interface {
		Read([]byte) (int, error)
		Close() error
	}
	done sync.Once
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 && b.op.bytes.Add(int64(n)) > b.op.limit {
		b.op.tooLarge.Store(true)
		b.op.cancel() // aborts every request of the operation, this body's read included
		return 0, errTooLarge
	}
	if err != nil {
		b.done.Do(b.op.bodyDone)
	}
	return n, err
}

func (b *countingBody) Close() error {
	err := b.rc.Close()
	b.done.Do(b.op.bodyDone)
	return err
}

// newTransport builds the transport one upstream URL shares between its operations (see pool):
// no proxy from the environment (credentials go to the target and nowhere else), the default TLS
// verification, idle connections closed after idleConnTimeout, and HTTP/1.1 only. HTTP/2 is off on
// purpose: it would run every operation to an upstream over one TCP connection, so one connection
// that dies silently (a cancelled request only resets its stream) would time out every later
// operation, all of a replica's traffic would stick to one instance behind a layer-4 balancer, and
// different people's credentials would share one header compression table. With
// denyPrivate its dialer refuses a denied address (netguard.Control), checked on the address of
// each new connection after name resolution. It adds no header and follows no redirect itself:
// that is the operation's guard.
func newTransport(denyPrivate bool) *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	tr := base.Clone()
	tr.Proxy = nil
	tr.MaxResponseHeaderBytes = 64 << 10
	tr.IdleConnTimeout = idleConnTimeout
	tr.MaxIdleConnsPerHost = maxIdleConnsPerURL
	tr.MaxIdleConns = maxIdleConnsPerURL // one host per transport
	// HTTP/1.1 only: no HTTP/2 attempt, and a non-nil empty TLSNextProto, so no ALPN is offered
	// and the server answers in HTTP/1.1 (an upstream that speaks only HTTP/2 over TLS is refused)
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	if denyPrivate {
		tr.DialContext = netguard.Dialer(dialTimeout, dialKeepAlive).DialContext
	}
	return tr
}

// newHTTPClient builds the operation's own client over the shared transport of its URL: its own
// guard (the target's headers on every request, the byte budget, the 401 note, no redirects, no
// session-ending DELETE). A connection goes back to the transport only after its response was
// read to the end; one whose response was abandoned (the byte limit, the deadline, a cancellation,
// a read error) is closed by the HTTP layer, so nothing of one operation's exchange is left on a
// connection the next one takes.
func newHTTPClient(op *operation, inner http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: &guard{op: op, inner: inner},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
