// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestStartPrefersLessBusy(t *testing.T) {
	stubs := []*stub{newStub(7, 8), newStub(1, 8), newStub(4, 8)}
	f, r, ips := runners(t, stubs...)
	rnd := &script{}
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
	primeLoads(c)
	busiest := index(t, c, ips[0])
	for a := range 3 {
		for b := range 2 {
			rnd.load(a, b)
			before := stubs[0].starts()
			run, step, err := c.Start(context.Background(), newRun())
			if err != nil {
				t.Fatal(err)
			}
			if step.Type != "done" || run == nil {
				t.Fatalf("step %+v", step)
			}
			// The pair (a, b) always holds a runner other than the busiest.
			if stubs[0].starts() != before {
				t.Fatalf("pair (%d,%d): the run went to the busiest runner (index %d)", a, b, busiest)
			}
		}
	}
}

func TestStartEvensLoad(t *testing.T) {
	stubs := []*stub{newStub(0, 1000), newStub(0, 1000), newStub(0, 1000)}
	for _, s := range stubs {
		s.set(func(s *stub) { s.hold, s.step = true, callStep })
	}
	f, r, _ := runners(t, stubs...)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	for range 300 {
		if _, _, err := c.Start(context.Background(), newRun()); err != nil {
			t.Fatal(err)
		}
	}
	lo, hi := 300, 0
	for _, s := range stubs {
		n := s.starts()
		lo, hi = min(lo, n), max(hi, n)
	}
	if hi-lo > 10 {
		t.Fatalf("runs per runner from %d to %d: spread over 10%%", lo, hi)
	}
}

func TestStaleLoadPolled(t *testing.T) {
	s := newStub(1, 4)
	f, r, _ := runners(t, s)
	var mu sync.Mutex
	now := time.Unix(1_000_000, 0)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), now: clock})
	start := func() {
		t.Helper()
		if _, _, err := c.Start(context.Background(), newRun()); err != nil {
			t.Fatal(err)
		}
	}
	polls := func(want int) {
		t.Helper()
		eventually(t, fmt.Sprintf("/readyz number %d", want), func() bool { return s.count(http.MethodGet, "/readyz") >= want })
		time.Sleep(20 * time.Millisecond)
		if n := s.count(http.MethodGet, "/readyz"); n != want {
			t.Fatalf("/readyz asked %d times, want %d", n, want)
		}
	}
	// The load is unknown before the first start: one poll.
	start()
	polls(1)
	// The start reported a load, fresh for 10 s.
	advance(9 * time.Second)
	start()
	polls(1)
	// The last load is now 11 s old.
	advance(11 * time.Second)
	start()
	polls(2)
	// A runner that reports no load is asked at most once per 10 s.
	s.set(func(s *stub) { s.noLoad = true })
	advance(11 * time.Second)
	start()
	polls(3)
	start()
	advance(9 * time.Second)
	start()
	polls(3)
	advance(time.Second)
	start()
	polls(4)
}

func TestRefreshAddsRunner(t *testing.T) {
	stubs := []*stub{newStub(4, 8), newStub(4, 8), newStub(4, 8)}
	f, r, ips := runners(t, stubs...)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Refresh: 10 * time.Millisecond})
	primeLoads(c)
	fourth := newStub(4, 8)
	f.serve(t, "10.0.0.4:8080", fourth)
	r.set("runners", append(ips, "10.0.0.4")...)
	eventually(t, "a run on the new runner", func() bool {
		if _, _, err := c.Start(context.Background(), newRun()); err != nil {
			t.Fatal(err)
		}
		return fourth.starts() > 0
	})
}

func TestRefreshKeepsLastSet(t *testing.T) {
	stubs := []*stub{newStub(0, 2), newStub(0, 2)}
	f, r, _ := runners(t, stubs...)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Refresh: 10 * time.Millisecond})
	for _, bad := range []func(){
		func() { r.set("runners") },
		func() { r.fail(errors.New("timeout")) },
	} {
		before := r.lookups()
		bad()
		eventually(t, "two more lookups", func() bool { return r.lookups() >= before+2 })
		c.mu.Lock()
		n := len(c.endpoints)
		c.mu.Unlock()
		if n != 2 {
			t.Fatalf("%d runners after a bad lookup", n)
		}
		if _, _, err := c.Start(context.Background(), newRun()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewRejectsURL(t *testing.T) {
	bad := map[string][]string{
		"empty list":     nil,
		"empty entry":    {"http://a", " "},
		"ftp":            {"ftp://runner"},
		"userinfo":       {"http://u:p@runner"},
		"query":          {"http://runner/?q"},
		"empty query":    {"http://runner/?"},
		"fragment":       {"http://runner/#f"},
		"no host":        {"http://"},
		"not a URL":      {"http://[::1"},
		"relative":       {"runner:8080"},
		"bad port":       {"http://runner:http"},
		"opaque":         {"http:runner"},
		"bare host name": {"runner"},
	}
	for name, urls := range bad {
		t.Run(name, func(t *testing.T) {
			c, err := New(Config{URLs: urls, Token: kernel.NewSecret(testToken), Licence: func() string { return testLicence }})
			if err == nil {
				c.Close()
				t.Fatal("accepted")
			}
		})
	}
	if _, err := New(Config{URLs: []string{"http://127.0.0.1:1"}, Licence: func() string { return "" }}); err == nil {
		t.Error("accepted no token")
	}
	if _, err := New(Config{URLs: []string{"http://127.0.0.1:1"}, Token: kernel.NewSecret(testToken)}); err == nil {
		t.Error("accepted no licence")
	}
	other := &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) { return nil, errors.New("x") })}
	if _, err := New(Config{URLs: []string{"http://127.0.0.1:1"}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }, HTTP: other}); err == nil {
		t.Error("accepted a transport the client cannot pin to an address")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIPLiteral(t *testing.T) {
	s := newStub(0, 2)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	r := newResolver()
	c := newClient(t, Config{URLs: []string{srv.URL + "/"}, Resolver: r})
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if r.lookups() != 0 || s.starts() != 1 {
		t.Fatalf("lookups %d, starts %d", r.lookups(), s.starts())
	}
}

func TestPathPrefix(t *testing.T) {
	var path atomic.Value
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.1:80", http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPost {
			path.Store(q.URL.Path)
		}
		_, _ = io.ReadAll(q.Body)
		_, _ = io.WriteString(w, doneStep)
	}))
	r.set("runner", "10.0.0.1")
	c := newClient(t, Config{URLs: []string{"http://runner/code/"}, Resolver: r, HTTP: f.client()})
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if p, _ := path.Load().(string); p != "/code/v1/runs" {
		t.Fatalf("path %q", p)
	}
}

func TestTLSServerName(t *testing.T) {
	var host atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		host.Store(q.Host)
		_, _ = io.ReadAll(q.Body)
		_, _ = io.WriteString(w, doneStep)
	}))
	t.Cleanup(srv.Close)
	f, r := newFleet(), newResolver()
	f.route("10.0.0.1:443", srv.Listener.Addr().String())
	r.set("example.com", "10.0.0.1")
	base, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("not an *http.Transport")
	}
	c := newClient(t, Config{URLs: []string{"https://example.com"}, Resolver: r, HTTP: &http.Client{Transport: f.transport(base)}})
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if h, _ := host.Load().(string); h != "example.com" {
		t.Fatalf("Host %q", h)
	}
}

func TestParseLoad(t *testing.T) {
	good := map[string][2]int{"0/1": {0, 1}, "7/8": {7, 8}, "9/8": {9, 8}}
	for h, want := range good {
		busy, total, ok := parseLoad(h)
		if !ok || busy != want[0] || total != want[1] {
			t.Errorf("%q: %d/%d %v", h, busy, total, ok)
		}
	}
	for _, h := range []string{"", "1", "1/0", "-1/4", "a/4", "1/b", "1/2/3", "1/2000000"} {
		if _, _, ok := parseLoad(h); ok {
			t.Errorf("%q accepted", h)
		}
	}
}

// An invalid entry is named by its position: the entry may hold a password.
func TestNewErrorHidesEntry(t *testing.T) {
	_, err := New(Config{URLs: []string{"http://10.0.0.1", "http://u:p@runner"}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }})
	if err == nil {
		t.Fatal("accepted")
	}
	msg := err.Error()
	if strings.Contains(msg, "u:p") || strings.Contains(msg, "p@") || !strings.Contains(msg, "entry 2") {
		t.Fatalf("error %q", msg)
	}
}

// The token and the licence go in clear text only to a loopback, private, link-local or CGNAT
// address (kernel.PlainTextAllowed).
func TestPlainTextOnlyToPrivate(t *testing.T) {
	for _, u := range []string{"http://8.8.8.8", "http://[2001:4860::8888]:8080", "http://[::ffff:8.8.8.8]"} {
		if c, err := New(Config{URLs: []string{u}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }}); err == nil {
			c.Close()
			t.Errorf("%s accepted", u)
		}
	}
	for _, u := range []string{"http://127.0.0.1", "http://10.1.2.3", "http://[fe80::1]", "http://100.64.0.1", "http://[::ffff:192.168.0.1]", "https://8.8.8.8"} {
		c, err := New(Config{URLs: []string{u}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }})
		if err != nil {
			t.Errorf("%s: %v", u, err)
			continue
		}
		c.Close()
	}
}

// A public address under an http name is dropped and never dialled; https takes any address.
func TestPlainTextResolvedAddresses(t *testing.T) {
	private := newStub(0, 2)
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.1:8080", private)
	var public atomic.Int64
	f.serve(t, "8.8.8.8:8080", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { public.Add(1) }))
	r.set("runners", "8.8.8.8", "10.0.0.1", "not-an-address")
	r.set("secure", "203.0.113.5")
	c := newClient(t, Config{URLs: []string{"http://runners:8080", "https://secure"}, Resolver: r, HTTP: f.client()})
	c.mu.Lock()
	var keys []string
	for _, e := range c.endpoints {
		keys = append(keys, e.label)
	}
	c.mu.Unlock()
	want := []string{"http://10.0.0.1:8080 (runners)", "https://203.0.113.5:443 (secure)"}
	if fmt.Sprint(keys) != fmt.Sprint(want) {
		t.Fatalf("runners %q, want %q", keys, want)
	}
	rnd := &script{}
	c2 := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
	for range 5 {
		if _, _, err := c2.Start(context.Background(), newRun()); err != nil {
			t.Fatal(err)
		}
	}
	if public.Load() != 0 || private.starts() != 5 {
		t.Fatalf("public %d, private %d", public.Load(), private.starts())
	}
}

// The per-runner transport speaks HTTP/1.1 only, even to a server that offers h2.
func TestNoHTTP2(t *testing.T) {
	var proto atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPost {
			proto.Store(q.Proto)
		}
		_, _ = io.ReadAll(q.Body)
		_, _ = io.WriteString(w, doneStep)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	base, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("not an *http.Transport")
	}
	c := newClient(t, Config{URLs: []string{srv.URL}, HTTP: &http.Client{Transport: base}})
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if p, _ := proto.Load().(string); p != "HTTP/1.1" {
		t.Fatalf("proto %q", p)
	}
}

// The deprecated dial hooks would bypass the pinning to an address.
func TestNewRejectsDeprecatedDial(t *testing.T) {
	dial := func(string, string) (net.Conn, error) { return nil, errors.New("x") }
	for name, tr := range map[string]*http.Transport{
		"Dial":    {Dial: dial}, //nolint:staticcheck // the deprecated hook under test
		"DialTLS": {DialTLS: dial},
	} {
		if c, err := New(Config{URLs: []string{"http://127.0.0.1:1"}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }, HTTP: &http.Client{Transport: tr}}); err == nil {
			c.Close()
			t.Errorf("%s accepted", name)
		}
	}
}

// runnerKeepAlive is how long the runner keeps an idle connection open (keep_alive in
// ee/code-runner/crates/service/src/conn.rs). The client must drop its idle connections sooner, or
// it may send a request on one the runner has just closed.
const runnerKeepAlive = 65 * time.Second

func TestIdleConnectionsClosedBeforeRunner(t *testing.T) {
	for name, base := range map[string]*http.Transport{
		"default":     nil,
		"no timeout":  {},
		"longer":      {IdleConnTimeout: 5 * time.Minute},
		"shorter one": {IdleConnTimeout: 5 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			hc := &http.Client{}
			if base != nil {
				hc.Transport = base
			}
			c := newClient(t, Config{URLs: []string{"http://127.0.0.1:1"}, HTTP: hc})
			c.mu.Lock()
			defer c.mu.Unlock()
			if len(c.endpoints) != 1 {
				t.Fatalf("%d endpoints", len(c.endpoints))
			}
			got := c.endpoints[0].transport.IdleConnTimeout
			if got <= 0 || got >= runnerKeepAlive {
				t.Fatalf("IdleConnTimeout %v, want above 0 and below %v", got, runnerKeepAlive)
			}
			if base != nil && base.IdleConnTimeout > 0 && base.IdleConnTimeout < got {
				t.Fatalf("IdleConnTimeout %v, longer than the configured %v", got, base.IdleConnTimeout)
			}
		})
	}
}

// deadResolver never answers for the names in dead: a lookup of one ends at its timeout. Other
// names come from next.
type deadResolver struct {
	dead map[string]bool
	next Resolver
}

func (r deadResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	if r.dead[host] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return r.next.LookupHost(ctx, host)
}

// The names are looked up in parallel: two names that never answer hold New up for one lookup
// timeout (5 s), not two, and the name that answers is used.
func TestLookupsInParallel(t *testing.T) {
	live := newStub(0, 2)
	f, r, _ := runners(t, live)
	res := deadResolver{dead: map[string]bool{"dead-a": true, "dead-b": true}, next: r}
	began := time.Now()
	c := newClient(t, Config{URLs: []string{"http://dead-a:8080", "http://dead-b:8080", "http://runners:8080"}, Resolver: res, HTTP: f.client()})
	if took := time.Since(began); took > lookupTimeout+2*time.Second {
		t.Fatalf("New took %v with two dead names", took)
	}
	if _, _, err := c.Start(context.Background(), newRun()); err != nil || live.starts() != 1 {
		t.Fatalf("err %v, starts %d", err, live.starts())
	}
}

// Each runner keeps as many idle connections as it may serve runs at once, so that under load a
// resume reuses one rather than dialling (Go's default keeps 2 per host).
func TestIdleConnectionsPerRunner(t *testing.T) {
	for name, base := range map[string]*http.Transport{
		"default": nil,
		"few":     {MaxIdleConns: 10, MaxIdleConnsPerHost: 2},
		"more":    {MaxIdleConns: 0, MaxIdleConnsPerHost: 1000},
	} {
		t.Run(name, func(t *testing.T) {
			hc := &http.Client{}
			if base != nil {
				hc.Transport = base
			}
			c := newClient(t, Config{URLs: []string{"http://127.0.0.1:1"}, HTTP: hc})
			c.mu.Lock()
			defer c.mu.Unlock()
			tr := c.endpoints[0].transport
			if tr.MaxIdleConnsPerHost < 256 || (tr.MaxIdleConns != 0 && tr.MaxIdleConns < tr.MaxIdleConnsPerHost) {
				t.Fatalf("MaxIdleConnsPerHost %d, MaxIdleConns %d", tr.MaxIdleConnsPerHost, tr.MaxIdleConns)
			}
			if base != nil && base.MaxIdleConnsPerHost > 256 && tr.MaxIdleConnsPerHost != base.MaxIdleConnsPerHost {
				t.Fatalf("MaxIdleConnsPerHost %d, below the configured %d", tr.MaxIdleConnsPerHost, base.MaxIdleConnsPerHost)
			}
		})
	}
}

// A public address under an http name is logged once, not on every lookup; again only after it was
// gone from an answer and came back.
func TestDroppedAddressLoggedOnce(t *testing.T) {
	private := newStub(0, 2)
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.1:8080", private)
	r.set("runners", "8.8.8.8", "10.0.0.1")
	var logs bytes.Buffer
	var logMu sync.Mutex
	newClient(t, Config{
		URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Refresh: 5 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil)),
	})
	dropped := func() int {
		logMu.Lock()
		defer logMu.Unlock()
		return strings.Count(logs.String(), "address=8.8.8.8")
	}
	lookups := func(n int) {
		before := r.lookups()
		eventually(t, "more lookups", func() bool { return r.lookups() >= before+n })
	}
	lookups(5)
	if n := dropped(); n != 1 {
		t.Fatalf("logged %d times", n)
	}
	r.set("runners", "10.0.0.1")
	lookups(2)
	r.set("runners", "8.8.8.8", "10.0.0.1")
	lookups(5)
	if n := dropped(); n != 2 {
		t.Fatalf("logged %d times after it came back", n)
	}
}
