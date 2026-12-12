package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

func stored(version string) func(*kernel.UpstreamTarget) {
	return func(t *kernel.UpstreamTarget) { t.Protocol = version }
}

func (f *fake) reset() {
	f.mu.Lock()
	f.reqs = nil
	f.mu.Unlock()
	f.executed.Store(0)
}

func wantSent(t *testing.T, f *fake, want ...string) {
	t.Helper()
	if got := f.methods(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
}

// Without a cache entry a call speaks the stored era: no probe.
func TestCallUsesTheStoredEraWithoutAProbe(t *testing.T) {
	modern := newFake(t)
	modern.set(func(c *cfg) { c.modern = true })
	if _, err := callTool(context.Background(), newClient(), target(modern, stored("2026-07-28")), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	wantSent(t, modern, "POST tools/call")

	legacy := newFake(t)
	legacy.set(func(c *cfg) { c.dual = true })
	if _, err := callTool(context.Background(), newClient(), target(legacy, stored("2025-06-18")), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	wantSent(t, legacy, "POST initialize", "POST notifications/initialized", "POST tools/call")
}

// The era a detection found for the URL beats the stored version.
func TestCallUsesTheCacheBeforeTheStoredVersion(t *testing.T) {
	t.Run("cached modern, stored legacy", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.dual = true })
		c := newClient()
		if _, err := c.ListTools(context.Background(), target(f)); err != nil {
			t.Fatal(err)
		}
		f.reset()
		if _, err := callTool(context.Background(), c, target(f, stored("2025-06-18")), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		wantSent(t, f, "POST tools/call")
		if f.requests()[0].Header.Get("Mcp-Method") != "tools/call" {
			t.Fatal("the call was not modern")
		}
	})
	t.Run("cached legacy, stored modern", func(t *testing.T) {
		f := newFake(t)
		c := newClient()
		if _, err := c.ListTools(context.Background(), target(f)); err != nil {
			t.Fatal(err)
		}
		f.reset()
		if _, err := callTool(context.Background(), c, target(f, stored("2026-07-28")), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		wantSent(t, f, "POST initialize", "POST notifications/initialized", "POST tools/call")
	})
	t.Run("a sync probes whatever is cached", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.dual = true })
		c := newClient()
		for range 2 {
			if _, err := c.ListTools(context.Background(), target(f, stored("2026-07-28"))); err != nil {
				t.Fatal(err)
			}
		}
		if n := f.count("server/discover"); n != 2 {
			t.Fatalf("%d probes for two syncs, want 2", n)
		}
	})
}

// An upstream that changed its era between two calls is served by the second one after one
// re-probe, whose verdict is cached; a refused tools/call is re-sent once, so one runs.
func TestCallReprobesOnceAfterAnEraChange(t *testing.T) {
	t.Run("modern to legacy", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern = true })
		c := newClient()
		if _, err := c.ListTools(context.Background(), target(f)); err != nil {
			t.Fatal(err)
		}
		f.set(func(c *cfg) { c.modern, c.requireSession, c.session = false, true, "s1" })
		f.reset()
		if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		// the legacy session the re-probe opened is ended with one DELETE once the call is done
		if d := deletesOf(t, f, 1); len(d) != 1 || d[0].Header.Get("Mcp-Session-Id") != "s1" {
			t.Fatalf("the re-probe's legacy session is ended with one DELETE: %v", f.methods())
		}
		wantSent(t, f, "POST tools/call", "POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE")
		if n := f.executed.Load(); n != 1 {
			t.Fatalf("%d tools/call executed, want 1", n)
		}
		f.reset()
		if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		if d := deletesOf(t, f, 1); len(d) != 1 {
			t.Fatalf("the cached legacy call's session is ended with one DELETE: %v", f.methods())
		}
		wantSent(t, f, "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE")
	})
	t.Run("legacy to modern", func(t *testing.T) {
		f := newFake(t)
		c := newClient()
		if _, err := c.ListTools(context.Background(), target(f)); err != nil {
			t.Fatal(err)
		}
		f.set(func(c *cfg) { c.modern = true })
		f.reset()
		if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		wantSent(t, f, "POST initialize", "POST server/discover", "POST tools/call")
		if n := f.executed.Load(); n != 1 {
			t.Fatalf("%d tools/call executed, want 1", n)
		}
		f.reset()
		if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		wantSent(t, f, "POST tools/call")
	})
}

// A 4xx that carries a JSON-RPC error other than -32022, and a 429, are the answer: no re-probe.
func TestJSONRPCErrorBodyIsNoReprobeTrigger(t *testing.T) {
	t.Run("400 -32602", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) {
			c.modern, c.rpcErr, c.rpcErrOn, c.rpcErrHTTP = true, &rpcErr{Code: -32602, Message: "bad"}, "tools/call", 400
		})
		_, err := callTool(context.Background(), newClient(), modernTarget(f), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamTransport)
		wantSent(t, f, "POST tools/call")
	})
	// a refusal sent before the request was parsed carries "id": null; it is still a JSON-RPC
	// error body, so the answer as classified
	t.Run("400 -32602 with a null id", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) {
			c.modern, c.failOn, c.failStatus = true, "tools/call", 400
			c.failBody = `{"jsonrpc":"2.0","error":{"code":-32602,"message":"bad"},"id":null}`
		})
		_, err := callTool(context.Background(), newClient(), modernTarget(f), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamTransport)
		wantSent(t, f, "POST tools/call")
	})
	t.Run("429", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern, c.failOn, c.failStatus = true, "tools/call", 429 })
		_, err := callTool(context.Background(), newClient(), modernTarget(f), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamTransport)
		wantSent(t, f, "POST tools/call")
	})
}

// A server cached modern that turned into a TypeScript-SDK legacy server answers the modern request
// with HTTP 400 -32000 "Server not initialized": that re-probes, falls back to legacy, and the call
// executes once.
func TestTSSDKNotInitializedReprobes(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	c := newClient()
	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	f.set(func(c *cfg) {
		c.modern, c.requireSession, c.tsNotInitialized, c.session, c.discover = false, true, true, "s1", "rpc-json"
	})
	f.reset()
	if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	_ = deletesOf(t, f, 1)
	wantSent(t, f, "POST tools/call", "POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE")
	if n := f.executed.Load(); n != 1 {
		t.Fatalf("%d tools/call executed, want 1", n)
	}
}

// A server cached modern that became a Python-SDK legacy server refuses the modern request with 400
// -32600 ("No valid session ID provided"): a re-probe finds legacy and the call goes through once.
func TestPythonSDKBadRequestReprobes(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern = true })
	c := newClient()
	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	f.set(func(c *cfg) {
		c.modern, c.requireSession, c.pyBadRequest, c.session, c.discover = false, true, true, "s1", "rpc-json"
	})
	f.reset()
	if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	_ = deletesOf(t, f, 1)
	wantSent(t, f, "POST tools/call", "POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE")
	if n := f.executed.Load(); n != 1 {
		t.Fatalf("%d tools/call executed, want 1", n)
	}
}

// A modern server that answers a call with 400 -32600 costs one probe, which finds the same era:
// the first failure is the answer and nothing is re-sent.
func TestModernBadRequestReprobesOnceAndIsNotResent(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) {
		c.modern, c.failOn, c.failStatus = true, "tools/call", 400
		c.failBody = `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"Invalid Request"}}`
	})
	_, err := callTool(context.Background(), newClient(), modernTarget(f), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	wantSent(t, f, "POST tools/call", "POST server/discover")
	if n := f.executed.Load(); n != 0 {
		t.Fatalf("%d tools/call executed, want 0", n)
	}
}

// A re-probe that finds the era assumed leaves the first failure as the answer: nothing re-sent.
func TestReprobeToTheSameEraIsNotResent(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.modern, c.failOn, c.failStatus, c.failBody = true, "tools/call", 400, "plain refusal" })
	c := newClient()
	_, err := callTool(context.Background(), c, modernTarget(f), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	wantSent(t, f, "POST tools/call", "POST server/discover")

	// the legacy side: initialize refused with 400 -32022 naming the modern version, a probe that
	// still answers legacy
	g := newFake(t)
	g.set(func(c *cfg) {
		c.rpcErr, c.rpcErrOn, c.rpcErrHTTP = &rpcErr{Code: -32022, Message: "v"}, "initialize", 400
	})
	_, err = callTool(context.Background(), newClient(), target(g, stored("2025-11-25")), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamTransport)
	wantSent(t, g, "POST initialize", "POST server/discover")
}

// The cache entry goes with its URL's transport (transportTTL unused) and with Close.
func TestCacheEntryExpiresWithItsTransport(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.dual = true })
	c := newClient()
	now := time.Unix(1_800_000_000, 0)
	c.pool.now = func() time.Time { return now }
	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	f.reset()
	if _, err := callTool(context.Background(), c, target(f, stored("2025-06-18")), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	wantSent(t, f, "POST tools/call") // the cached modern era

	now = now.Add(transportTTL + time.Second)
	f.reset()
	if _, err := callTool(context.Background(), c, target(f, stored("2025-06-18")), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	wantSent(t, f, "POST initialize", "POST notifications/initialized", "POST tools/call") // the stored one

	if _, err := c.ListTools(context.Background(), target(f)); err != nil {
		t.Fatal(err)
	}
	c.Close()
	f.reset()
	if _, err := callTool(context.Background(), c, target(f, stored("2025-06-18")), "t", nil, nil); err != nil {
		t.Fatal(err)
	}
	wantSent(t, f, "POST initialize", "POST notifications/initialized", "POST tools/call")
}

// The re-probe triggers as ruled (2026-12-11), judged on the failure, the status and the error
// body the guard read. The SDK's own failure carries a *jsonrpc.Error of its own ("rejected by
// transport") for a plain refusal: it must not count as a JSON-RPC error body.
func TestReprobeTriggers(t *testing.T) {
	sdkRejected := fmt.Errorf("sending: Bad Request: %w", &jsonrpc.Error{Code: -32005, Message: "rejected by transport"})
	body := func(code int, data string) *wireError {
		w := &wireError{code: code}
		if data != "" {
			w.data = json.RawMessage(data)
		}
		return w
	}
	init := func(err error) error { return &initializeError{err} }
	cases := []struct {
		name    string
		assumed era
		status  int
		wire    *wireError
		err     error
		want    bool
	}{
		{"modern, 400 plain", eraModern, 400, nil, sdkRejected, true},
		{"modern, 404 html", eraModern, 404, nil, sdkRejected, true},
		{"modern, 405 empty", eraModern, 405, nil, sdkRejected, true},
		{"modern, 401", eraModern, 401, nil, sdkRejected, false},
		{"modern, 429", eraModern, 429, nil, sdkRejected, false},
		{"modern, 500", eraModern, 500, nil, sdkRejected, false},
		{"modern, 200 malformed", eraModern, 200, nil, errMalformed, false},
		{"modern, no answer", eraModern, 0, nil, sdkRejected, false},
		{"modern, 400 -32602", eraModern, 400, body(-32602, ""), sdkRejected, false},
		{"modern, 400 -32601", eraModern, 400, body(-32601, ""), sdkRejected, false},
		{"modern, 400 -32020", eraModern, 400, body(-32020, ""), sdkRejected, false},
		{"modern, 400 -32022 legacy only", eraModern, 400, body(-32022, `{"supported":["2025-11-25"]}`), sdkRejected, true},
		{"modern, 400 -32022 unknown only", eraModern, 400, body(-32022, `{"supported":["2030-01-01"]}`), sdkRejected, true},
		{"modern, 400 -32022 without data", eraModern, 400, body(-32022, ""), sdkRejected, true},
		{"modern, 400 -32022 naming modern", eraModern, 400, body(-32022, `{"supported":["2026-07-28"]}`), sdkRejected, false},
		{"modern, 200 -32022 legacy only", eraModern, 200, nil, &rpcError{code: -32022, data: json.RawMessage(`{"supported":["2025-06-18"]}`)}, true},
		{"modern, 400 -32000 not initialized", eraModern, 400, body(-32000, ""), sdkRejected, true},
		{"modern, 403 -32000", eraModern, 403, body(-32000, ""), sdkRejected, false},
		{"modern, 200 -32000", eraModern, 200, nil, &rpcError{code: -32000}, false},
		{"legacy, initialize 400 -32000", eraLegacy, 400, body(-32000, ""), init(sdkRejected), false},
		{"modern, 400 -32600 python legacy", eraModern, 400, body(-32600, ""), sdkRejected, true},
		{"modern, 404 -32600", eraModern, 404, body(-32600, ""), sdkRejected, false},
		{"modern, 200 -32600", eraModern, 200, nil, &rpcError{code: -32600}, false},
		{"legacy, initialize 400 -32600", eraLegacy, 400, body(-32600, ""), init(sdkRejected), false},
		{"modern, 200 -32602", eraModern, 200, nil, &rpcError{code: -32602}, false},
		{"legacy, initialize 400 -32020", eraLegacy, 400, body(-32020, ""), init(sdkRejected), true},
		{"legacy, initialize 400 -32021", eraLegacy, 400, body(-32021, ""), init(sdkRejected), true},
		{"legacy, initialize 400 -32022", eraLegacy, 400, body(-32022, `{"supported":["2026-07-28"]}`), init(sdkRejected), true},
		{"legacy, initialize 400 -32601", eraLegacy, 400, body(-32601, ""), init(sdkRejected), false},
		{"legacy, initialize 400 plain", eraLegacy, 400, nil, init(sdkRejected), false},
		{"legacy, initialize 404 -32020", eraLegacy, 404, body(-32020, ""), init(sdkRejected), false},
		{"legacy, tools/call 400 -32020", eraLegacy, 400, body(-32020, ""), sdkRejected, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			op := &operation{ctx: ctx}
			op.status.Store(int64(tc.status))
			op.wireErr.Store(tc.wire)
			if tc.status == http.StatusUnauthorized {
				op.unauthorized.Store(true)
			}
			if got := reprobeTrigger(tc.assumed, tc.err, op); got != tc.want {
				t.Fatalf("trigger = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("the byte limit or the deadline", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		op := &operation{ctx: ctx}
		op.status.Store(400)
		op.tooLarge.Store(true)
		if reprobeTrigger(eraModern, sdkRejected, op) {
			t.Fatal("too large re-probes")
		}
		op.tooLarge.Store(false)
		cancel()
		if reprobeTrigger(eraModern, sdkRejected, op) {
			t.Fatal("an ended operation re-probes")
		}
	})
}
