package upstream

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Ending sessions in the two eras (design Parts A and G3): only a legacy request's answer opens a
// session, so the DELETE follows exactly the legacy sessions an operation opened, whichever path
// (a probe's fallback, a re-probe) led to the legacy era, and never a modern operation.

// strayed serves f behind a handler that puts Mcp-Session-Id: stray on the answers to the requests
// only the modern era sends (an upstream that sends a session id where the protocol has none): the
// probe and every request carrying MCP-Protocol-Version 2026-07-28.
func strayed(t *testing.T, f *fake) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if r.Header.Get("Mcp-Protocol-Version") == "2026-07-28" || bytes.Contains(body, []byte(`"server/discover"`)) {
			w.Header().Set("Mcp-Session-Id", "stray")
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp"
}

// noDeletes waits long enough for a background DELETE to have been sent and fails on any.
func noDeletes(t *testing.T, f *fake) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	for _, r := range f.requests() {
		if r.HTTP == http.MethodDelete {
			t.Fatalf("a DELETE was sent: %v", f.methods())
		}
	}
}

// exactlyOneDelete waits for the one DELETE and checks it ends session id with the target's
// credential and the negotiated revision, after the operation's own requests.
func exactlyOneDelete(t *testing.T, f *fake, id string) {
	t.Helper()
	d := deletesOf(t, f, 1)
	if len(d) != 1 {
		t.Fatalf("want one DELETE: %v", f.methods())
	}
	if got := d[0].Header.Get("Mcp-Session-Id"); got != id {
		t.Errorf("the DELETE ends session %q, want %q", got, id)
	}
	if got := d[0].Header.Get("Authorization"); got != "Bearer tok-1" {
		t.Errorf("the DELETE carried Authorization = %q", got)
	}
	if got := d[0].Header.Get("Mcp-Protocol-Version"); got != "2025-11-25" {
		t.Errorf("the DELETE carried Mcp-Protocol-Version = %q", got)
	}
	time.Sleep(200 * time.Millisecond)
	reqs := f.requests()
	if last := reqs[len(reqs)-1]; last.HTTP != http.MethodDelete {
		t.Errorf("the DELETE is not the last request: %v", f.methods())
	}
	if n := len(deletesOf(t, f, 0)); n != 1 {
		t.Errorf("%d DELETEs, want 1: %v", n, f.methods())
	}
}

func TestALegacySessionOpenedByAFallbackIsEndedWithADelete(t *testing.T) {
	t.Run("the probe's fallback", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.tools, c.session = rawTools(2), "real" })
		url := strayed(t, f) // the probe's answer carries "stray": never noted
		listed, err := newClient().ListTools(context.Background(), target(f, func(t *kernel.UpstreamTarget) { t.URL = url }))
		if err != nil || listed.Protocol != "2025-11-25" {
			t.Fatalf("ListTools: %v, protocol %q", err, listed.Protocol)
		}
		exactlyOneDelete(t, f, "real")
	})
	t.Run("a call's fallback", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.session = "call-1" })
		if _, err := callTool(context.Background(), newClient(), target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		exactlyOneDelete(t, f, "call-1")
	})
	t.Run("a re-probe from modern to legacy", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern = true })
		c := newClient()
		if _, err := c.ListTools(context.Background(), target(f)); err != nil {
			t.Fatal(err)
		}
		noDeletes(t, f) // the modern sync ended nothing
		f.set(func(c *cfg) { c.modern, c.requireSession, c.session = false, true, "re-1" })
		f.reset()
		if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err != nil {
			t.Fatal(err)
		}
		exactlyOneDelete(t, f, "re-1")
		wantSent(t, f, "POST tools/call", "POST server/discover", "POST initialize", "POST notifications/initialized", "POST tools/call", "DELETE")
	})
}

func TestAModernOperationSendsNoDelete(t *testing.T) {
	t.Run("probed, then cached, with a session id on every modern answer", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern, c.tools = true, rawTools(2) })
		url := strayed(t, f)
		c := newClient()
		at := target(f, func(t *kernel.UpstreamTarget) { t.URL = url })
		listed, err := c.ListTools(context.Background(), at)
		if err != nil || listed.Protocol != "2026-07-28" {
			t.Fatalf("ListTools: %v, protocol %q", err, listed.Protocol)
		}
		if _, err := callTool(context.Background(), c, at, "tool_0", nil, nil); err != nil {
			t.Fatal(err)
		}
		noDeletes(t, f)
		c.Close()
	})
	t.Run("a failure in the modern era", func(t *testing.T) {
		f := newFake(t)
		f.set(func(c *cfg) { c.modern, c.failOn, c.failStatus = true, "tools/call", 500 })
		url := strayed(t, f)
		_, err := callTool(context.Background(), newClient(), modernTarget(f, func(t *kernel.UpstreamTarget) { t.URL = url }), "t", nil, nil)
		_ = wantKind(t, err, kernel.UpstreamTransport)
		noDeletes(t, f)
	})
	t.Run("a re-probe from legacy to modern", func(t *testing.T) {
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
		noDeletes(t, f)
	})
}
