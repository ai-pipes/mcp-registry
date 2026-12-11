package upstream

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// roundTrips records the requests it is given and answers them with answer.
type roundTrips struct {
	mu     sync.Mutex
	reqs   []*http.Request
	answer func(*http.Request) (*http.Response, error)
}

func (r *roundTrips) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return r.answer(req)
}

func (r *roundTrips) seen() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.reqs...)
}

// countingReader serves n bytes and counts what was read.
type countingReader struct {
	mu   sync.Mutex
	left int
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.left)
	c.left -= n
	c.read += n
	return n, nil
}

func (c *countingReader) Close() error { return nil }

func answerWith(status int, body io.ReadCloser, header http.Header) func(*http.Request) (*http.Response, error) {
	return func(req *http.Request) (*http.Response, error) {
		if body == nil {
			body = http.NoBody
		}
		if header == nil {
			header = http.Header{}
		}
		return &http.Response{StatusCode: status, Header: header, Body: body, Request: req}, nil
	}
}

func TestEndSessionSendsOneDelete(t *testing.T) {
	rt := &roundTrips{answer: answerWith(http.StatusNoContent, nil, nil)}
	headers := hdr(map[string]string{"Authorization": "Bearer tok-1", "X-Extra": "yes", "Mcp-Session-Id": "evil", "Mcp-Protocol-Version": "1999-01-01"})
	endSession(rt, "http://upstream.example/mcp", headers, kernel.NewSecret("s-1"), "2025-11-25")
	reqs := rt.seen()
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodDelete || r.URL.String() != "http://upstream.example/mcp" {
		t.Errorf("%s %s", r.Method, r.URL)
	}
	for k, want := range map[string]string{"Authorization": "Bearer tok-1", "X-Extra": "yes", "Mcp-Session-Id": "s-1", "Mcp-Protocol-Version": "2025-11-25"} {
		if got := r.Header.Values(k); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want %q", k, got, want)
		}
	}
	// no negotiated version: no protocol header at all
	rt2 := &roundTrips{answer: answerWith(http.StatusMethodNotAllowed, nil, nil)}
	endSession(rt2, "http://upstream.example/mcp", nil, kernel.NewSecret("s-2"), "")
	if r := rt2.seen(); len(r) != 1 || r[0].Header.Get("Mcp-Protocol-Version") != "" || r[0].Header.Get("Mcp-Session-Id") != "s-2" {
		t.Errorf("without a version: %v", r)
	}
}

func TestEndSessionFollowsNoRedirect(t *testing.T) {
	rt := &roundTrips{answer: answerWith(http.StatusTemporaryRedirect, nil, http.Header{"Location": {"http://elsewhere.example/"}})}
	endSession(rt, "http://upstream.example/mcp", nil, kernel.NewSecret("s"), "2025-11-25")
	if n := len(rt.seen()); n != 1 {
		t.Fatalf("%d requests: a redirect was followed", n)
	}
}

func TestEndSessionReadsAtMost4KiB(t *testing.T) {
	body := &countingReader{left: 1 << 20}
	rt := &roundTrips{answer: answerWith(http.StatusOK, body, nil)}
	endSession(rt, "http://upstream.example/mcp", nil, kernel.NewSecret("s"), "")
	if body.read > endSessionReadLimit {
		t.Fatalf("read %d bytes", body.read)
	}
}

func TestEndSessionIsBounded(t *testing.T) {
	rt := &roundTrips{answer: func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}}
	start := time.Now()
	endSession(rt, "http://upstream.example/mcp", nil, kernel.NewSecret("s"), "")
	if d := time.Since(start); d < endSessionTimeout-100*time.Millisecond || d > endSessionTimeout+500*time.Millisecond {
		t.Fatalf("took %v, want about %v", d, endSessionTimeout)
	}
}

// deletesOf waits up to 3 s for n DELETEs at the fake and returns those it saw.
func deletesOf(t *testing.T, f *fake, n int) []seen {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var out []seen
		for _, r := range f.requests() {
			if r.HTTP == http.MethodDelete {
				out = append(out, r)
			}
		}
		if len(out) >= n || time.Now().After(deadline) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A legacy operation that got a session id ends it with one DELETE; the operation does not wait for
// it, also when the upstream never answers it, and Close waits at most its bound.
func TestSessionDeleteNeverHoldsTheOperation(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.tools, c.session, c.hangDelete = rawTools(2), "s-1", true })
	c := newClient()
	start := time.Now()
	if got, err := c.ListTools(context.Background(), target(f)); err != nil || len(got.Tools) != 2 {
		t.Fatalf("ListTools: %v, %d tools", err, len(got.Tools))
	}
	if _, err := callTool(context.Background(), c, target(f), "tool_0", nil, nil); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("two operations took %v: they waited for their DELETE", d)
	}
	if d := deletesOf(t, f, 2); len(d) != 2 || d[0].Header.Get("Mcp-Session-Id") != "s-1" {
		t.Fatalf("DELETEs: %v", f.methods())
	}
	start = time.Now()
	c.Close()
	if d := time.Since(start); d > endSessionTimeout+time.Second {
		t.Fatalf("Close took %v", d)
	}
}

// A failure after the session started still ends the session; a session-less upstream gets no
// DELETE.
func TestSessionDeleteAfterAFailure(t *testing.T) {
	f := newFake(t)
	f.set(func(c *cfg) { c.session, c.failOn, c.failStatus = "s-9", "tools/call", 500 })
	c := newClient()
	if _, err := callTool(context.Background(), c, target(f), "t", nil, nil); err == nil {
		t.Fatal("no failure")
	}
	if d := deletesOf(t, f, 1); len(d) != 1 || d[0].Header.Get("Mcp-Session-Id") != "s-9" {
		t.Fatalf("DELETEs after a failure: %v", f.methods())
	}
	f401 := newFake(t)
	f401.set(func(c *cfg) { c.session, c.failOn, c.failStatus = "s-401", "tools/call", http.StatusUnauthorized })
	_, err := callTool(context.Background(), c, target(f401), "t", nil, nil)
	_ = wantKind(t, err, kernel.UpstreamUnauthorized)
	if d := deletesOf(t, f401, 1); len(d) != 1 {
		t.Fatalf("DELETEs after a 401: %v", f401.methods())
	}
	plain := newFake(t)
	plain.set(func(c *cfg) { c.tools = rawTools(1) })
	if _, err := c.ListTools(context.Background(), target(plain)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	for _, r := range plain.requests() {
		if r.HTTP == http.MethodDelete || strings.Contains(r.RPC, "delete") {
			t.Fatalf("a DELETE without a session: %v", plain.methods())
		}
	}
	c.Close()
}

// An operation that ends while Close runs either sends its DELETE before Close's wait (and Close
// waits for it) or, once Close has begun, sends none and never touches the wait group: the race
// detector and the WaitGroup's own misuse check see nothing, and nothing is sent after Close.
func TestAnOperationEndingDuringCloseSendsNothingAfterIt(t *testing.T) {
	for range 50 {
		f := newFake(t)
		c := newClient()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				op := &operation{headers: hdr(map[string]string{"Authorization": "Bearer x"})}
				op.noteSession("s-close")
				<-start
				c.endSessionOf(f.url(), op)
			}()
		}
		closed := make(chan struct{})
		go func() {
			<-start
			c.Close()
			close(closed)
		}()
		close(start)
		wg.Wait()
		<-closed
		before := len(deletesOf(t, f, 0))
		op := &operation{}
		op.noteSession("s-late")
		c.endSessionOf(f.url(), op) // after Close returned: nothing is sent
		time.Sleep(20 * time.Millisecond)
		for _, r := range f.requests() {
			if r.Header.Get("Mcp-Session-Id") == "s-late" {
				t.Fatal("a DELETE was sent after Close")
			}
		}
		if after := len(deletesOf(t, f, 0)); after != before {
			t.Fatalf("%d DELETEs after Close returned, %d before", after, before)
		}
	}
}
