package upstream

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const tracedParent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func traced(state string) context.Context {
	tc, ok := kernel.ParseTraceContext(tracedParent, state)
	if !ok {
		panic("bad trace")
	}
	return kernel.WithTraceContext(context.Background(), tc)
}

// The _meta of a traced modern request ends with traceparent and tracestate after the three
// protocol keys; every request of the call (the probe too) carries the headers (design Part F).
func TestCallForwardsTraceContextModern(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := newClient().CallTool(traced("a=1,b=2"), target(f), kernel.UpstreamCall{Name: "t", Arguments: json.RawMessage(`{"x":1}`)}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests", len(reqs))
	}
	for _, r := range reqs {
		if r.Header.Get("traceparent") != tracedParent || r.Header.Get("tracestate") != "a=1,b=2" || r.Header.Get("baggage") != "" {
			t.Errorf("%s headers: %v", r.RPC, r.Header)
		}
		body := string(r.Body)
		want := `"traceparent":"` + tracedParent + `","tracestate":"a=1,b=2"}}`
		if !strings.HasSuffix(strings.TrimSpace(body), want+"}") && !strings.Contains(body, want) {
			t.Errorf("%s body: %s", r.RPC, body)
		}
		meta, _ := paramsOf(t, r)["_meta"].(map[string]any)
		if meta["io.modelcontextprotocol/protocolVersion"] != "2026-07-28" || len(meta) != 5 {
			t.Errorf("%s _meta: %v", r.RPC, meta)
		}
	}
	// the arguments keep their bytes
	if !strings.Contains(string(reqs[1].Body), `"arguments":{"x":1}`) {
		t.Errorf("call body: %s", reqs[1].Body)
	}
}

// Without a tracestate only traceparent is added.
func TestCallForwardsTraceparentAlone(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	if _, err := newClient().CallTool(traced(""), modernTarget(f), kernel.UpstreamCall{Name: "t"}); err != nil {
		t.Fatal(err)
	}
	r := f.requests()[0]
	if r.Header.Get("traceparent") != tracedParent || len(r.Header.Values("tracestate")) != 0 {
		t.Errorf("headers: %v", r.Header)
	}
	meta, _ := paramsOf(t, r)["_meta"].(map[string]any)
	if meta["traceparent"] != tracedParent || len(meta) != 4 {
		t.Errorf("_meta: %v", meta)
	}
}

// A legacy call carries the headers on every request (initialize included) and no _meta.
func TestCallForwardsTraceContextLegacy(t *testing.T) {
	f := newFake(t)
	if _, err := newClient().CallTool(traced("a=1"), target(f, func(tg *kernel.UpstreamTarget) { tg.Protocol = "2025-11-25" }), kernel.UpstreamCall{Name: "tool_0"}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	for _, r := range reqs {
		if r.HTTP == "DELETE" {
			continue
		}
		if r.Header.Get("traceparent") != tracedParent || r.Header.Get("tracestate") != "a=1" {
			t.Errorf("%s %s headers: %v", r.HTTP, r.RPC, r.Header)
		}
		if strings.Contains(string(r.Body), "traceparent") {
			t.Errorf("%s body carries the trace: %s", r.RPC, r.Body)
		}
	}
}

// ListTools (the sync) never sends a trace context, whatever its context carries.
func TestListToolsSendsNoTrace(t *testing.T) {
	for _, modern := range []bool{true, false} {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern, c.tools = modern, rawTools(1) })
		if _, err := newClient().ListTools(traced("a=1"), target(f)); err != nil {
			t.Fatal(err)
		}
		for _, r := range f.requests() {
			if r.Header.Get("traceparent") != "" || r.Header.Get("tracestate") != "" || strings.Contains(string(r.Body), "trace") {
				t.Errorf("modern %v %s: %v %s", modern, r.RPC, r.Header, r.Body)
			}
		}
	}
}

// A stored target header named like a trace header (allowed before 2.6) goes when the call has no
// trace context; the call's trace context wins over it.
func TestTraceHeadersWinOverAStoredTargetHeader(t *testing.T) {
	headers := func(tg *kernel.UpstreamTarget) {
		tg.Headers = hdr(map[string]string{"Authorization": "Bearer tok-1", "traceparent": "stored", "Baggage": "stored-b"})
	}
	for _, c := range []struct {
		ctx  context.Context
		want string
	}{{context.Background(), "stored"}, {traced(""), tracedParent}} {
		f := newFake(t)
		f.set(func(cf *cfg) { cf.modern = true })
		if _, err := newClient().CallTool(c.ctx, modernTarget(f, headers), kernel.UpstreamCall{Name: "t"}); err != nil {
			t.Fatal(err)
		}
		r := f.requests()[0]
		if got := r.Header.Values("traceparent"); len(got) != 1 || got[0] != c.want {
			t.Errorf("traceparent = %v, want %q", got, c.want)
		}
		// a stored header is the admin's credential, sent as before
		if r.Header.Get("baggage") != "stored-b" {
			t.Errorf("baggage = %q", r.Header.Get("baggage"))
		}
	}
}
