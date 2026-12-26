package upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// hit is one request as the tracked server saw it: on which connection, at which path, with which
// credential.
type hit struct {
	conn int64
	path string
	rpc  string
	auth []string
	only string // X-Only-A
	args string // the arguments of a tools/call
}

type connKey struct{}

// tracked is the fake behind a server that numbers its connections and records which connection
// each request came on, and which connections it saw closed.
type tracked struct {
	*fake
	opened atomic.Int64

	mu     sync.Mutex
	hits   []hit
	closed map[int64]bool
	conns  map[net.Conn]int64
}

// newTracked starts the fake on a server that closes idle keep-alive connections after idle (0:
// the server's default, never).
func newTracked(t *testing.T, idle time.Duration) *tracked {
	t.Helper()
	tr := newTrackedUnstarted(t)
	tr.srv.Config.IdleTimeout = idle
	tr.srv.Start()
	return tr
}

// newTrackedInMemory starts the fake on httptest's in-memory network, for a synctest bubble: a
// goroutine waiting on a real socket would keep the bubble's clock from advancing. The client's
// transport for the target is given the dialer of that network; everything else in it is the
// product's.
func newTrackedInMemory(t *testing.T, c *Client) (*tracked, kernel.UpstreamTarget) {
	t.Helper()
	tr := newTrackedUnstarted(t)
	network, ok := tr.srv.Client().Transport.(*http.Transport) // Client starts the server
	if !ok {
		t.Fatal("the test server's transport is not a *http.Transport")
	}
	tg := target(tr.fake)
	c.pool.transport(tg.URL).DialContext = network.DialContext
	return tr, tg
}

func newTrackedUnstarted(t *testing.T) *tracked {
	t.Helper()
	tr := &tracked{fake: &fake{replies: make(chan struct{}, 1024)}, closed: map[int64]bool{}, conns: map[net.Conn]int64{}}
	srv := httptest.NewTestServer(t, http.HandlerFunc(tr.serve)) // closed by the test's cleanup
	srv.Config.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		id := tr.opened.Add(1)
		tr.mu.Lock()
		tr.conns[c] = id
		tr.mu.Unlock()
		return context.WithValue(ctx, connKey{}, id)
	}
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		if s != http.StateClosed && s != http.StateHijacked {
			return
		}
		tr.mu.Lock()
		defer tr.mu.Unlock()
		tr.closed[tr.conns[c]] = true
	}
	tr.srv = srv
	return tr
}

func (tr *tracked) serve(w http.ResponseWriter, r *http.Request) {
	id, _ := r.Context().Value(connKey{}).(int64)
	h := hit{conn: id, path: r.URL.Path, auth: r.Header.Values("Authorization"), only: r.Header.Get("X-Only-A")}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var in struct {
		Method string `json:"method"`
		Params struct {
			Arguments json.RawMessage `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &in)
	h.rpc, h.args = in.Method, string(in.Params.Arguments)
	tr.mu.Lock()
	tr.hits = append(tr.hits, h)
	tr.mu.Unlock()
	r.Body = io.NopCloser(bytes.NewReader(body)) // the fake reads it again
	tr.ServeHTTP(w, r)
}

func (tr *tracked) seen() []hit {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]hit(nil), tr.hits...)
}

func (tr *tracked) isClosed(id int64) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.closed[id]
}

// waitClosed waits up to two seconds for the server to see connection id closed.
func (tr *tracked) waitClosed(t *testing.T, id int64) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if tr.isClosed(id) {
			return
		}
	}
	t.Fatalf("connection %d is still open", id)
}

func call(t *testing.T, c *Client, tg kernel.UpstreamTarget) {
	t.Helper()
	if _, err := callTool(context.Background(), c, tg, "echo", nil, json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
}

// Consecutive operations to one URL run on one connection: no handshake, and no socket left in
// TIME_WAIT, per operation.
func TestOperationsToOneURLReuseOneConnection(t *testing.T) {
	tr := newTracked(t, 0)
	tr.set(func(c *cfg) { c.tools = rawTools(2) })
	c := newClient()
	defer c.Close()
	tg := target(tr.fake)
	for range 5 {
		call(t, c, tg)
	}
	if _, err := c.ListTools(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	if n := tr.opened.Load(); n != 1 {
		t.Fatalf("%d connections opened for 6 operations, want 1", n)
	}
	// three requests per operation, plus the era probe of the first call (later calls follow the
	// cached era) and of the sync (which always probes)
	if n := len(tr.seen()); n != 6*3+2 {
		t.Fatalf("%d requests, want 20", n)
	}
}

// An SSE answer whose last chunk comes in a later packet than its event (as the Go SDK's server
// sends tools/call) still hands its connection back: the end of the operation waits for the SDK's
// drain of the body instead of cancelling the request under it, which made the HTTP layer close
// the connection. The clock is the bubble's, so the last chunk is always 2 ms late, within
// drainWait, however busy the machine is.
func TestASlowStreamEndStillReusesTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newClient()
		defer c.Close()
		tr, tg := newTrackedInMemory(t, c)
		tr.set(func(c *cfg) { c.sse, c.tail = true, 2*time.Millisecond })
		for range 5 {
			call(t, c, tg)
		}
		if n := tr.opened.Load(); n != 1 {
			t.Fatalf("%d connections opened for 5 operations, want 1", n)
		}
	})
}

// The wait for a slow stream end is bounded: a body that never ends costs the operation at most
// drainWait, and that connection is then dropped.
func TestAStreamThatNeverEndsDoesNotHoldTheOperation(t *testing.T) {
	tr := newTracked(t, 0)
	tr.set(func(c *cfg) { c.sse, c.tail = true, time.Minute })
	c := newClient()
	defer c.Close()
	start := time.Now()
	call(t, c, target(tr.fake))
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the operation took %v", d)
	}
	tr.waitClosed(t, 1)
}

// Two URLs on the same host and port are two upstreams: they never share a connection.
func TestTwoURLsOnOneHostNeverShareAConnection(t *testing.T) {
	tr := newTracked(t, 0)
	c := newClient()
	defer c.Close()
	a := target(tr.fake, func(tg *kernel.UpstreamTarget) { tg.URL = tr.srv.URL + "/a" })
	b := target(tr.fake, func(tg *kernel.UpstreamTarget) { tg.URL = tr.srv.URL + "/b" })
	for range 3 {
		call(t, c, a)
		call(t, c, b)
	}
	pathOf := map[int64]string{}
	for _, h := range tr.seen() {
		if p, ok := pathOf[h.conn]; ok && p != h.path {
			t.Fatalf("connection %d carried %s and %s", h.conn, p, h.path)
		}
		pathOf[h.conn] = h.path
	}
	if n := tr.opened.Load(); n != 2 {
		t.Fatalf("%d connections, want one per URL", n)
	}
}

// A target's headers are set on its own requests only: over connections that other operations
// with other credentials used before, concurrently, no request carries another operation's header.
func TestHeadersNeverCrossOperationsOnAReusedConnection(t *testing.T) {
	tr := newTracked(t, 0)
	c := newClient()
	defer c.Close()
	a := target(tr.fake, func(tg *kernel.UpstreamTarget) {
		tg.Headers = hdr(map[string]string{"Authorization": "Bearer A", "X-Only-A": "1"})
	})
	b := target(tr.fake, func(tg *kernel.UpstreamTarget) {
		tg.Headers = hdr(map[string]string{"Authorization": "Bearer B"})
	})
	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := range 20 {
		wg.Go(func() {
			for j := range 5 {
				tg, who := a, "A"
				if (i+j)%2 == 1 {
					tg, who = b, "B"
				}
				res, err := callTool(context.Background(), c, tg, "echo", nil, json.RawMessage(fmt.Sprintf(`{"who":%q}`, who)))
				if err != nil {
					errs <- err
					return
				}
				if !strings.Contains(string(res), `\"who\":\"`+who+`\"`) {
					errs <- fmt.Errorf("call of %s answered %s", who, res)
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	hits := tr.seen()
	for _, h := range hits {
		if len(h.auth) != 1 || (h.auth[0] != "Bearer A" && h.auth[0] != "Bearer B") {
			t.Fatalf("%s carried Authorization %q", h.rpc, h.auth)
		}
		if (h.auth[0] == "Bearer A") != (h.only == "1") {
			t.Fatalf("%s with %s carried X-Only-A %q", h.rpc, h.auth[0], h.only)
		}
		if h.rpc == "tools/call" && h.args != fmt.Sprintf(`{"who":%q}`, strings.TrimPrefix(h.auth[0], "Bearer ")) {
			t.Fatalf("the call %s went out with %s", h.args, h.auth[0])
		}
	}
	// 20 operations in flight need about 20 connections (a few more while a finished response's
	// connection is on its way back to the pool); without reuse there would be one per operation.
	if opened := tr.opened.Load(); opened > int64(len(hits))/4 {
		t.Fatalf("%d connections for %d requests: connections were not reused", opened, len(hits))
	}
}

// After an upstream closed an idle keep-alive connection (after 1 s here) and the client noticed,
// the next operation opens a new connection and succeeds. This is not the race of a close that
// arrives while a request is written: that one is avoided by idleConnTimeout being shorter than
// the upstreams' own idle timeouts, which no test here can force.
func TestTheNextCallReconnectsAfterTheUpstreamClosedAnIdleConnection(t *testing.T) {
	tr := newTracked(t, time.Second)
	c := newClient()
	defer c.Close()
	tg := target(tr.fake)
	for i := range 3 {
		if i > 0 {
			time.Sleep(1500 * time.Millisecond)
		}
		call(t, c, tg)
	}
	if n := tr.opened.Load(); n != 3 {
		t.Fatalf("%d connections, want one per call (the upstream closed each in between)", n)
	}
}

// The gateway closes a connection idle for idleConnTimeout itself; the next operation opens a new
// one, which is where the dialer (netguard's, with DenyPrivate) judges the address again.
func TestAnIdleConnectionIsClosedAfterTheIdleTimeout(t *testing.T) {
	if idleConnTimeout != 4*time.Second {
		t.Fatalf("idleConnTimeout = %v", idleConnTimeout)
	}
	tr := newTracked(t, 0)
	c := newClient()
	defer c.Close()
	tg := target(tr.fake)
	call(t, c, tg)
	start := time.Now()
	time.Sleep(idleConnTimeout - time.Second)
	if tr.isClosed(1) {
		t.Fatalf("the connection closed after %v, before the idle timeout", time.Since(start))
	}
	for !tr.isClosed(1) {
		if time.Since(start) > idleConnTimeout+3*time.Second {
			t.Fatal("the idle connection is still open")
		}
		time.Sleep(20 * time.Millisecond)
	}
	call(t, c, tg)
	if n := tr.opened.Load(); n != 2 {
		t.Fatalf("%d connections, want 2", n)
	}
}

// A shared transport keeps the guard of DenyPrivate: every operation is refused again, nothing
// reaches the upstream.
func TestDenyPrivateRefusesEveryOperationOfASharedTransport(t *testing.T) {
	f := newFake(t)
	c := New(Options{DenyPrivate: true})
	defer c.Close()
	for range 3 {
		_, err := callTool(context.Background(), c, target(f), "echo", nil, json.RawMessage(`{}`))
		_ = wantKind(t, err, kernel.UpstreamTransport)
	}
	if n := len(f.requests()); n != 0 {
		t.Fatalf("the upstream received %d requests", n)
	}
}

// An operation aborted mid-answer (the byte limit, a declared length over it, the deadline) never
// leaves its connection to the next one: that connection is closed, the next operation opens its
// own and succeeds.
func TestAnAbortedOperationLeavesNoConnectionBehind(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*cfg)
		kind  kernel.UpstreamErrorKind
		tg    func(*kernel.UpstreamTarget)
	}{
		{"byte limit", func(c *cfg) { c.hugeBody = 4 * mib }, kernel.UpstreamTooLarge, nil},
		{"declared length", func(c *cfg) { c.hugeBody, c.declared = 4*mib, 4*mib }, kernel.UpstreamTooLarge, nil},
		{"deadline", func(c *cfg) { c.delay = 3 * time.Second }, kernel.UpstreamTimeout, func(tg *kernel.UpstreamTarget) { tg.Timeout = 500 * time.Millisecond }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := newTracked(t, 0)
			c := newClient()
			defer c.Close()
			tg := target(tr.fake)
			call(t, c, tg) // a warm connection, reused by the aborted operation
			tr.set(tc.setup)
			aborted := target(tr.fake)
			if tc.tg != nil {
				tc.tg(&aborted)
			}
			_, err := callTool(context.Background(), c, aborted, "echo", nil, nil)
			_ = wantKind(t, err, tc.kind)
			hits := tr.seen()
			last := hits[len(hits)-1]
			if last.rpc != "tools/call" || last.conn != 1 {
				t.Fatalf("the aborted call: %+v (want tools/call on the warm connection)", last)
			}
			tr.waitClosed(t, 1)

			tr.set(func(c *cfg) { c.hugeBody, c.declared, c.delay = 0, 0, 0 })
			call(t, c, tg)
			after := tr.seen()[len(hits):]
			for _, h := range after {
				if h.conn == 1 {
					t.Fatalf("the next operation ran on the aborted connection: %+v", h)
				}
			}
		})
	}
}

// Close closes the idle connections; a later operation opens a new one.
func TestCloseClosesTheIdleConnections(t *testing.T) {
	tr := newTracked(t, 0)
	c := newClient()
	tg := target(tr.fake)
	call(t, c, tg)
	c.Close()
	tr.waitClosed(t, 1)
	if n := len(c.pool.byURL); n != 0 {
		t.Fatalf("%d transports kept after Close", n)
	}
	call(t, c, tg)
	if n := tr.opened.Load(); n != 2 {
		t.Fatalf("%d connections, want 2", n)
	}
	c.Close()
}

// The transport of a URL no operation used for transportTTL is dropped with its idle connections
// when another URL is used; one used recently stays.
func TestAStaleURLIsDropped(t *testing.T) {
	tr := newTracked(t, 0)
	c := newClient()
	defer c.Close()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.pool.now = func() time.Time { return now }
	a := target(tr.fake, func(tg *kernel.UpstreamTarget) { tg.URL = tr.srv.URL + "/a" })
	b := target(tr.fake, func(tg *kernel.UpstreamTarget) { tg.URL = tr.srv.URL + "/b" })
	call(t, c, a)
	call(t, c, b)
	now = now.Add(transportTTL - time.Second)
	call(t, c, b) // b is fresh again; a is not stale yet
	if got := len(c.pool.byURL); got != 2 {
		t.Fatalf("%d transports, want 2", got)
	}
	aConn := tr.seen()[0].conn
	now = now.Add(sweepEvery) // a: past the TTL since its last use, and the sweep is due
	call(t, c, b)
	c.pool.mu.Lock()
	_, kept := c.pool.byURL[a.URL]
	n := len(c.pool.byURL)
	c.pool.mu.Unlock()
	if kept || n != 1 {
		t.Fatalf("the stale URL is kept (%d transports)", n)
	}
	tr.waitClosed(t, aConn)
	call(t, c, a) // a comes back with a new transport and connection
	if got := tr.seen()[len(tr.seen())-1].conn; got == aConn {
		t.Fatal("a ran on its dropped connection")
	}
}

// The sweep runs at most once per sweepEvery, so a busy client does not search the map on every
// operation; a transport stale at a due sweep is dropped.
func TestTheSweepRunsAtMostOncePerInterval(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := newPool(false, func() time.Time { return now })
	defer p.close()
	p.transport("http://a/")
	now = now.Add(transportTTL) // a is stale and a sweep is due
	p.transport("http://b/")
	p.transport("http://c/")
	if _, ok := p.byURL["http://a/"]; ok || len(p.byURL) != 2 {
		t.Fatalf("after the first due sweep: %v", p.byURL)
	}
	start := now
	now = start.Add(transportTTL - 10*time.Second) // a due sweep, nothing stale yet
	p.transport("http://d/")
	now = start.Add(transportTTL + 10*time.Second) // b and c stale, but the last sweep was 20 s ago
	p.transport("http://d/")
	if len(p.byURL) != 3 {
		t.Fatalf("%d transports, want 3 (no sweep yet)", len(p.byURL))
	}
	now = start.Add(transportTTL - 10*time.Second + sweepEvery)
	p.transport("http://d/")
	if _, ok := p.byURL["http://d/"]; !ok || len(p.byURL) != 1 {
		t.Fatalf("after the due sweep: %v", p.byURL)
	}
}

// The sweep rotates the idle connections of a URL still in use: under steady load a connection
// never idles idleConnTimeout, so without it a re-pointed host name would never be dialled.
func TestTheSweepRotatesTheIdleConnectionsOfAURLInUse(t *testing.T) {
	tr := newTracked(t, 0)
	c := newClient()
	defer c.Close()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.pool.now = func() time.Time { return now }
	tg := target(tr.fake)
	call(t, c, tg)
	now = now.Add(sweepEvery / 2)
	call(t, c, tg) // no sweep due: the idle connection is reused
	if n := tr.opened.Load(); n != 1 {
		t.Fatalf("%d connections before the sweep, want 1", n)
	}
	now = now.Add(sweepEvery / 2)
	call(t, c, tg) // the sweep is due: it closes the idle connection, the call dials anew
	tr.waitClosed(t, 1)
	if n := tr.opened.Load(); n != 2 {
		t.Fatalf("%d connections after the sweep, want 2", n)
	}
	if got := tr.seen()[len(tr.seen())-1].conn; got != 2 {
		t.Fatalf("the call after the sweep ran on connection %d", got)
	}
}

// Upstream connections are HTTP/1.1 even with a TLS server that offers HTTP/2 (ALPN h2), they offer
// ALPN http/1.1 (the server refuses a ClientHello without ALPN, as tailscale serve closes such a
// connection and Coolify's proxy answers it in HTTP/2), and they are still reused. The client takes
// no custom root, so the transport is tested directly with the test server's certificate added to
// its own TLS configuration; a default transport with the same roots does negotiate HTTP/2 there.
func TestUpstreamConnectionsAreHTTP1EvenWhenTheServerOffersHTTP2(t *testing.T) {
	var opened atomic.Int64
	var mu sync.Mutex
	var protos []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		protos = append(protos, r.Proto+" "+r.TLS.NegotiatedProtocol)
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if len(hello.SupportedProtos) == 0 {
			return nil, errors.New("no ALPN offered")
		}
		return nil, nil
	}}
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.StartTLS()
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())

	get := func(rt http.RoundTripper) {
		t.Helper()
		op := &operation{ctx: context.Background(), cancel: func() {}, limit: mib}
		resp, err := newHTTPClient(op, rt).Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	tr := newTransport(false)
	tr.TLSClientConfig.RootCAs = roots
	defer tr.CloseIdleConnections()
	for range 3 {
		get(tr)
	}
	mu.Lock()
	got := append([]string(nil), protos...)
	mu.Unlock()
	for _, p := range got {
		if p != "HTTP/1.1 http/1.1" {
			t.Fatalf("a request arrived as %q", p)
		}
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("%d connections for 3 requests, want 1 (reused)", n)
	}

	// control: the server does offer HTTP/2
	control, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatal("http.DefaultTransport is not a *http.Transport")
	}
	h2 := control.Clone()
	h2.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	defer h2.CloseIdleConnections()
	get(h2)
	mu.Lock()
	last := protos[len(protos)-1]
	mu.Unlock()
	if last != "HTTP/2.0 h2" {
		t.Fatalf("the control request arrived as %q: the server does not offer HTTP/2", last)
	}
}
