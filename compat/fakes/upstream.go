//go:build compat

package fakes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxRequestBody = 64 << 20

// UpstreamOptions configure an upstream.
type UpstreamOptions struct {
	Tools         []Tool    // from Tools(...) or FixtureTools("gitea"|"youtrack")
	RequireHeader [2]string // name and exact value; any request without it gets 401
	PageSize      int       // tools per tools/list page; 0 = one page
	Era           Era       // the protocol eras the upstream speaks; zero = EraDual
	// ListChanged announces tools.listChanged and serves the change streams itself: a 2026-07-28
	// subscriptions/listen (acknowledged with toolsListChanged) and a classic GET event stream;
	// NotifyToolsChanged writes on every open one. Without it the tools capability says no
	// listChanged (the SDK would infer true) and GET is the SDK's.
	ListChanged bool
}

// Era is the set of MCP protocol eras a fake upstream speaks.
type Era int

const (
	// EraDual is the SDK as it is: it answers server/discover (2026-07-28) and a classic initialize.
	EraDual Era = iota
	// EraModernOnly refuses a classic initialize with HTTP 400 and the JSON-RPC error -32022
	// (unsupported protocol version, data.supported ["2026-07-28"]), as a server that implements
	// only 2026-07-28 does.
	EraModernOnly
	// EraLegacyOnly answers server/discover with HTTP 200 and the JSON-RPC error -32601 (method not
	// found, the shape of a classic server that has no such method) and refuses any other request
	// that names 2026-07-28 in MCP-Protocol-Version with HTTP 400 and a plain-text body, as a
	// classic server refuses a protocol version it does not know.
	EraLegacyOnly
)

// Request is an HTTP request the upstream received.
type Request struct {
	Method string          // the JSON-RPC method (initialize, tools/list, tools/call...); empty for GET and DELETE
	Header http.Header     // the HTTP request headers
	Params json.RawMessage // the JSON-RPC params as sent; empty when absent
}

// Call is a tools/call request the upstream received, whatever it answered.
type Call struct {
	Tool      string
	Arguments json.RawMessage // as sent; empty if the call had none
	Header    http.Header     // the HTTP request headers, including the credential
	Meta      json.RawMessage // params._meta as sent (a 2026-07-28 request); empty if none
}

// Upstream is an MCP server on Streamable HTTP (the official Go SDK) wrapped in an http.Handler
// with failure modes. tools/list serves the tools sorted by name (the SDK's order); tools/call
// answers with the arguments echoed as text and as structuredContent {"echo": ...}.
type Upstream struct {
	URL string // http://host.docker.internal:<port>/mcp

	mu          sync.Mutex
	tools       []Tool
	pageSize    int
	require     [2]string
	failStatus  int
	redirectTo  string
	delay       time.Duration
	respondSize int
	chunked     bool
	rejectCode  int
	rejectMsg   string
	rejecting   bool
	results     map[string]*mcp.CallToolResult
	rawResults  map[string]json.RawMessage
	scripts     map[string][]json.RawMessage // per tool, answered in order, the last repeats
	methods     map[string]json.RawMessage   // per JSON-RPC method (tasks/*), the result served as given
	scriptN     map[string]int
	era         Era
	listChanged bool
	streams     map[chan struct{}]bool
	calls       []Call
	requests    []Request
	listReqs    int
	sdk         http.Handler
}

// StartUpstream starts an upstream that stops with the test.
func StartUpstream(t *testing.T, o UpstreamOptions) *Upstream {
	t.Helper()
	u, err := StartUpstreamE(t.Cleanup, o)
	if err != nil {
		t.Fatalf("fake listen: %v", err)
	}
	return u
}

// StartUpstreamE is StartUpstream for a caller that is not the test goroutine (the control API of
// compat/e2e): it returns the error instead of failing the test, and registers the stop with
// cleanup (pass t.Cleanup).
func StartUpstreamE(cleanup func(func()), o UpstreamOptions) (*Upstream, error) {
	u := &Upstream{tools: append([]Tool(nil), o.Tools...), pageSize: o.PageSize, require: o.RequireHeader, era: o.Era, listChanged: o.ListChanged}
	u.sdk = mcp.NewStreamableHTTPHandler(u.newServer, &mcp.StreamableHTTPOptions{
		Stateless:                  true,           // every request sees the current tools
		DisableLocalhostProtection: true,           // the Host is host.docker.internal
		MaxRequestBodyBytes:        maxRequestBody, // large tool arguments are the gateway's to limit, not the fake's
	})
	port, err := serveE(cleanup, u)
	if err != nil {
		return nil, err
	}
	u.URL = baseURL(port) + "/mcp"
	return u, nil
}

// SetTools replaces the tools served from now on.
func (u *Upstream) SetTools(tools []Tool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tools = append([]Tool(nil), tools...)
}

// SetRequireHeader replaces the required header (name and exact value) from now on; an empty name
// lifts the requirement. Reset does not touch it, so a scenario can set it once for a server.
func (u *Upstream) SetRequireHeader(name, value string) {
	u.set(func() { u.require = [2]string{name, value} })
}

// FailWith answers every request with status, a 401 with WWW-Authenticate; 0 ends it.
func (u *Upstream) FailWith(status int) { u.set(func() { u.failStatus = status }) }

// RedirectTo answers every request 307 to url.
func (u *Upstream) RedirectTo(url string) { u.set(func() { u.redirectTo = url }) }

// Delay holds tools/list and tools/call answers for d; a caller that gives up ends the wait.
func (u *Upstream) Delay(d time.Duration) { u.set(func() { u.delay = d }) }

// RespondBytes answers tools/call with a plain JSON-RPC result whose whole HTTP body is exactly n
// bytes long (at least the size of an empty result).
func (u *Upstream) RespondBytes(n int) { u.set(func() { u.respondSize, u.chunked = n, false }) }

// RespondChunked is RespondBytes streamed: the body goes out in chunks with no Content-Length, so
// a client can only learn that it is too large by counting what arrives.
func (u *Upstream) RespondChunked(n int) { u.set(func() { u.respondSize, u.chunked = n, true }) }

// RejectCalls answers tools/call with a JSON-RPC error.
func (u *Upstream) RejectCalls(code int, msg string) {
	u.set(func() { u.rejecting, u.rejectCode, u.rejectMsg = true, code, msg })
}

// SetResult makes tools/call of the named tool answer with result as it is (content blocks,
// structuredContent, isError, _meta) instead of echoing the arguments. A nil result restores the
// echo. Reset clears every custom result.
func (u *Upstream) SetResult(tool string, result *mcp.CallToolResult) {
	u.set(func() {
		if result == nil {
			delete(u.results, tool)
			return
		}
		if u.results == nil {
			u.results = map[string]*mcp.CallToolResult{}
		}
		u.results[tool] = result
	})
}

// SetRawResult makes tools/call of the named tool answer with raw as the JSON-RPC result, byte for
// byte (HTTP 200, application/json), whatever the era: a result the SDK cannot build, such as a
// 2026-07-28 resultType "input_required". A nil raw restores the echo. Reset clears it.
func (u *Upstream) SetRawResult(tool string, raw json.RawMessage) {
	u.set(func() {
		if raw == nil {
			delete(u.rawResults, tool)
			return
		}
		if u.rawResults == nil {
			u.rawResults = map[string]json.RawMessage{}
		}
		u.rawResults[tool] = append(json.RawMessage(nil), raw...)
	})
}

// NotifyToolsChanged writes notifications/tools/list_changed on every open change stream.
func (u *Upstream) NotifyToolsChanged() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for c := range u.streams {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Streams is the number of change streams open now.
func (u *Upstream) Streams() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.streams)
}

func (u *Upstream) announces() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.listChanged
}

// listChangedEvent is the notification a change stream carries.
const listChangedEvent = "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"

// stream serves one change stream until the client leaves: a subscriptions/listen stream starts
// with its acknowledgment (the request's filter granted when it asks for toolsListChanged), a GET
// stream with nothing.
func (u *Upstream) stream(w http.ResponseWriter, r *http.Request, rpc rpcRequest) {
	c := make(chan struct{}, 8)
	u.mu.Lock()
	if u.streams == nil {
		u.streams = map[chan struct{}]bool{}
	}
	u.streams[c] = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		delete(u.streams, c)
		u.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if rpc.Method == "subscriptions/listen" {
		ack, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged",
			"params": map[string]any{
				"notifications": map[string]any{"toolsListChanged": true},
				"_meta":         map[string]any{"io.modelcontextprotocol/subscriptionId": rpc.ID},
			},
		})
		_, _ = io.WriteString(w, "data: "+string(ack)+"\n\n")
	}
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c:
			_, _ = io.WriteString(w, listChangedEvent)
			w.(http.Flusher).Flush()
		}
	}
}

// SetEra changes the eras the upstream speaks from now on. Reset does not touch it.
func (u *Upstream) SetEra(e Era) { u.set(func() { u.era = e }) }

// Calls returns the tools/call requests received since the start or the last Reset.
func (u *Upstream) Calls() []Call {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]Call, len(u.calls))
	copy(out, u.calls)
	return out
}

// ListRequests returns how many tools/list requests (pages) were received since the start or the
// last Reset, including refused ones.
func (u *Upstream) ListRequests() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.listReqs
}

// Requests returns every request received since the start or the last Reset, including refused
// ones, with its JSON-RPC method and headers.
func (u *Upstream) Requests() []Request {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]Request, len(u.requests))
	copy(out, u.requests)
	return out
}

// ScriptResults makes the successive tools/call of the named tool answer with the raws in order,
// each byte for byte as SetRawResult does; the last one repeats. No raws restores the echo. It
// wins over SetRawResult. Reset clears it.
func (u *Upstream) ScriptResults(tool string, raws ...json.RawMessage) {
	u.set(func() {
		if u.scripts == nil {
			u.scripts, u.scriptN = map[string][]json.RawMessage{}, map[string]int{}
		}
		delete(u.scriptN, tool)
		if len(raws) == 0 {
			delete(u.scripts, tool)
			return
		}
		script := make([]json.RawMessage, len(raws))
		for i, r := range raws {
			script[i] = append(json.RawMessage(nil), r...)
		}
		u.scripts[tool] = script
	})
}

// SetMethodResult makes every request of the JSON-RPC method (the tasks extension's tasks/get,
// tasks/update, tasks/cancel) answer with raw as its result, byte for byte; nil clears it. The
// requests are recorded with their params (Requests).
func (u *Upstream) SetMethodResult(method string, raw json.RawMessage) {
	u.set(func() {
		if u.methods == nil {
			u.methods = map[string]json.RawMessage{}
		}
		if raw == nil {
			delete(u.methods, method)
			return
		}
		u.methods[method] = raw
	})
}

// Reset clears every failure mode and the recorded requests; the tools stay.
func (u *Upstream) Reset() {
	u.set(func() {
		u.failStatus, u.redirectTo, u.delay, u.respondSize, u.chunked = 0, "", 0, 0, false
		u.rejecting, u.rejectCode, u.rejectMsg = false, 0, ""
		u.results, u.rawResults, u.scripts, u.scriptN, u.methods = nil, nil, nil, nil, nil
		u.calls, u.requests, u.listReqs = nil, nil, 0
	})
}

func (u *Upstream) set(f func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	f()
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      json.RawMessage `json:"_meta"`
	} `json:"params"`
}

func (u *Upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var rpc rpcRequest
	_ = json.Unmarshal(raw, &rpc) // a GET or DELETE has no JSON body: Method stays empty
	var envelope struct {
		Params json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(raw, &envelope)

	u.mu.Lock()
	u.requests = append(u.requests, Request{Method: rpc.Method, Header: r.Header.Clone(), Params: envelope.Params})
	switch rpc.Method {
	case "tools/list":
		u.listReqs++
	case "tools/call":
		u.calls = append(u.calls, Call{Tool: rpc.Params.Name, Arguments: rpc.Params.Arguments, Header: r.Header.Clone(), Meta: rpc.Params.Meta})
	}
	require, failStatus, redirectTo, delay, size, chunked := u.require, u.failStatus, u.redirectTo, u.delay, u.respondSize, u.chunked
	rejecting, rejectCode, rejectMsg := u.rejecting, u.rejectCode, u.rejectMsg
	era, raw := u.era, u.rawResults[rpc.Params.Name]
	methodResult := u.methods[rpc.Method]
	if script := u.scripts[rpc.Params.Name]; rpc.Method == "tools/call" && len(script) > 0 {
		n := u.scriptN[rpc.Params.Name]
		raw = script[min(n, len(script)-1)]
		u.scriptN[rpc.Params.Name] = n + 1
	}
	u.mu.Unlock()

	if require[0] != "" && r.Header.Get(require[0]) != require[1] {
		unauthorized(w)
		return
	}
	if redirectTo != "" {
		w.Header().Set("Location", redirectTo)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return
	}
	switch failStatus {
	case 0:
	case http.StatusUnauthorized:
		unauthorized(w)
		return
	default:
		http.Error(w, "nope", failStatus)
		return
	}
	switch {
	case era == EraModernOnly && rpc.Method == "initialize":
		writeError(w, http.StatusBadRequest, rpc.ID, -32022, "Unsupported protocol version", map[string]any{"supported": []string{modernVersion}})
		return
	case era == EraLegacyOnly && rpc.Method == "server/discover":
		writeError(w, http.StatusOK, rpc.ID, -32601, "Method not found", nil)
		return
	case era == EraLegacyOnly && r.Header.Get("MCP-Protocol-Version") == modernVersion:
		http.Error(w, "Bad Request: Unsupported protocol version", http.StatusBadRequest)
		return
	}
	if u.announces() && (rpc.Method == "subscriptions/listen" || r.Method == http.MethodGet) {
		u.stream(w, r, rpc)
		return
	}
	if delay > 0 && (rpc.Method == "tools/list" || rpc.Method == "tools/call") {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return
		}
	}
	if methodResult != nil {
		writeResult(w, rpc.ID, methodResult)
		return
	}
	if rpc.Method == "tools/call" {
		switch {
		case rejecting:
			writeRejection(w, rpc.ID, rejectCode, rejectMsg)
			return
		case size > 0:
			writeSized(w, rpc.ID, size, chunked)
			return
		case raw != nil:
			writeResult(w, rpc.ID, raw)
			return
		}
	}
	u.sdk.ServeHTTP(w, r)
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

// modernVersion is the MCP revision of the modern era.
const modernVersion = "2026-07-28"

// writeRejection answers a request with HTTP 200 and a JSON-RPC error; the SDK would map a handler
// error to an HTTP error status instead.
func writeRejection(w http.ResponseWriter, id json.RawMessage, code int, msg string) {
	writeError(w, http.StatusOK, id, code, msg, nil)
}

// writeError answers a request with status and a JSON-RPC error (with data when not nil).
func writeError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string, data any) {
	e := map[string]any{"code": code, "message": msg}
	if data != nil {
		e["data"] = data
	}
	body, _ := json.Marshal(map[string]any{"error": e})
	writeEnvelope(w, status, id, body)
}

// writeResult answers a request with HTTP 200 and raw as the JSON-RPC result.
func writeResult(w http.ResponseWriter, id json.RawMessage, raw json.RawMessage) {
	writeEnvelope(w, http.StatusOK, id, fmt.Appendf(nil, `{"result":%s}`, raw))
}

// writeEnvelope writes {"jsonrpc":"2.0","id":<id>,<the members of member>} as JSON with status.
func writeEnvelope(w http.ResponseWriter, status int, id json.RawMessage, member []byte) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	out := fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,%s`, id, member[1:])
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(status)
	_, _ = w.Write(out) //nolint:gosec // G705: a JSON-RPC body sent as application/json by a test fake, never HTML
}

// writeSized writes a JSON-RPC text result so that the entire body is exactly size bytes. With
// chunked the body is streamed in pieces and carries no Content-Length.
func writeSized(w http.ResponseWriter, id json.RawMessage, size int, chunked bool) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	build := func(text string) []byte {
		return fmt.Appendf(nil, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":%q}]}}`, id, text)
	}
	body := build("")
	if pad := size - len(body); pad > 0 {
		body = build(string(bytes.Repeat([]byte("x"), pad)))
	}
	w.Header().Set("Content-Type", "application/json")
	if !chunked {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
		return
	}
	const piece = 4096
	flusher, _ := w.(http.Flusher)
	for len(body) > 0 {
		n := min(piece, len(body))
		if _, err := w.Write(body[:n]); err != nil {
			return // the client gave up
		}
		if flusher != nil {
			flusher.Flush()
		}
		body = body[n:]
	}
}

// newServer builds the SDK server for one request from the current tools.
func (u *Upstream) newServer(*http.Request) *mcp.Server {
	u.mu.Lock()
	tools := append([]Tool(nil), u.tools...)
	pageSize, listChanged := u.pageSize, u.listChanged
	u.mu.Unlock()
	// Tools when there are any (as the SDK infers), with tools.listChanged only for an upstream that
	// serves change streams (the SDK would infer true). The SDK's inferred logging capability is
	// gone with these options; the gateway never reads it.
	caps := &mcp.ServerCapabilities{}
	if len(tools) > 0 || listChanged {
		caps.Tools = &mcp.ToolCapabilities{ListChanged: listChanged}
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "fake-upstream", Version: "1.0.0"}, &mcp.ServerOptions{PageSize: pageSize, Capabilities: caps})
	for _, t := range tools {
		s.AddTool(toSDK(t), u.handleCall)
	}
	return s
}

func (u *Upstream) handleCall(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	u.mu.Lock()
	custom := u.results[req.Params.Name]
	u.mu.Unlock()
	if custom != nil {
		return custom, nil
	}
	args := req.Params.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var echo any
	if err := json.Unmarshal(args, &echo); err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "arguments are not JSON"}
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(args)}},
		StructuredContent: map[string]any{"echo": echo},
	}, nil
}

func toSDK(t Tool) *mcp.Tool {
	in := map[string]any{"type": "object"}
	for k, v := range t.InputSchema {
		in[k] = v
	}
	out := &mcp.Tool{Name: t.Name, Title: t.Title, Description: t.Description, InputSchema: in}
	if t.OutputSchema != nil {
		o := map[string]any{"type": "object"}
		for k, v := range t.OutputSchema {
			o[k] = v
		}
		out.OutputSchema = o
	}
	if t.Annotations != nil {
		// Annotations are a typed struct in the SDK; known keys carry over through JSON.
		var a mcp.ToolAnnotations
		if raw, err := json.Marshal(t.Annotations); err == nil && json.Unmarshal(raw, &a) == nil {
			out.Annotations = &a
		}
	}
	return out
}
