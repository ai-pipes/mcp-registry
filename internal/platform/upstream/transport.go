package upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
	// trace is the W3C trace context the operation forwards, that of its span or, without one, the
	// agent's (a call) or none (a sync): the traceparent and tracestate headers on every request,
	// after the target's (design Part F).
	trace kernel.TraceContext
	// tracer opens the spans of the requests; nil (a watch): none.
	tracer kernel.Tracer
	// spoken is the protocol version an answer showed the upstream speaks, "" while none has. Only
	// the operation's own goroutine touches it.
	spoken string

	bytes        atomic.Int64
	tooLarge     atomic.Bool
	unauthorized atomic.Bool
	protocol     atomic.Pointer[string]    // the legacy era's negotiated version; nil before initialize and in the modern era
	status       atomic.Int64              // the HTTP status of the operation's last own POST (not of a reply); 0: none
	answered     atomic.Int64              // status as the span tells it: a refused redirect's too
	wireErr      atomic.Pointer[wireError] // the JSON-RPC error body of that POST's answer when it was a 4xx other than 429 (readsRefusalBody); nil: none
	// session is the first Mcp-Session-Id a response of the operation carried (endsession.go);
	// unset until then. A mutex, not an atomic pointer: a Secret never goes through a generic
	// function whose type parameter has no methods (archtest SecretsIntoEmptyInterfaces).
	sessionMu sync.Mutex
	session   kernel.Secret
	hasSess   bool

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

// The dialer of every upstream transport (newDialer).
const (
	// dialTimeout bounds opening a TCP connection (http.DefaultTransport's is 30 s). An upstream
	// that does not answer a SYN within it is unreachable for the call: with 10 s the call fails
	// as unavailable a third of the way into what it used to wait, and Linux still sends the SYN
	// four times (at 0, 1, 3 and 7 s) before it gives up. A name resolution counts
	// against the same bound. The TLS handshake has its own 10 s (TLSHandshakeTimeout, from
	// http.DefaultTransport).
	dialTimeout = 10 * time.Second
	// dialKeepAlive is http.DefaultTransport's TCP keep-alive: the first probe after 30 s idle.
	dialKeepAlive = 30 * time.Second
	// userTimeout is the TCP_USER_TIMEOUT of every upstream socket (Linux only, setUserTimeout):
	// the kernel aborts a connection whose sent data stays unacknowledged this long. Without it a
	// request written on a connection the network has silently dropped (no FIN, no RST) is never
	// timed out below the call's own timeout: the retransmission backoff decides when it ends
	// once the network heals (up to about two minutes), and keep-alive does not help, since it
	// probes only a socket with nothing unacknowledged. With it such a call fails after about
	// userTimeout as a transport failure ("<Server> is unavailable.").
	//
	// Why 30 s: with the minimum retransmission timeout of 200 ms, Linux resends unacknowledged
	// data about 0.2, 0.6, 1.4, 3, 6.2, 12.6, 25.4 and 51 s after the first send. The kernel
	// aborts at the first resend that would come after userTimeout, so a partition that heals
	// before the resend at about 25 s still recovers on its own only if userTimeout is past it.
	// Measured with 20 s, a 15 s partition failed about two thirds of the calls in flight at
	// 20 s, calls that would have finished at the 25 s resend.
	//
	// It does not bound a slow upstream: the timeout runs only while sent data waits for its
	// acknowledgement, and the upstream's kernel acknowledges the request as soon as it arrives,
	// whatever its application does next. A tool call that takes minutes to answer therefore
	// keeps its connection (the call timeout still bounds it); while it waits, keep-alive probes
	// the idle socket, the peer's kernel acknowledges them, and a connection that stops
	// acknowledging them is dropped after an unanswered probe instead of nine (so a request that
	// was acknowledged but whose answer the partition swallowed ends within about a minute too).
	// The one other case it covers is an upstream whose receive window stays closed for the whole
	// time (an application that reads none of a request larger than its socket buffers): a request
	// of an MCP call is far smaller than that.
	userTimeout = 30 * time.Second
)

// newDialer returns the dialer of an upstream transport: dialTimeout, dialKeepAlive and, on Linux,
// TCP_USER_TIMEOUT on every TCP socket. With denyPrivate it is netguard's dialer, whose Control
// refuses a denied address first; the socket option is set only on a socket that check let through.
func newDialer(denyPrivate bool) *net.Dialer {
	d := &net.Dialer{Timeout: dialTimeout, KeepAlive: dialKeepAlive}
	if denyPrivate {
		d = netguard.Dialer(dialTimeout, dialKeepAlive)
	}
	d.Control = withUserTimeout(d.Control)
	return d
}

// withUserTimeout runs check (nil: none), then sets the socket's TCP_USER_TIMEOUT. A refusal of
// check is the dial's error; a failure to set the option is not (it is a resilience setting: the
// connection works without it, as on every other platform).
func withUserTimeout(check func(network, address string, c syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		if check != nil {
			if err := check(network, address, c); err != nil {
				return err
			}
		}
		if c != nil && strings.HasPrefix(network, "tcp") {
			_ = setUserTimeout(c, userTimeout)
		}
		return nil
	}
}

var (
	errTooLarge = errors.New("response exceeds the size limit")
	errRedirect = errors.New("redirect refused")
	errNoDelete = errors.New("sessions are not ended")
)

// replyKey marks the context of a request that answers a request of the server.
type replyKey struct{}

// eraHeadersKey carries, on the context of a modern request's Write, the protocol headers of that
// one request (MCP-Protocol-Version, Mcp-Method, Mcp-Name, Mcp-Param-*): a map[string]string. The
// guard sets them; whatever the SDK set under those names is replaced, so the bytes sent never
// depend on the SDK's header code.
type eraHeadersKey struct{}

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
		// The SDK ends the session before the operation returns, and an upstream that does not
		// answer would hold every operation: nothing is sent here. endSessionOf sends its own
		// DELETE in the background once the operation has ended (endsession.go).
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errNoDelete
	}
	r := req.Clone(req.Context())
	eraHeaders, modern := r.Context().Value(eraHeadersKey{}).(map[string]string)
	if modern {
		for k := range r.Header {
			if k == "Mcp-Method" || k == "Mcp-Name" || strings.HasPrefix(k, "Mcp-Param-") {
				r.Header.Del(k) // the SDK's: ours follow
			}
		}
	}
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
	if op.trace.Traceparent != "" {
		r.Header.Set("traceparent", op.trace.Traceparent) // wins over a stored target header of that name
		if op.trace.Tracestate != "" {
			r.Header.Set("tracestate", op.trace.Tracestate)
		}
	}
	if pv := op.protocol.Load(); pv != nil {
		r.Header.Set("Mcp-Protocol-Version", *pv)
	}
	// The modern era's protocol headers win over a target header of the same name (the legacy era
	// sends the target's as it always did); a target's Mcp-Param-* this request does not set stays.
	for k, v := range eraHeaders {
		r.Header.Set(k, v)
	}

	resp, err := g.inner.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		op.unauthorized.Store(true)
	}
	// Only a legacy request's answer opens a session: the modern era has none, so an id on the
	// probe's answer or on a modern request's is never noted, and a modern operation ends nothing.
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" && !modern {
		op.noteSession(sid)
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
	if r.Method == http.MethodPost {
		op.answered.Store(int64(resp.StatusCode))
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		return nil, errRedirect // a transport failure, never a probe answer
	}
	if r.Method == http.MethodPost {
		op.status.Store(int64(resp.StatusCode))
	}
	if r.Context().Value(streamKey{}) != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil // an open change stream: read event by event (watch.go), no total budget
	}
	if resp.ContentLength >= 0 && op.bytes.Load()+resp.ContentLength > op.limit {
		op.tooLarge.Store(true)
		op.cancel()
		_ = resp.Body.Close()
		return nil, errTooLarge
	}
	op.bodyOpened()
	resp.Body = &countingBody{op: op, rc: resp.Body}
	if r.Method == http.MethodPost && readsRefusalBody(resp.StatusCode) {
		// A refusal's body is read here, within the budget, so what it was (a JSON-RPC error or
		// not) is known from the bytes, not from the SDK's wrapping of it (rpcErrorOf). A read
		// that fails midway (a cut connection) is the request's failure and leaves wireErr nil:
		// the answer then counts as a body without a JSON-RPC error, which may cost one
		// re-probe (reprobeTrigger).
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		op.wireErr.Store(wireErrorOf(body))
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return resp, nil
}

// readsRefusalBody reports whether the guard reads a POST answer's body itself: only a 4xx other
// than 429. The SDK (v1.9.0, checkResponse) never reads the body of a 5xx or a 429 and fails at
// once, and neither is a re-probe trigger (the probe judges both a transport failure
// by the status alone), so a stalled or oversized body there stays the fast transport failure
// it always was; a 1xx or 2xx is the SDK's to read.
func readsRefusalBody(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusTooManyRequests
}

// wireError is the JSON-RPC error a 4xx answer's body carried (readsRefusalBody).
type wireError struct {
	code int
	data json.RawMessage
}

// wireErrorOf reads a body as one JSON-RPC error response (nil: it is none): an object with
// "jsonrpc": "2.0", no "result" and an "error" object whose "code" is an integer, whatever its
// "id" (a number, a string, null or absent: a refusal sent before the request was parsed has none,
// such as the TypeScript SDK's "Server not initialized"). Keys are read by their exact names (the
// last of a repeated one wins); a key that differs from one of these only in case makes the body
// none (a case-insensitive decoder would read it as that key). A batch is none. The message is
// never kept; "data" is kept as its raw bytes.
func wireErrorOf(body []byte) *wireError {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil
	}
	for k := range top {
		if k != "jsonrpc" && k != "id" && k != "error" && k != "result" &&
			(strings.EqualFold(k, "jsonrpc") || strings.EqualFold(k, "id") || strings.EqualFold(k, "error") || strings.EqualFold(k, "result")) {
			return nil
		}
	}
	var version string
	if json.Unmarshal(top["jsonrpc"], &version) != nil || version != "2.0" {
		return nil
	}
	if _, ok := top["result"]; ok {
		return nil
	}
	if id, ok := top["id"]; ok && !jsonRPCID(id) {
		return nil
	}
	var e map[string]json.RawMessage
	if json.Unmarshal(top["error"], &e) != nil || e == nil {
		return nil
	}
	var code int64
	if json.Unmarshal(e["code"], &code) != nil {
		return nil
	}
	return &wireError{code: int(code), data: e["data"]}
}

// jsonRPCID reports whether a raw id is one JSON-RPC allows: a number, a string or null.
func jsonRPCID(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch v.(type) {
	case nil, float64, string:
		return true
	}
	return false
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
// different people's credentials would share one header compression table. Its dialer is
// newDialer's (a 10 s connect bound and, on Linux, TCP_USER_TIMEOUT); with denyPrivate it also
// refuses a denied address (netguard.Control), checked on the address of each new connection after
// name resolution. It adds no header and follows no redirect itself:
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
	// HTTP/1.1 only: no HTTP/2 attempt, a non-nil empty TLSNextProto, and a TLS configuration of
	// its own whose ALPN offers exactly http/1.1 (an upstream that speaks only HTTP/2 over TLS is
	// refused). The clone may carry the default transport's TLS configuration, which offers h2 once
	// that transport has been used: an upstream that picked h2 then answered in HTTP/2 (Coolify's
	// proxy), and one given no ALPN at all may close the connection (tailscale serve); 2.6.0 met
	// both as a transport failure.
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tr.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}
	tr.DialContext = newDialer(denyPrivate).DialContext
	return tr
}

// newHTTPClient builds the operation's own client over the shared transport of its URL: its own
// guard (the target's headers on every request, the byte budget, the 401 note, no redirects, not
// the SDK's session-ending DELETE: endsession.go sends that one). A connection goes back to the transport only after its response was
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

// noteSession keeps the first session id the operation was given.
func (op *operation) noteSession(id string) {
	op.sessionMu.Lock()
	defer op.sessionMu.Unlock()
	if !op.hasSess {
		op.session, op.hasSess = kernel.NewSecret(id), true
	}
}

// sessionID is the session id the operation was given, ok false when none.
func (op *operation) sessionID() (kernel.Secret, bool) {
	op.sessionMu.Lock()
	defer op.sessionMu.Unlock()
	return op.session, op.hasSess
}
