package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A request the fake received. RPC is the JSON-RPC method of a POST ("(response)" for a
// JSON-RPC response sent back by the client, "" for GET and DELETE).
type seen struct {
	HTTP   string
	Host   string
	RPC    string
	Header http.Header
	Body   []byte
}

// fake is a hand-written MCP server over Streamable HTTP with failure modes. It is raw on purpose:
// the SDK's server cannot be told to misbehave.
type fake struct {
	srv *httptest.Server

	mu       sync.Mutex
	reqs     []seen
	cfg      cfg
	written  atomic.Int64  // bytes streamed for hugeBody
	executed atomic.Int64  // tools/call requests the fake ran (not refused before execution)
	replies  chan struct{} // one signal per JSON-RPC response the client sent
}

// cfg is what the fake does; changed through set.
type cfg struct {
	tools    []json.RawMessage // raw tool objects, served as given
	pageSize int               // tools per page; 0 = one page
	endless  bool              // every page carries a nextCursor
	sse      bool              // answer POSTs as text/event-stream
	session  string            // issue this Mcp-Session-Id on initialize
	protocol string            // protocolVersion answered by initialize ("" = the one asked)

	// call result, served as given (nil: an echo of the arguments)
	callResult json.RawMessage
	// the result of tasks/get, tasks/update and tasks/cancel, served as given (nil: {"resultType":"complete"})
	taskResult json.RawMessage
	// A failure applied to every request whose RPC method is failOn ("*": all).
	failOn     string
	failStatus int    // HTTP status; 0: none
	failBody   string // body sent with failStatus
	redirectTo string // 307 to this URL
	rpcErr     *rpcErr
	rpcErrOn   string        // the RPC method it answers with the error ("" = all)
	rpcErrHTTP int           // status the JSON-RPC error is sent with (0: 200)
	delay      time.Duration // before answering tools/list and tools/call
	hangDelete bool          // never answer the session-ending DELETE
	drop       bool          // close the connection on tools/call
	serverReqs int           // SSE only: this many server-to-client requests before the answer
	hangReply  bool          // never answer a JSON-RPC response sent by the client
	repeat     bool          // every page: the first tools and nextCursor "X"
	emptyCur   bool          // every page carries "nextCursor": ""
	noTools    bool          // initialize without capabilities.tools
	caps       string        // the capabilities object of initialize and server/discover ("" = {"tools":{}})
	hugeBody   int64         // stream this many bytes as the answer to tools/call
	declared   int64         // Content-Length announced for hugeBody (0: chunked)
	// SSE only: after the event that answers tools/call, flush and wait this long before the
	// chunked body ends, as a server whose last chunk goes out in a later packet
	tail time.Duration

	// The protocol era. Default: a legacy server whose server/discover falls through to the
	// "unknown method" 400 of every unknown method.
	modern   bool   // modern only: initialize refused with 400 -32022, requests need 2026-07-28
	dual     bool   // server/discover lists both eras, initialize works too
	discover string // legacy only, how server/discover is refused: 404html, 405, rpc-json, rpc-sse
	// server/discover answered with this whole body (JSON) and status instead (0: not set)
	discoverStatus int
	discoverBody   string
	discoverResult string        // the DiscoverResult served by a modern or dual server ("" = default)
	discoverDelay  time.Duration // before answering server/discover
	// legacy only: tools/* without the session initialize issued are refused with 400 plain text,
	// as a stateful legacy server refuses a request that skipped the handshake
	requireSession bool
	// with requireSession: the refusal is the TypeScript SDK's JSON body (HTTP 400, -32000) instead
	tsNotInitialized bool
	// with requireSession: the refusal is the Python SDK's JSON body (HTTP 400, -32600) instead
	pyBadRequest bool
	// SSE only: tools/call answered with one event carrying an id (a notification), then the
	// connection is cut, so a client that resumes would follow with a GET and Last-Event-ID
	cutAfterEvent bool
}

type rpcErr struct {
	Code    int
	Message string
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{replies: make(chan struct{}, 1024)}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) url() string { return f.srv.URL + "/mcp" }

func (f *fake) requests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.reqs...)
}

// methods lists "HTTP RPC" per request, e.g. "POST initialize", "DELETE".
func (f *fake) methods() []string {
	var out []string
	for _, r := range f.requests() {
		if r.RPC == "" {
			out = append(out, r.HTTP)
		} else {
			out = append(out, r.HTTP+" "+r.RPC)
		}
	}
	return out
}

func (f *fake) count(rpc string) int {
	n := 0
	for _, r := range f.requests() {
		if r.RPC == rpc {
			n++
		}
	}
	return n
}

func (f *fake) set(fn func(*cfg)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.cfg)
}

type rpcIn struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Error  json.RawMessage `json:"error"`
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var in rpcIn
	_ = json.Unmarshal(body, &in)
	rpc := in.Method
	if r.Method == http.MethodPost && rpc == "" {
		rpc = "(response)"
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, seen{HTTP: r.Method, Host: r.Host, RPC: rpc, Header: r.Header.Clone(), Body: body})
	c := f.cfg // a copy; the lock is released below
	f.mu.Unlock()
	if rpc == "(response)" {
		f.replies <- struct{}{}
	}

	if c.redirectTo != "" && (c.failOn == "" || c.failOn == "*" || c.failOn == rpc) {
		w.Header().Set("Location", c.redirectTo)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	if c.failStatus != 0 && (c.failOn == "*" || c.failOn == rpc || (c.failOn == "" && r.Method == http.MethodPost)) {
		if c.failStatus == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		}
		w.WriteHeader(c.failStatus)
		_, _ = io.WriteString(w, c.failBody)
		return
	}
	switch r.Method {
	case http.MethodGet:
		http.Error(w, "no stream", http.StatusMethodNotAllowed)
		return
	case http.MethodDelete:
		if c.hangDelete {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch in.Method {
	case "":
		if c.hangReply {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusAccepted) // a JSON-RPC response from the client
	case "server/discover":
		f.hold(r, c.discoverDelay)
		f.discover(r.Context(), w, c, in.ID)
	case "initialize":
		if c.modern {
			f.raw(w, http.StatusBadRequest, "application/json",
				fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2026-07-28"],"requested":"2025-11-25"}}}`, in.ID))
			return
		}
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(in.Params, &p)
		pv := c.protocol
		if pv == "" {
			pv = p.ProtocolVersion
		}
		if c.session != "" {
			w.Header().Set("Mcp-Session-Id", c.session)
		}
		caps := capsOf(c)
		f.answer(r.Context(), w, c, in.Method, in.ID, fmt.Sprintf(`{"protocolVersion":%q,"capabilities":%s,"serverInfo":{"name":"fake","version":"1"}}`, pv, caps))
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		if f.refuseLegacyRequest(w, c, r, in.Method, in.ID) {
			return
		}
		f.hold(r, c.delay)
		f.answer(r.Context(), w, c, in.Method, in.ID, f.page(c, in.Params))
	case "tools/call":
		if f.refuseLegacyRequest(w, c, r, in.Method, in.ID) {
			return
		}
		f.hold(r, c.delay)
		if c.drop {
			hj, _ := w.(http.Hijacker)
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		if c.cutAfterEvent {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "id: ev-1\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\",\"data\":\"x\"}}\n\n")
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			panic(http.ErrAbortHandler) // the connection is cut, the chunked body never ends
		}
		if c.hugeBody > 0 {
			f.stream(w, c, in.ID)
			return
		}
		f.executed.Add(1)
		res := c.callResult
		if res == nil {
			var p struct {
				Arguments json.RawMessage `json:"arguments"`
			}
			_ = json.Unmarshal(in.Params, &p)
			res = json.RawMessage(fmt.Sprintf(`{"content":[{"type":"text","text":%q}]}`, string(p.Arguments)))
		}
		f.answer(r.Context(), w, c, in.Method, in.ID, string(res))
	case "tasks/get", "tasks/update", "tasks/cancel":
		if !c.modern && !c.dual {
			http.Error(w, "unknown method", http.StatusBadRequest)
			return
		}
		res := c.taskResult
		if res == nil {
			res = json.RawMessage(`{"resultType":"complete"}`)
		}
		f.answer(r.Context(), w, c, in.Method, in.ID, string(res))
	default:
		http.Error(w, "unknown method", http.StatusBadRequest)
	}
}

func (f *fake) hold(r *http.Request, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-r.Context().Done():
	}
}

// page serves the page asked for by params.cursor: the cursor is the index of the first tool.
func (f *fake) page(c cfg, params json.RawMessage) string {
	var p struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(params, &p)
	start := 0
	if p.Cursor != "" && !c.repeat {
		start, _ = strconv.Atoi(p.Cursor)
	}
	end := len(c.tools)
	if c.endless {
		// a new page under a new cursor for ever
		return fmt.Sprintf(`{"tools":[%s],"nextCursor":"%d"}`, c.tools[start%len(c.tools)], start+1)
	}
	if c.pageSize > 0 {
		end = min(start+c.pageSize, end)
	}
	if start > end {
		start = end
	}
	parts := make([][]byte, 0, end-start)
	for _, t := range c.tools[start:end] {
		parts = append(parts, t)
	}
	out := `{"tools":[` + string(bytes.Join(parts, []byte(","))) + `]`
	switch {
	case c.repeat:
		out += `,"nextCursor":"X"`
	case c.emptyCur:
		out += `,"nextCursor":""`
	case c.endless:
		out += fmt.Sprintf(`,"nextCursor":"%d"`, end)
	case end < len(c.tools):
		out += fmt.Sprintf(`,"nextCursor":"%d"`, end)
	}
	if c.modern || c.dual {
		// what a 2026-07-28 result carries beside the page; the client ignores it
		out += `,"resultType":"complete","ttlMs":60000,"_meta":{"io.example/x":1}`
	}
	return out + `}`
}

// answer sends the JSON-RPC answer to the request: a result, or the configured error.
func (f *fake) answer(ctx context.Context, w http.ResponseWriter, c cfg, rpc string, id json.RawMessage, result string) {
	var msg string
	status := http.StatusOK
	if c.rpcErr != nil && (c.rpcErrOn == "" || c.rpcErrOn == rpc) {
		msg = fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":%d,"message":%q}}`, id, c.rpcErr.Code, c.rpcErr.Message)
		if c.rpcErrHTTP != 0 {
			status = c.rpcErrHTTP
		}
	} else {
		msg = fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, id, result)
	}
	if c.sse {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(status)
		for i := 1; rpc == "tools/call" && i <= c.serverReqs; i++ {
			_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":\"srv-%d\",\"method\":\"sampling/createMessage\",\"params\":{}}\n\n", i)
		}
		if c.serverReqs > 0 && rpc == "tools/call" {
			// let the client's answers arrive before the result ends the operation
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			timeout := time.After(3 * time.Second)
			for n := 0; n < c.serverReqs; n++ {
				select {
				case <-f.replies:
				case <-ctx.Done():
					n = c.serverReqs
				case <-timeout:
					n = c.serverReqs
				}
			}
		}
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
		if c.tail > 0 && rpc == "tools/call" {
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			t := time.NewTimer(c.tail)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
			}
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(msg)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg)
}

// stream sends hugeBody bytes of one JSON answer in chunks until the client stops reading.
func (f *fake) stream(w http.ResponseWriter, c cfg, id json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	if c.declared > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(c.declared, 10))
	}
	head := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"`, id)
	_, _ = io.WriteString(w, head)
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	fl, _ := w.(http.Flusher)
	for f.written.Load() < c.hugeBody {
		n, err := w.Write(chunk)
		f.written.Add(int64(n))
		if err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
	}
}

// raw sends a whole body with a status and content type.
func (f *fake) raw(w http.ResponseWriter, status int, contentType, body string) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// refuseLegacyRequest is a modern-only server refusing a request that does not carry the modern
// headers (HeaderMismatch, at 400), or a strict legacy server refusing one without its session.
func (f *fake) refuseLegacyRequest(w http.ResponseWriter, c cfg, r *http.Request, method string, id json.RawMessage) bool {
	if c.requireSession && !c.modern && (c.session == "" || r.Header.Get("Mcp-Session-Id") != c.session) {
		if c.tsNotInitialized {
			f.raw(w, http.StatusBadRequest, "application/json",
				`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Server not initialized"},"id":null}`)
			return true
		}
		if c.pyBadRequest {
			f.raw(w, http.StatusBadRequest, "application/json",
				`{"jsonrpc":"2.0","id":"server-error","error":{"code":-32600,"message":"Bad Request: No valid session ID provided"}}`)
			return true
		}
		f.raw(w, http.StatusBadRequest, "text/plain; charset=utf-8", "Bad Request: no valid session")
		return true
	}
	h := r.Header
	if !c.modern || (h.Get("Mcp-Protocol-Version") == "2026-07-28" && h.Get("Mcp-Method") == method &&
		(method != "tools/call" || h.Get("Mcp-Name") != "")) {
		return false
	}
	f.raw(w, http.StatusBadRequest, "application/json",
		fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32020,"message":"Header mismatch"}}`, id))
	return true
}

// discover answers server/discover as the configured era does.
func (f *fake) discover(ctx context.Context, w http.ResponseWriter, c cfg, id json.RawMessage) {
	if c.discoverStatus != 0 {
		f.raw(w, c.discoverStatus, "application/json", c.discoverBody)
		return
	}
	if c.modern || c.dual {
		res := c.discoverResult
		if res == "" {
			versions := `["2026-07-28"]`
			if c.dual {
				versions = `["2026-07-28","2025-11-25","2025-06-18"]`
			}
			caps := capsOf(c)
			res = fmt.Sprintf(`{"supportedVersions":%s,"capabilities":%s,"serverInfo":{"name":"fake","version":"1"},"resultType":"complete"}`, versions, caps)
		}
		f.answer(ctx, w, c, "server/discover", id, res)
		return
	}
	notFound := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}`, id)
	switch c.discover {
	case "404html":
		f.raw(w, http.StatusNotFound, "text/html; charset=utf-8", "<html><body><h1>404 Not Found</h1></body></html>")
	case "405":
		f.raw(w, http.StatusMethodNotAllowed, "", "")
	case "rpc-json":
		f.raw(w, http.StatusOK, "application/json", notFound)
	case "rpc-sse":
		f.raw(w, http.StatusOK, "text/event-stream", "event: message\ndata: "+notFound+"\n\n")
	default:
		http.Error(w, "unknown method", http.StatusBadRequest)
	}
}

func capsOf(c cfg) string {
	switch {
	case c.caps != "":
		return c.caps
	case c.noTools:
		return `{}`
	}
	return `{"tools":{}}`
}
