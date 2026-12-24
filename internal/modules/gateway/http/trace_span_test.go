package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
	gwhttp "github.com/ai-pipes/mcp-registry/internal/modules/gateway/http"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// newTracedEnv is /mcp behind RequestID and the HTTP span, as the composition serves it with
// tracing on.
func newTracedEnv(t *testing.T, exts ...gwhttp.MCPExtension) (*env, *tracetest.Recorder) {
	t.Helper()
	rec := tracetest.New()
	e := newEnvExtended(t, func(o *gwhttp.Options) {
		o.Tracer = rec
		o.Logger = slog.New(logging.WithTrace(o.Logger.Handler()))
	}, func(l *slog.Logger, h http.Handler) http.Handler {
		route := func(*http.Request) string { return "/mcp" }
		return httpx.Chain(h, httpx.RequestID(slog.New(logging.WithTrace(l.Handler()))), httpx.Trace(rec, route))
	}, exts)
	return e, rec
}

// spansOf splits the spans of finished requests into those of the messages and those of the HTTP
// requests. The server is closed first: an HTTP span ends after its answer was read.
func spansOf(t *testing.T, e *env, rec *tracetest.Recorder) (mcp, web []tracetest.Span) {
	t.Helper()
	if err := e.srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, s := range rec.Spans() {
		if s.Name == "POST /mcp" {
			web = append(web, s)
		} else {
			mcp = append(mcp, s)
		}
	}
	return mcp, web
}

func recordsNamed(t *testing.T, e *env, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range logRecordsOf(t, e.logText()) {
		if r["msg"] == msg {
			out = append(out, r)
		}
	}
	return out
}

func assertNames(t *testing.T, record map[string]any, s tracetest.Span) {
	t.Helper()
	if record["traceId"] != s.TraceID || record["spanId"] != s.SpanID {
		t.Errorf("record %v does not name span %s of trace %s", record, s.SpanID, s.TraceID)
	}
}

func TestASpanOfAToolsCall(t *testing.T) {
	e, rec := newTracedEnv(t)
	seen := traces(e)
	modernCall(t, e, nil)
	mcp, web := spansOf(t, e, rec)
	if len(mcp) != 1 || len(web) != 1 {
		t.Fatalf("%+v %+v", mcp, web)
	}
	s := mcp[0]
	want := map[string]any{"mcp.method.name": "tools/call", "gen_ai.tool.name": "call_tool", "mcp.protocol.version": "2026-07-28"}
	if s.Name != "tools/call call_tool" || s.Kind != kernel.SpanServer || s.ErrorType != "" || fmt.Sprint(s.Attrs) != fmt.Sprint(want) {
		t.Errorf("span %+v", s)
	}
	if s.ParentID != web[0].SpanID || s.TraceID != web[0].TraceID || len(s.LinkedSpanIDs) != 0 {
		t.Errorf("span %+v under %+v", s, web[0])
	}
	if got := seen(); len(got) != 1 || got[0].SpanID() != s.SpanID {
		t.Errorf("CallTool saw %+v", got)
	}
}

// The agent's _meta is the parent and the HTTP span a link; each record names one span whole.
func TestTheMetaTraceparentIsTheParentOfTheMessage(t *testing.T) {
	e, rec := newTracedEnv(t)
	e.gw.err = errors.New("boom")
	modernCall(t, e, map[string]any{"traceparent": metaParent}, "traceparent: "+headerParent)
	mcp, web := spansOf(t, e, rec)
	s, h := mcp[0], web[0]
	if s.ParentID != "b7ad6b7169203331" || s.TraceID != "0af7651916cd43dd8448eb211c80319c" || !slices.Equal(s.LinkedSpanIDs, []string{h.SpanID}) {
		t.Errorf("message %+v", s)
	}
	if h.ParentID != "2222222222222222" || h.TraceID != "11111111111111111111111111111111" {
		t.Errorf("request %+v", h)
	}
	failed, access := recordsNamed(t, e, "mcp tool failed"), recordsNamed(t, e, "request")
	if len(failed) != 1 || len(access) != 1 {
		t.Fatalf("%s", e.logText())
	}
	assertNames(t, failed[0], s)
	assertNames(t, access[0], h)
	if h.Attrs["mcp_registry.request_id"] != access[0]["reqId"] {
		t.Errorf("request id %v", h.Attrs)
	}
}

func TestAClassicCallIsUnderTheHTTPSpan(t *testing.T) {
	e, rec := newTracedEnv(t)
	classicCall(t, e, "traceparent: "+headerParent)
	classicCall(t, e, "MCP-Protocol-Version: 2025-06-18")
	mcp, web := spansOf(t, e, rec)
	if len(mcp) != 2 || mcp[0].ParentID != web[0].SpanID || mcp[0].TraceID != "11111111111111111111111111111111" || len(mcp[0].LinkedSpanIDs) != 0 {
		t.Fatalf("%+v %+v", mcp, web)
	}
	if _, ok := mcp[0].Attrs["mcp.protocol.version"]; ok || mcp[1].Attrs["mcp.protocol.version"] != "2025-06-18" {
		t.Errorf("versions %v %v", mcp[0].Attrs, mcp[1].Attrs)
	}
}

// A name an agent made up reaches no span: neither the method, the tool nor the version.
func TestMadeUpNamesAreNotRecorded(t *testing.T) {
	e, rec := newTracedEnv(t)
	for i := range 50 {
		made := fmt.Sprintf("x/private-%d", i)
		e.post(t, aliceToken, rpcBody(1, made, nil))
		e.post(t, aliceToken, rpcBody(1, made, map[string]any{"_meta": envelopeWith(`{}`, nil)}), modernHeaders(made)...)
		e.post(t, aliceToken, rpcBody(1, "tools/call", map[string]any{"name": made}))
	}
	e.post(t, aliceToken, initializeBody("2025-06-18"), "MCP-Protocol-Version: 1999-private")
	mcp, _ := spansOf(t, e, rec)
	names := map[string]string{}
	for _, s := range mcp {
		names[s.Name] = s.ErrorType
		if strings.Contains(fmt.Sprintf("%+v", s), "private") {
			t.Fatalf("span %+v", s)
		}
	}
	want := map[string]string{"_OTHER": "-32601", "tools/call": "-32602", "initialize": ""}
	if len(mcp) != 151 || fmt.Sprint(names) != fmt.Sprint(want) {
		t.Errorf("%d spans, %v", len(mcp), names)
	}
}

func TestEachRequestOfABatchHasASpan(t *testing.T) {
	e, rec := newTracedEnv(t)
	seen := traces(e)
	call := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}}
	body := "[" + rpcBody(1, "tools/call", call) + "," + rpcBody(2, "ping", nil) + `,{"jsonrpc":"2.0","method":"notifications/initialized"}]`
	if r := e.post(t, aliceToken, body); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	mcp, web := spansOf(t, e, rec)
	if len(mcp) != 2 || len(web) != 1 || mcp[0].Name != "tools/call call_tool" || mcp[1].Name != "ping" {
		t.Fatalf("%+v %+v", mcp, web)
	}
	for _, s := range mcp {
		if s.ParentID != web[0].SpanID || len(s.LinkedSpanIDs) != 0 {
			t.Errorf("span %+v", s)
		}
	}
	if got := seen(); got[0].SpanID() != mcp[0].SpanID {
		t.Errorf("CallTool saw %+v", got)
	}
}

func TestTheSpanOfAListen(t *testing.T) {
	e, rec := newTracedEnv(t)
	for _, filter := range []any{map[string]any{}, 7} {
		e.post(t, aliceToken, rpcBody(1, "subscriptions/listen", map[string]any{"_meta": envelopeWith(`{}`, nil), "notifications": filter}), modernHeaders("subscriptions/listen")...)
	}
	mcp, _ := spansOf(t, e, rec)
	if len(mcp) != 2 || mcp[0].Name != "subscriptions/listen" || mcp[0].ErrorType != "" || mcp[1].ErrorType != "-32602" {
		t.Errorf("%+v", mcp)
	}
}

// tracedExtension keeps the span each of its calls was in.
type tracedExtension struct {
	*fakeExtension
	spans []string
}

func (x *tracedExtension) saw(ctx context.Context) {
	tc, _ := kernel.TraceContextOf(ctx)
	x.spans = append(x.spans, tc.SpanID())
}

func (x *tracedExtension) MCPCallTool(ctx context.Context, p identity.Principal, name string, args map[string]json.RawMessage) ([]byte, bool, error) {
	x.saw(ctx)
	return x.fakeExtension.MCPCallTool(ctx, p, name, args)
}

func (x *tracedExtension) MCPServe(ctx context.Context, p identity.Principal, method string, params map[string]json.RawMessage) ([]byte, int, string, error) {
	x.saw(ctx)
	return x.fakeExtension.MCPServe(ctx, p, method, params)
}

func TestExtensionsRunInTheSpanOfTheMessage(t *testing.T) {
	ext := &tracedExtension{fakeExtension: newFakeExtension()}
	ext.serveErr = errors.New("boom")
	e, rec := newTracedEnv(t, ext)
	e.post(t, aliceToken, rpcBody(1, "tools/call", map[string]any{"name": "echo", "arguments": map[string]any{"text": "private"}}))
	e.post(t, aliceToken, rpcBody(2, "resources/read", map[string]any{"uri": "skill://private"}))
	mcp, _ := spansOf(t, e, rec)
	if len(mcp) != 2 || mcp[0].Name != "tools/call echo" || mcp[1].Name != "resources/read" || mcp[1].ErrorType != "internal_error" {
		t.Fatalf("%+v", mcp)
	}
	if !slices.Equal(ext.spans, []string{mcp[0].SpanID, mcp[1].SpanID}) {
		t.Errorf("the extension saw %v", ext.spans)
	}
	if strings.Contains(fmt.Sprintf("%+v", mcp), "private") {
		t.Errorf("spans %+v", mcp)
	}
	failed := recordsNamed(t, e, "mcp method failed")
	if len(failed) != 1 {
		t.Fatalf("%s", e.logText())
	}
	assertNames(t, failed[0], mcp[1])
}

func TestATaskRequestRunsInTheSpanOfTheMessage(t *testing.T) {
	e, rec := newTracedEnv(t)
	e.gw.taskErr = errors.New("boom")
	e.taskRequest(t, "tasks/get", tasksCaps, map[string]any{"taskId": "private"})
	mcp, _ := spansOf(t, e, rec)
	if len(mcp) != 1 || mcp[0].Name != "tasks/get" || mcp[0].ErrorType != "internal_error" || strings.Contains(fmt.Sprintf("%+v", mcp), "private") {
		t.Fatalf("%+v", mcp)
	}
	if got := e.gw.tasks; len(got) != 1 || got[0].trace.SpanID() != mcp[0].SpanID {
		t.Errorf("TaskGet saw %+v", got)
	}
	failed := recordsNamed(t, e, "mcp task request failed")
	if len(failed) != 1 {
		t.Fatalf("%s", e.logText())
	}
	assertNames(t, failed[0], mcp[0])
}

func TestAPanicEndsTheSpanOfTheMessage(t *testing.T) {
	e, rec := newTracedEnv(t)
	e.gw.onCall = func(context.Context, int) { panic("private") }
	e.toolsCallStatus(t, 500)
	mcp, web := spansOf(t, e, rec)
	if len(mcp) != 1 || mcp[0].ErrorType != "panic" || len(web) != 1 || web[0].ErrorType != "panic" {
		t.Errorf("%+v %+v", mcp, web)
	}
}

func (e *env) toolsCallStatus(t *testing.T, want int) {
	t.Helper()
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}}
	if r := e.post(t, aliceToken, rpcBody(1, "tools/call", params)); r.status != want {
		t.Fatalf("%d %s", r.status, r.body)
	}
}

// With tracing off no record has a spanId, and a task request carries no trace context, as before.
func TestWithoutTracingNoRecordNamesASpan(t *testing.T) {
	e := newEnvWrapped(t, func(o *gwhttp.Options) { o.Tracer = kernel.NoTracer }, func(l *slog.Logger, h http.Handler) http.Handler {
		return httpx.Chain(h, httpx.RequestID(l), httpx.Trace(kernel.NoTracer, func(*http.Request) string { return "/mcp" }))
	})
	e.gw.err, e.gw.taskErr = errors.New("boom"), errors.New("boom")
	modernCall(t, e, map[string]any{"traceparent": metaParent}, "traceparent: "+headerParent)
	e.taskRequest(t, "tasks/get", tasksCaps, map[string]any{"taskId": "t"})
	if len(e.gw.tasks) != 1 || e.gw.tasks[0].trace != (kernel.TraceContext{}) {
		t.Errorf("tasks %+v", e.gw.tasks)
	}
	if err := e.srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.logText(), "spanId") {
		t.Errorf("log %s", e.logText())
	}
	if access := recordsNamed(t, e, "request"); len(access) != 2 || access[0]["traceId"] != "0af7651916cd43dd8448eb211c80319c" {
		t.Errorf("records %v", access)
	}
	if failed := recordsNamed(t, e, "mcp task request failed"); len(failed) != 1 || failed[0]["traceId"] != nil {
		t.Errorf("records %v", failed)
	}
}

// An unexpected failure marks the span whatever its answer looks like; an expected refusal in a
// result does not.
func TestOnlyAnUnexpectedFailureMarksTheSpanOfAResult(t *testing.T) {
	boom, isError := errors.New("boom"), true
	tool := func(name string, args map[string]any) func(*testing.T, *env) {
		return func(t *testing.T, e *env) {
			t.Helper()
			e.post(t, aliceToken, rpcBody(1, "tools/call", map[string]any{"name": name, "arguments": args}))
		}
	}
	method := func(t *testing.T, e *env) { t.Helper(); e.post(t, aliceToken, rpcBody(1, "x/get", nil)) }
	task := func(t *testing.T, e *env) {
		t.Helper()
		e.taskRequest(t, "tasks/get", tasksCaps, map[string]any{"taskId": "t"})
	}
	search := tool("search_tools", map[string]any{"query": "q"})
	call := tool("call_tool", map[string]any{"tool": "gw.echo", "arguments": map[string]any{}})
	echo := tool("echo", map[string]any{"text": "t"})
	for name, tc := range map[string]struct {
		set  func(*env, *fakeExtension)
		send func(*testing.T, *env)
		want string
	}{
		"search_tools":                {func(e *env, _ *fakeExtension) { e.cat.listErr = boom }, search, "internal_error"},
		"call_tool":                   {func(e *env, _ *fakeExtension) { e.gw.err = boom }, call, "internal_error"},
		"extension tool":              {func(_ *env, x *fakeExtension) { x.callErr = boom }, echo, "internal_error"},
		"extension tool, no object":   {func(_ *env, x *fakeExtension) { x.callResult = []byte("[]") }, echo, "internal_error"},
		"extension method":            {func(_ *env, x *fakeExtension) { x.serveErr = boom }, method, "internal_error"},
		"extension method, no object": {func(_ *env, x *fakeExtension) { x.serveResult = []byte("[]") }, method, "internal_error"},
		"task request":                {func(e *env, _ *fakeExtension) { e.gw.taskErr = boom }, task, "internal_error"},

		"invalid arguments":   {nil, tool("search_tools", map[string]any{}), ""},
		"tool not found":      {nil, tool("describe_tool", map[string]any{"tool": "gw.nothing"}), ""},
		"upstream isError":    {func(e *env, _ *fakeExtension) { e.gw.result = gateway.ToolResult{IsError: &isError} }, call, ""},
		"extension's refusal": {func(_ *env, x *fakeExtension) { x.rpcCode, x.rpcMsg = -32602, "no" }, method, "-32602"},
		"task not found": {func(e *env, _ *fakeExtension) {
			e.gw.taskReply = gateway.TaskReply{Failure: &gateway.TaskFailure{NotFound: true}}
		}, task, "-32602"},
	} {
		t.Run(name, func(t *testing.T) {
			ext := newFakeExtension()
			e, rec := newTracedEnv(t, ext)
			if tc.set != nil {
				tc.set(e, ext)
			}
			tc.send(t, e)
			mcp, _ := spansOf(t, e, rec)
			if len(mcp) != 1 || mcp[0].ErrorType != tc.want {
				t.Errorf("want error.type %q: %+v", tc.want, mcp)
			}
			if logged := strings.Contains(e.logText(), " failed"); logged != (tc.want == "internal_error") {
				t.Errorf("log %s", e.logText())
			}
		})
	}
}
