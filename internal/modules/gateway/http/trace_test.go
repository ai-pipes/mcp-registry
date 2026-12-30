package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

const (
	metaParent   = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	headerParent = "00-11111111111111111111111111111111-2222222222222222-00"
)

// traces records the trace context each CallTool saw.
func traces(e *env) func() []kernel.TraceContext {
	var mu sync.Mutex
	var seen []kernel.TraceContext
	e.gw.onCall = func(ctx context.Context, _ int) {
		tc, _ := kernel.TraceContextOf(ctx)
		mu.Lock()
		seen = append(seen, tc)
		mu.Unlock()
	}
	return func() []kernel.TraceContext {
		mu.Lock()
		defer mu.Unlock()
		return append([]kernel.TraceContext(nil), seen...)
	}
}

func modernCall(t *testing.T, e *env, meta map[string]any, hdr ...string) {
	t.Helper()
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}, "_meta": envelopeWith(`{}`, meta)}
	if r := e.post(t, aliceToken, rpcBody(1, "tools/call", params), modernHeaders("tools/call", append([]string{"Mcp-Name: call_tool"}, hdr...)...)...); r.status != 200 || r.msg.Error != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
}

func classicCall(t *testing.T, e *env, hdr ...string) {
	t.Helper()
	params := map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}}
	if r := e.post(t, aliceToken, rpcBody(1, "tools/call", params), hdr...); r.status != 200 || r.msg.Error != nil {
		t.Fatalf("%d %s", r.status, r.body)
	}
}

// A modern request's _meta trace context wins over the headers; an invalid one leaves the headers'
// pair; each source is a pair (no _meta traceparent with a header tracestate); baggage is never read.
func TestModernCallCarriesTraceToTheUseCase(t *testing.T) {
	e := newEnv(t)
	seen := traces(e)
	modernCall(t, e, map[string]any{"traceparent": metaParent, "tracestate": "m=1", "baggage": "k=v"}, "traceparent: "+headerParent, "tracestate: h=1")
	modernCall(t, e, map[string]any{"traceparent": "00-bad"}, "traceparent: "+headerParent, "tracestate: h=1")
	modernCall(t, e, map[string]any{"traceparent": 7}, "traceparent: "+headerParent)
	modernCall(t, e, map[string]any{"traceparent": metaParent}, "tracestate: h=1")
	modernCall(t, e, map[string]any{"baggage": "k=v"})
	want := []kernel.TraceContext{
		{Traceparent: metaParent, Tracestate: "m=1"},
		{Traceparent: headerParent, Tracestate: "h=1"},
		{Traceparent: headerParent},
		{Traceparent: metaParent},
		{},
	}
	got := seen()
	if len(got) != len(want) {
		t.Fatalf("%d calls", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d: %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A classic request's trace context comes from the headers; baggage alone is no trace context.
func TestClassicCallCarriesTheHeaderTrace(t *testing.T) {
	e := newEnv(t)
	seen := traces(e)
	classicCall(t, e, "traceparent: "+headerParent, "tracestate: h=1", "baggage: k=v")
	classicCall(t, e, "baggage: k=v")
	classicCall(t, e, "traceparent: "+strings.ToUpper(metaParent))
	got := seen()
	if len(got) != 3 || got[0] != (kernel.TraceContext{Traceparent: headerParent, Tracestate: "h=1"}) || got[1] != (kernel.TraceContext{}) || got[2] != (kernel.TraceContext{}) {
		t.Fatalf("%+v", got)
	}
}

// classicMetaBody is a classic tools/call of gw.echo whose params carry meta as _meta.
func classicMetaBody(id int, meta map[string]any) string {
	return rpcBody(id, "tools/call", map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}, "_meta": meta})
}

// A classic request's _meta trace context is read like a modern one's: before the headers, an
// invalid one leaving the headers' pair, each source a pair; in a batch, message by message.
func TestClassicCallCarriesTheMetaTrace(t *testing.T) {
	e := newEnvWrapped(t, nil, func(l *slog.Logger, h http.Handler) http.Handler { return httpx.RequestID(l)(h) })
	seen := traces(e)
	post := func(body string, hdr ...string) {
		t.Helper()
		if r := e.post(t, aliceToken, body, hdr...); r.status != 200 {
			t.Fatalf("%d %s", r.status, r.body)
		}
	}
	post(classicMetaBody(1, map[string]any{"traceparent": metaParent, "tracestate": "m=1", "baggage": "k=v"}))
	post(classicMetaBody(1, map[string]any{"traceparent": "00-bad", "tracestate": "m=1"}), "traceparent: "+headerParent)
	post(classicMetaBody(1, map[string]any{"traceparent": metaParent}), "traceparent: "+headerParent, "tracestate: h=1")
	post("["+classicMetaBody(1, map[string]any{"traceparent": metaParent, "tracestate": "m=1"})+","+rpcBody(2, "tools/call", map[string]any{"name": "call_tool", "arguments": map[string]any{"tool": "gw.echo", "arguments": map[string]any{}}})+"]", "traceparent: "+headerParent, "tracestate: h=1")
	want := []kernel.TraceContext{
		{Traceparent: metaParent, Tracestate: "m=1"},
		{Traceparent: headerParent},
		{Traceparent: metaParent},
		{Traceparent: metaParent, Tracestate: "m=1"},
		{Traceparent: headerParent, Tracestate: "h=1"},
	}
	got := seen()
	if len(got) != len(want) {
		t.Fatalf("%d calls", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, r := range logRecordsOf(t, e.logText()) {
		if r["msg"] == "request" {
			if r["traceId"] != "0af7651916cd43dd8448eb211c80319c" {
				t.Errorf("first access record: %v", r)
			}
			break
		}
	}
}

func logRecordsOf(t *testing.T, text string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// The access record names the trace id of a traced request and has no traceId otherwise.
func TestAccessRecordCarriesTraceID(t *testing.T) {
	e := newEnvWrapped(t, nil, func(l *slog.Logger, h http.Handler) http.Handler { return httpx.RequestID(l)(h) })
	modernCall(t, e, map[string]any{"traceparent": metaParent})
	classicCall(t, e, "traceparent: "+headerParent)
	classicCall(t, e)
	var reqs []map[string]any
	for _, r := range logRecordsOf(t, e.logText()) {
		if r["msg"] == "request" {
			reqs = append(reqs, r)
		}
	}
	if len(reqs) != 3 || reqs[0]["traceId"] != "0af7651916cd43dd8448eb211c80319c" || reqs[1]["traceId"] != "11111111111111111111111111111111" {
		t.Fatalf("%v", reqs)
	}
	if _, ok := reqs[2]["traceId"]; ok {
		t.Fatalf("untraced: %v", reqs[2])
	}
}

// "mcp tool failed" names the trace id when the call had one, and only then.
func TestMCPToolFailedLogsTraceID(t *testing.T) {
	e := newEnv(t)
	e.gw.err = errors.New("boom")
	classicCall(t, e, "traceparent: "+headerParent)
	classicCall(t, e)
	var failed []map[string]any
	for _, r := range logRecordsOf(t, e.logText()) {
		if r["msg"] == "mcp tool failed" {
			failed = append(failed, r)
		}
	}
	if len(failed) != 2 || failed[0]["traceId"] != "11111111111111111111111111111111" {
		t.Fatalf("%v", failed)
	}
	if _, ok := failed[1]["traceId"]; ok {
		t.Fatalf("untraced: %v", failed[1])
	}
}
