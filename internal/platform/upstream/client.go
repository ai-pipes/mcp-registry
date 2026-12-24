// Package upstream is the client for upstream MCP servers (Streamable HTTP): the implementation of
// kernel.UpstreamClient on the official Go SDK's transport.
//
// It reaches servers the gateway does not control, with people's credentials, so every operation
// is bounded and leaves nothing behind: one MCP session per operation, one deadline, one byte
// budget for all its responses, no redirects, no standalone event stream, no header shared with
// any other operation, and error texts that carry no body, header or URL. Connections are HTTP/1.1
// and pooled per upstream URL (pool.go): never shared between URLs, idle ones closed after a few
// seconds and rotated at least once a minute.
//
// The SDK is used below its typed layer. mcp.Client decodes tools/list and tools/call into Go
// structs that cannot tell an absent annotation from a false one, drop tools it dislikes and fail
// on content it does not know. The package therefore takes the SDK's transport (HTTP, SSE framing,
// session ids), speaks the JSON-RPC exchanges it needs over the transport's Connection and reads
// the results as raw JSON.
//
// Two protocol eras are spoken (era.go). An operation of unknown era first probes with a modern
// server/discover; a modern upstream (2026-07-28) is then spoken to without initialize, session or
// stream resumption, every request carrying params._meta and the protocol headers; a legacy one
// gets today's initialize exchange on a fresh connection of the same operation. Each detection's
// verdict is cached per URL beside the URL's transport; a call follows it (else the stored
// version) and probes once more when the era assumed stops working (reprobeTrigger).
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	clientName = "mcp-registry"
	// protocolVersion is what the TypeScript client asks for in initialize: the exchange starts
	// there, not with the SDK's default discovery request of a newer revision.
	protocolVersion = "2025-11-25"

	// maxPages is the number of tools/list pages followed: DEFAULT_LIST_MAX_PAGES of the TypeScript
	// SDK's own page walk (@modelcontextprotocol/client 2.4.0, dist/public-CvV4ZHkX.mjs:2647), which
	// is what the TypeScript server really runs (its own MAX_PAGES = 100 never applies: the SDK
	// walks the pages when no cursor is given). A server whose cursor never ends is a transport
	// failure. maxTools is a limit the TypeScript client does not have.
	maxPages = 64
	maxTools = 10000

	// clientVersion is the fixed clientInfo.version the TypeScript client sends (CLIENT_INFO in
	// v1.0.1:apps/server/src/platform/upstream/mcp-upstream-client.ts), unrelated to the gateway's version.
	clientVersion = "1.0.0"

	// maxRetries bounds how often the SDK resumes an interrupted SSE answer in the legacy era (the
	// TypeScript client's default).
	maxRetries = 2
	// noRetries is the modern era's: a broken stream is a lost request, never resumed. The SDK
	// reads a zero MaxRetries as its default of 5, so "none" is a negative value.
	noRetries = -1

	// maxServerRequests bounds the requests upstream may send us during one operation; each is
	// answered with one more credentialed POST.
	maxServerRequests = 32
)

// supportedVersions are the protocol revisions the server may answer initialize with (the
// TypeScript client's list).
var supportedVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05", "2024-10-07"}

// Options configure a Client.
type Options struct {
	// Version is accepted for the composition's sake and not sent: clientInfo.version is the fixed
	// string the TypeScript client sends.
	Version string
	// DenyPrivate (UPSTREAM_DENY_PRIVATE) refuses every address netguard.Denied denies, judged on
	// the address each connection is really opened to (netguard.Dialer): a transport failure,
	// nothing sent.
	DenyPrivate bool
	// Tracer opens a span per operation and one per JSON-RPC request in it (trace.go); nil: none.
	Tracer kernel.Tracer
}

// Client implements kernel.UpstreamClient and is safe for concurrent use. Between operations it
// keeps only the idle connections of each upstream URL (see pool); Close closes them.
type Client struct {
	denyPrivate bool
	pool        *pool
	tracer      kernel.Tracer
	ending      sync.WaitGroup // the session-ending DELETEs in flight (endsession.go)
	// endingMu guards closed and every ending.Add, so no Add can meet Close's Wait: once Close
	// has begun, an operation that ends sends no DELETE.
	endingMu sync.Mutex
	closed   bool
}

var _ kernel.UpstreamClient = (*Client)(nil)

// New returns a Client. It starts nothing and opens no connection.
func New(o Options) *Client {
	return &Client{denyPrivate: o.DenyPrivate, pool: newPool(o.DenyPrivate, time.Now), tracer: kernel.TracerOr(o.Tracer)}
}

// Close waits for the session-ending DELETEs in flight (each at most endSessionTimeout), then
// closes the idle connections of every upstream URL (at shutdown). From its start, an operation
// that ends sends no DELETE. An operation still running keeps its connection until it ends; a
// later operation opens new ones.
func (c *Client) Close() {
	c.endingMu.Lock()
	c.closed = true
	c.endingMu.Unlock()
	c.ending.Wait() // each is bounded at endSessionTimeout
	c.pool.close()
}

// DeniesPrivate reports whether the client refuses private addresses (Options.DenyPrivate).
func (c *Client) DeniesPrivate() bool { return c.denyPrivate }

// ListTools returns every page of tools/list, walked as the TypeScript SDK walks them: the first
// page without parameters, then each nextCursor ("" included) until there is none, a page that
// repeats the cursor just used with the items of the page before it (the walk ends with what it
// has), or 64 pages (transport). A server that did not advertise the tools capability has no
// tools: nothing is asked. The schemas and annotations are the raw JSON upstream sent
// (annotations reduced to the keys the TypeScript client keeps).
//
// ListTools always probes the era (a sync detects it every time, whatever is stored or cached) and
// caches the verdict for the URL. In the modern
// era a tool whose x-mcp-header annotations are invalid is left out of Tools and listed in Dropped,
// in upstream order.
func (c *Client) ListTools(ctx context.Context, t kernel.UpstreamTarget) (kernel.UpstreamToolList, error) {
	var tools []kernel.UpstreamTool
	var negotiated string
	var listChanged bool
	// A sync is no agent's request: it never forwards the trace context ctx carries, only the
	// traceparent of the span run opens, when there is one.
	ctx = kernel.WithTraceContext(ctx, kernel.TraceContext{})
	used, err := c.run(ctx, "tools/list", t, eraUnknown, false, func(s *session) error {
		negotiated, listChanged = modernVersion, s.toolsListChanged
		if !s.modern {
			if pv := s.op.protocol.Load(); pv != nil {
				negotiated = *pv
			}
		}
		if !s.toolsCapability {
			tools = []kernel.UpstreamTool{}
			return nil
		}
		var params any
		var previous []kernel.UpstreamTool
		for pages := 0; ; {
			res, err := s.call("tools/list", params)
			if err != nil {
				return err
			}
			batch, next, err := decodePage(res)
			if err != nil {
				return err
			}
			used := ""
			if p, ok := params.(map[string]string); ok {
				used = p["cursor"]
			}
			if pages > 0 && next != nil && *next == used && reflect.DeepEqual(batch, previous) {
				return nil
			}
			if tools = append(tools, batch...); len(tools) > maxTools {
				return errMalformed
			}
			previous = batch
			pages++
			if next == nil {
				return nil
			}
			if pages >= maxPages {
				return errMalformed // the pagination does not end
			}
			params = map[string]string{"cursor": *next}
		}
	})
	if err != nil {
		return kernel.UpstreamToolList{}, err
	}
	list := kernel.UpstreamToolList{Tools: tools, Protocol: negotiated, ToolsListChanged: listChanged}
	if used == eraModern {
		list.Tools, list.Dropped = dropInvalidHeaders(tools)
	}
	return list, nil
}

// dropInvalidHeaders splits off the tools whose x-mcp-header annotations break the modern rules.
func dropInvalidHeaders(tools []kernel.UpstreamTool) ([]kernel.UpstreamTool, []kernel.UpstreamDroppedTool) {
	kept := make([]kernel.UpstreamTool, 0, len(tools))
	var dropped []kernel.UpstreamDroppedTool
	for _, tool := range tools {
		if _, reason := paramBindings(tool.InputSchema); reason != "" {
			dropped = append(dropped, kernel.UpstreamDroppedTool{Name: tool.Name, Reason: reason})
			continue
		}
		kept = append(kept, tool)
	}
	return kept, dropped
}

// CallTool sends tools/call and returns the result object exactly as upstream sent it. It speaks
// the era cached for the URL (the last detection), else the one of the target's stored version,
// else it probes first; an assumed era that stops working is re-probed once (see converse). In the
// modern era the request carries Mcp-Name and an Mcp-Param-* header per x-mcp-header of
// inputSchema whose argument is present, the call's client capabilities in _meta and, on a retry,
// its inputResponses and requestState; the classic era sends none of these.
func (c *Client) CallTool(ctx context.Context, t kernel.UpstreamTarget, call kernel.UpstreamCall) (kernel.UpstreamCallAnswer, error) {
	args := bytes.TrimSpace(call.Arguments)
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}
	if !json.Valid(args) {
		return kernel.UpstreamCallAnswer{}, errors.New("upstream: arguments are not valid JSON") // the caller's bug, nothing was sent
	}
	var answer kernel.UpstreamCallAnswer
	_, err := c.run(ctx, "tools/call "+call.Name, t, eraOfStored(t.Protocol), true, func(s *session) error {
		params := callParams{Name: call.Name, Arguments: args}
		var headers map[string]string
		if s.modern {
			bindings, _ := paramBindings(call.InputSchema) // an invalid schema binds nothing (the sync dropped its tool)
			headers = paramHeaders(bindings, args)
			headers["Mcp-Name"] = encodeHeaderValue(call.Name)
			s.capabilities = call.ClientCapabilities
			params.InputResponses = bytes.TrimSpace(call.InputResponses)
			if call.RequestState.IsSet() {
				state := call.RequestState.Reveal()
				params.RequestState = &state
			}
		}
		res, err := s.callWith("tools/call", params, headers)
		if err != nil {
			return err
		}
		if trimmed := bytes.TrimSpace(res); len(trimmed) == 0 || trimmed[0] != '{' {
			return errMalformed
		}
		answer = kernel.UpstreamCallAnswer{Result: res, Modern: s.modern}
		return nil
	})
	if err != nil {
		return kernel.UpstreamCallAnswer{}, err
	}
	return answer, nil
}

// errNotModern is a task request to an upstream whose cached era is the classic one.
var errNotModern = errors.New("upstream: the tasks extension needs the 2026-07-28 era")

// TaskRequest sends a request of the tasks extension in the modern era only, with Mcp-Name set to
// params.taskId: no probe, no
// fallback and no re-probe (a task exists only on a modern upstream), on a connection of its own
// within the target's deadline and byte budget, failures classified as CallTool's.
func (c *Client) TaskRequest(ctx context.Context, t kernel.UpstreamTarget, method string, params, caps json.RawMessage) (json.RawMessage, error) {
	switch method {
	case kernel.TaskMethodGet, kernel.TaskMethodUpdate, kernel.TaskMethodCancel:
	default:
		return nil, fmt.Errorf("upstream: %q is not a task method", method) // the caller's bug, nothing was sent
	}
	params = bytes.TrimSpace(params)
	if len(params) == 0 || params[0] != '{' || !json.Valid(params) {
		return nil, errors.New("upstream: task params are not a JSON object") // the caller's bug, nothing was sent
	}
	// The extension's routing header: Mcp-Name carries params.taskId, so that intermediaries can
	// route the request to the instance holding the task ("Streamable HTTP: Routing Headers").
	var p struct {
		TaskID *string `json:"taskId"`
	}
	if json.Unmarshal(params, &p) != nil || p.TaskID == nil {
		return nil, errors.New("upstream: task params have no string taskId") // the caller's bug, nothing was sent
	}
	headers := map[string]string{"Mcp-Name": encodeHeaderValue(*p.TaskID)}
	var result json.RawMessage
	_, err := c.run(ctx, method, t, eraModernOnly, false, func(s *session) error {
		s.capabilities = caps
		res, err := s.callWith(method, params, headers)
		if err != nil {
			return err
		}
		if trimmed := bytes.TrimSpace(res); len(trimmed) == 0 || trimmed[0] != '{' {
			return errMalformed
		}
		result = res
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// callParams are the params of tools/call; the last two are a retry's, modern era only.
type callParams struct {
	Name           string          `json:"name"`
	Arguments      json.RawMessage `json:"arguments"`
	InputResponses json.RawMessage `json:"inputResponses,omitempty"`
	RequestState   *string         `json:"requestState,omitempty"`
}

// run is one operation inside one deadline and one byte budget, in the era given (eraUnknown:
// probe first, see converse). With follow (a call) the era cached for the URL, when there is one,
// replaces start. It returns the era it spoke and the failure classified (see classify); an
// unsupported-version answer is returned as the port's error as it is. The whole of it, the wait for
// its bodies included, is one client span called name, whose trace context the operation forwards.
func (c *Client) run(ctx context.Context, name string, t kernel.UpstreamTarget, start era, follow bool, fn func(*session) error) (era, error) {
	caller, _ := kernel.TraceContextOf(ctx)
	ctx, span := c.tracer.Start(ctx, name, kernel.SpanClient, serverAttrs(t.URL)...)
	// A span takes over the tracestate of the span around it, also when a sync cleared ctx's trace
	// context: the upstream gets only the one ctx carried.
	forwarded, _ := kernel.TraceContextOf(ctx)
	forwarded.Tracestate = caller.Tracestate
	ctx = kernel.WithTraceContext(ctx, forwarded)
	failure := failurePanic
	defer func() { endSpan(span, failure) }()
	used, err := c.operate(ctx, span, t, start, follow, fn)
	failure = operationFailure(err)
	return used, err
}

// operate is run inside its span, on which it puts the protocol version spoken.
func (c *Client) operate(parent context.Context, span kernel.Span, t kernel.UpstreamTarget, start era, follow bool, fn func(*session) error) (era, error) {
	if err := parent.Err(); err != nil {
		return start, cancelled(err)
	}
	if u, err := url.Parse(t.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return start, kernel.NewUpstreamError(kernel.UpstreamTransport)
	}
	opCtx, cancel := context.WithTimeoutCause(parent, t.Timeout, errOperationTimeout)
	defer cancel()
	op := &operation{ctx: opCtx, cancel: cancel, headers: maps(t.Headers), limit: t.MaxResponseBytes, tracer: c.tracer}
	op.trace, _ = kernel.TraceContextOf(parent)
	entry := c.pool.entry(t.URL)
	client := newHTTPClient(op, entry.tr)
	if follow {
		if cached := c.pool.eraOf(entry); cached != eraUnknown {
			start = cached
		}
	}

	var used era
	var err error
	if start == eraModernOnly {
		used, err = eraModern, errNotModern
		if c.pool.eraOf(entry) != eraLegacy {
			err = c.speak(op, client, t.URL, eraModern, fn)
		}
	} else {
		used, err = c.converse(op, client, t.URL, start, entry, fn)
	}
	if op.spoken != "" {
		span.Set(kernel.AttrString("mcp.protocol.version", op.spoken))
	}
	// The deferred cancel would abort a body the SDK is still draining (the final chunk of an SSE
	// answer) and lose its connection: wait for it first, briefly (drainWait).
	op.waitBodies()
	c.endSessionOf(t.URL, op) // in the background: the caller never waits for it
	if err != nil {
		var unsupported *kernel.UpstreamError
		if errors.As(err, &unsupported) {
			return used, unsupported
		}
		return used, c.classify(parent, err, op)
	}
	return used, nil
}

// converse speaks to the upstream in the era given. eraUnknown probes first (detectThen). An era
// assumed (cached or stored) that fails in a way that points at the other era (reprobeTrigger) is
// probed once: a different verdict goes on in that era, and since every trigger is a refusal
// before execution, the request is sent again there; the same verdict leaves the first failure as
// the operation's answer. Every verdict is cached for the URL.
func (c *Client) converse(op *operation, client *http.Client, endpoint string, start era, entry *pooled, fn func(*session) error) (era, error) {
	if start == eraUnknown {
		return c.detectThen(op, client, endpoint, entry, eraUnknown, nil, fn)
	}
	err := c.speak(op, client, endpoint, start, fn)
	if err == nil || !reprobeTrigger(start, err, op) {
		return start, err
	}
	return c.detectThen(op, client, endpoint, entry, start, err, fn)
}

// detectThen probes on a modern connection (detect) and caches the verdict. A modern verdict goes
// on over that connection; a legacy one closes it and opens a fresh legacy one in the same
// operation (deadline, budget, pooled transport and guard), whose initialize goes out as it always
// did. A verdict equal to assumed (a re-probe that found the era it doubted) returns failure, the
// first attempt's, without sending anything more. A failed probe is the operation's failure.
func (c *Client) detectThen(op *operation, client *http.Client, endpoint string, entry *pooled, assumed era, failure error, fn func(*session) error) (era, error) {
	conn, err := connect(op, client, endpoint, noRetries)
	if err != nil {
		return assumed, err
	}
	op.protocol.Store(nil)
	op.spoken = "" // an era that needs a probe is not known
	s := &session{conn: conn, op: op, modern: true, toolsCapability: true}
	v, err := c.detect(s)
	if err != nil {
		_ = conn.Close()
		return assumed, err
	}
	c.pool.remember(entry, v.era)
	if v.era == eraModern {
		op.spoken = modernVersion
	}
	switch v.era {
	case assumed:
		_ = conn.Close()
		return assumed, failure
	case eraModern:
		err = fn(s)
		_ = conn.Close()
		return eraModern, err
	}
	_ = conn.Close()
	return eraLegacy, c.speak(op, client, endpoint, eraLegacy, fn)
}

// speak runs fn in a known era on a connection of its own: modern without a handshake, legacy
// after initialize (a failure of initialize itself is an *initializeError). Connections are closed
// before it returns (the SDK's session-ending DELETE is refused by the guard; run ends a legacy
// session afterwards, in the background, endsession.go, also one a fallback or re-probe opened).
func (c *Client) speak(op *operation, client *http.Client, endpoint string, e era, fn func(*session) error) error {
	op.protocol.Store(nil) // the modern era sends its own; initialize goes without one, as it always did
	if e == eraModern {
		conn, err := connect(op, client, endpoint, noRetries)
		if err != nil {
			return err
		}
		err = fn(&session{conn: conn, op: op, modern: true, toolsCapability: true})
		_ = conn.Close()
		return err
	}
	conn, err := connect(op, client, endpoint, maxRetries)
	if err != nil {
		return err
	}
	s := &session{conn: conn, op: op}
	err = c.handshake(s)
	if err == nil {
		err = fn(s)
	}
	_ = conn.Close()
	return err
}

// initializeError is a legacy initialize refused: the one legacy failure that may re-probe.
type initializeError struct{ err error }

func (e *initializeError) Error() string { return e.err.Error() }
func (e *initializeError) Unwrap() error { return e.err }

// reprobeTrigger reports whether a failure of the era assumed points at the other era (coordinator
// ruling 2026-12-11). Modern: the request got a 4xx other than 401 and 429 whose body is no
// JSON-RPC error (HTML, text, empty, unparsable), or a -32022 whose data.supported names no known
// modern version, or HTTP 400 with -32000 (a TypeScript-SDK legacy server's "Server not
// initialized"; ruling 2) or -32600 (a Python-SDK legacy server's refusal of a request without its
// session or with a version it does not support; ruling 3: a modern server answering -32600 costs
// one probe that finds the same era, and nothing is re-sent). Legacy: initialize got a 400 carrying
// -32020, -32021 or -32022. Nothing else (a 4xx with another JSON-RPC error, a 429, a 5xx, the
// deadline, the byte limit, no answer) is.
func reprobeTrigger(assumed era, err error, op *operation) bool {
	if op.tooLarge.Load() || op.unauthorized.Load() || op.ctx.Err() != nil {
		return false
	}
	status := int(op.status.Load())
	code, data, isRPC := rpcErrorOf(err, op)
	switch assumed {
	case eraModern:
		if isRPC {
			// -32000 and -32600 at 400 are the TypeScript and Python SDKs' legacy refusals
			return (code == -32022 && supportedVerdict(data).era != eraModern) ||
				((code == -32000 || code == -32600) && status == http.StatusBadRequest)
		}
		return status >= 400 && status < 500 && status != http.StatusUnauthorized && status != http.StatusTooManyRequests
	case eraLegacy:
		var ie *initializeError
		return errors.As(err, &ie) && isRPC && status == http.StatusBadRequest && (code == -32020 || code == -32021 || code == -32022)
	}
	return false
}

// rpcErrorOf reads the JSON-RPC error of a failed request: one answered with a 2xx (*rpcError), or
// the body of its 4xx answer (not a 429) as the guard read it (operation.wireErr). The SDK's own error
// chain is not read for the latter: it carries a *jsonrpc.Error of its own (its "rejected by
// transport" sentinel) for a body that is no JSON-RPC error at all.
func rpcErrorOf(err error, op *operation) (int, json.RawMessage, bool) {
	var rpc *rpcError
	if errors.As(err, &rpc) {
		return rpc.code, rpc.data, true
	}
	if w := op.wireErr.Load(); w != nil {
		return w.code, w.data, true
	}
	return 0, nil, false
}

func connect(op *operation, client *http.Client, endpoint string, retries int) (mcp.Connection, error) {
	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           client,
		MaxRetries:           retries,
		DisableStandaloneSSE: true,
		MaxEventSize:         -1, // the byte budget bounds it
	}
	return transport.Connect(op.ctx)
}

// errProbeFailed is a probe answered with a 5xx or a 429: a transport failure, no fallback.
var errProbeFailed = errors.New("probe failed")

// detect sends the server/discover probe and judges its answer (classifyProbe). A 401, the
// deadline, the byte limit and a failure that brought no HTTP answer are the operation's failure;
// a verdict of no known version is kernel.UnsupportedProtocolError. A modern DiscoverResult gives
// the tools capability (missing or null: no tools); a modern error answer gives none, so tools
// are asked for.
func (c *Client) detect(s *session) (probeVerdict, error) {
	op := s.op
	res, err := s.call("server/discover", nil)
	if op.tooLarge.Load() || op.unauthorized.Load() || op.ctx.Err() != nil {
		if err == nil {
			err = errProbeFailed
		}
		return probeVerdict{}, err
	}
	a := probeAnswer{status: int(op.status.Load())}
	if err == nil {
		a.result = res
	} else if code, data, ok := rpcErrorOf(err, op); ok {
		a.rpcCode, a.rpcData = &code, data
	} else if a.status == 0 {
		return probeVerdict{}, err // no HTTP answer: the network's failure
	} else {
		a.unparsable = true
	}
	v := classifyProbe(a)
	switch {
	case v.unsupported != nil:
		return v, kernel.UnsupportedProtocolError(v.unsupported)
	case v.era == eraUnknown:
		return v, errProbeFailed
	case v.era == eraModern && a.result != nil:
		var discovered struct {
			Capabilities struct {
				Tools json.RawMessage `json:"tools"`
			} `json:"capabilities"`
		}
		_ = json.Unmarshal(a.result, &discovered) // classifyProbe read it as an object
		s.toolsCapability, s.toolsListChanged = toolsCapsOf(discovered.Capabilities.Tools)
	}
	return v, nil
}

func maps(h kernel.UpstreamHeaders) kernel.UpstreamHeaders {
	out := make(kernel.UpstreamHeaders, len(h))
	for k, v := range h {
		out[k] = v
	}
	return out
}

// handshake is initialize and the initialized notification, the exchange of the TypeScript
// client's legacy mode.
func (c *Client) handshake(s *session) error {
	res, err := s.call("initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": clientName, "version": clientVersion},
	})
	if err != nil {
		return &initializeError{err}
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools json.RawMessage `json:"tools"`
		} `json:"capabilities"`
	}
	if json.Unmarshal(res, &init) != nil || !slices.Contains(supportedVersions, init.ProtocolVersion) {
		return errMalformed
	}
	s.toolsCapability, s.toolsListChanged = toolsCapsOf(init.Capabilities.Tools)
	pv := init.ProtocolVersion
	s.op.protocol.Store(&pv)
	s.op.spoken = pv
	return s.conn.Write(s.op.ctx, &jsonrpc.Request{Method: "notifications/initialized"})
}

// rpcError is a JSON-RPC error upstream answered a request with.
type rpcError struct {
	code    int
	message string
	data    json.RawMessage
}

func (e *rpcError) Error() string { return "json-rpc error" }

func cancelled(err error) error { return fmt.Errorf("upstream operation cancelled: %w", err) }

// classify maps a failure to the port's error. Order, as in the TypeScript client: the byte limit,
// a 401 seen on any request, the deadline, then a JSON-RPC error answer, and everything else is a
// transport failure (a JSON-RPC error that came with a non-2xx status included).
// The caller's own cancellation or deadline is not an upstream failure: it is returned as the
// context's error, wrapped, so the caller can tell it from an upstream timeout.
func (c *Client) classify(parent context.Context, err error, op *operation) error {
	switch {
	case op.tooLarge.Load():
		return kernel.NewUpstreamError(kernel.UpstreamTooLarge)
	case op.unauthorized.Load():
		return kernel.NewUpstreamError(kernel.UpstreamUnauthorized)
	case parent.Err() != nil:
		return cancelled(parent.Err())
	case errors.Is(op.ctx.Err(), context.DeadlineExceeded):
		return kernel.NewUpstreamError(kernel.UpstreamTimeout)
	}
	// A JSON-RPC error that came with a non-2xx status never reaches here as an rpcError: the SDK
	// reports it from Write as its own error, which is a transport failure below.
	var rpc *rpcError
	if errors.As(err, &rpc) {
		return kernel.RejectedUpstreamError(rpc.code, rpc.message)
	}
	return kernel.NewUpstreamError(kernel.UpstreamTransport)
}

// session is the JSON-RPC conversation over the SDK's connection.
type session struct {
	conn            mcp.Connection
	op              *operation
	modern          bool // 2026-07-28: _meta in params and the protocol headers on every request
	next            int64
	toolsCapability bool
	// toolsListChanged: capabilities.tools.listChanged was true (design Part H); false for a modern
	// verdict from an error code, which read no capabilities
	toolsListChanged bool
	serverRequests   int
	// capabilities is the clientCapabilities object the modern requests of the operation declare
	// from now on (nil: {}).
	capabilities json.RawMessage
}

// toolsCapsOf reads capabilities.tools: present as the TypeScript client judges it (a missing or
// null tools capability means "no tools"), and whether its listChanged is the JSON true.
func toolsCapsOf(raw json.RawMessage) (present, listChanged bool) {
	present = len(raw) > 0 && string(raw) != "null"
	var caps struct {
		ListChanged json.RawMessage `json:"listChanged"`
	}
	if present && json.Unmarshal(raw, &caps) == nil {
		listChanged = string(caps.ListChanged) == "true"
	}
	return present, listChanged
}

// call sends a request and waits for its answer: the raw result, or an *rpcError. Requests and
// notifications upstream sends meanwhile are not ours to serve: a ping is answered, anything
// else is "Method not found" (the client declares no capabilities), at most maxServerRequests times.
func (s *session) call(method string, params any) (json.RawMessage, error) {
	return s.callWith(method, params, nil)
}

// callWith is call with the request's own protocol headers (modern era only; MCP-Protocol-Version
// and Mcp-Method are added to them). In the modern era params, an object, gains _meta. The request
// and its answer are one upstream.request span.
func (s *session) callWith(method string, params any, headers map[string]string) (json.RawMessage, error) {
	s.next++
	id, err := jsonrpc.MakeID(float64(s.next))
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if params != nil {
		if raw, err = marshal(params); err != nil {
			return nil, err
		}
	}
	ctx := s.op.ctx
	if s.modern {
		raw = withMetaCaps(raw, s.op.trace, s.capabilities)
		h := map[string]string{"Mcp-Protocol-Version": modernVersion, "Mcp-Method": method}
		for k, v := range headers {
			h[k] = v
		}
		ctx = context.WithValue(ctx, eraHeadersKey{}, h)
	}
	s.op.status.Store(0) // the status and error body of this request alone
	s.op.answered.Store(0)
	s.op.wireErr.Store(nil)

	// The span's context goes nowhere: the upstream gets the operation's.
	_, span := kernel.TracerOr(s.op.tracer).Start(s.op.ctx, "upstream.request", kernel.SpanInternal, kernel.AttrString("mcp.method.name", method))
	failure := failurePanic
	defer func() {
		if status := s.op.answered.Load(); status != 0 {
			span.Set(kernel.AttrInt("http.response.status_code", status))
		}
		endSpan(span, failure)
	}()
	res, err := s.exchange(ctx, id, method, raw)
	failure = requestFailure(s.op, err)
	var rpc *rpcError
	if s.modern && method != "server/discover" && (err == nil || errors.As(err, &rpc)) {
		s.op.spoken = modernVersion // answered in it (what a probe's answer means is the verdict's to say)
	}
	return res, err
}

// exchange writes one request and reads until its answer.
func (s *session) exchange(ctx context.Context, id jsonrpc.ID, method string, raw json.RawMessage) (json.RawMessage, error) {
	if err := s.conn.Write(ctx, &jsonrpc.Request{ID: id, Method: method, Params: raw}); err != nil {
		return nil, err
	}
	for {
		msg, err := s.conn.Read(s.op.ctx)
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *jsonrpc.Response:
			if m.ID != id {
				continue
			}
			if m.Error != nil {
				var we *jsonrpc.Error
				if !errors.As(m.Error, &we) {
					return nil, errMalformed
				}
				return nil, &rpcError{code: int(we.Code), message: we.Message, data: we.Data}
			}
			if len(m.Result) == 0 {
				return nil, errMalformed
			}
			return m.Result, nil
		case *jsonrpc.Request:
			if m.IsCall() {
				if s.serverRequests++; s.serverRequests > maxServerRequests {
					return nil, errMalformed // upstream asks more than a client without capabilities answers
				}
				go s.reply(m) // off the read loop: a slow or hung reply must not hold the operation
			}
		}
	}
}

func (s *session) reply(req *jsonrpc.Request) {
	resp := &jsonrpc.Response{ID: req.ID, Result: json.RawMessage("{}")}
	if req.Method != "ping" {
		// what the TypeScript SDK answers a request it has no handler for
		resp = &jsonrpc.Response{ID: req.ID, Error: &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "Method not found"}}
	}
	// Bounded by the operation's context; best effort (the transport turns the answer into a 202).
	ctx := context.WithValue(s.op.ctx, replyKey{}, true)
	if s.modern {
		ctx = context.WithValue(ctx, eraHeadersKey{}, map[string]string{"Mcp-Protocol-Version": modernVersion})
	}
	_ = s.conn.Write(ctx, resp)
}

// metaJSON is modernMeta, encoded once.
var metaJSON = func() json.RawMessage {
	raw, err := marshal(modernMeta())
	if err != nil {
		panic(err)
	}
	return raw
}()

// withMeta adds "_meta" as the last member of a params object (nil: an object of _meta alone).
// The members before it keep their bytes (the agent's arguments included). A call's trace context
// (design Part F) follows the three protocol keys as "traceparent" and, when kept, "tracestate".
func withMeta(params json.RawMessage, tc kernel.TraceContext) json.RawMessage {
	inner := bytes.TrimSpace(params)
	if len(inner) >= 2 {
		inner = bytes.TrimSpace(inner[1 : len(inner)-1])
	}
	meta := metaJSON
	if tc.Traceparent != "" {
		meta = withTraceMeta(tc)
	}
	return objectWithMeta(inner, meta)
}

// objectWithMeta is the JSON object of inner's members (the bytes between a params object's braces,
// possibly empty) followed by "_meta": meta. It grows by append, with no size computed up front.
func objectWithMeta(inner, meta []byte) json.RawMessage {
	out := []byte{'{'}
	if len(inner) > 0 {
		out = append(out, inner...)
		out = append(out, ',')
	}
	out = append(out, `"_meta":`...)
	out = append(out, meta...)
	return append(out, '}')
}

// withTraceMeta is metaJSON with the trace context's keys appended.
func withTraceMeta(tc kernel.TraceContext) json.RawMessage {
	out := append([]byte(nil), metaJSON[:len(metaJSON)-1]...)
	for _, kv := range [][2]string{{"traceparent", tc.Traceparent}, {"tracestate", tc.Tracestate}} {
		if kv[1] == "" {
			continue
		}
		v, _ := marshal(kv[1]) // a string always encodes
		out = append(out, `,"`+kv[0]+`":`...)
		out = append(out, v...)
	}
	return append(out, '}')
}

// withMetaCaps is withMeta declaring caps as the client's capabilities (nil: withMeta as is), with
// the trace context's keys as withMeta writes them.
func withMetaCaps(params json.RawMessage, tc kernel.TraceContext, caps json.RawMessage) json.RawMessage {
	caps = bytes.TrimSpace(caps)
	if len(caps) == 0 {
		return withMeta(params, tc)
	}
	m := modernMeta()
	m["io.modelcontextprotocol/clientCapabilities"] = json.RawMessage(caps)
	if tc.Traceparent != "" {
		m["traceparent"] = tc.Traceparent
		if tc.Tracestate != "" {
			m["tracestate"] = tc.Tracestate
		}
	}
	meta, err := marshal(m)
	if err != nil {
		return withMeta(params, tc) // caps is not JSON: the caller's bug; declare nothing
	}
	inner := bytes.TrimSpace(params)
	if len(inner) >= 2 {
		inner = bytes.TrimSpace(inner[1 : len(inner)-1])
	}
	return objectWithMeta(inner, meta)
}

// marshal is json.Marshal without HTML escaping, so a raw value goes out as it came in.
func marshal(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
