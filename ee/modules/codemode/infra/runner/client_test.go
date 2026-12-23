// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package runner

import (
	"bytes"
	"context"
	"encoding/json"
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
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

const (
	testToken   = "runner-token"
	testLicence = "licence-key-secret"
	doneStep    = `{"type":"done","result":{"n":1}}`
	callStep    = `{"type":"call","seq":1,"function":"f","arguments":{},"line":1}`
)

// fakeResolver answers LookupHost from a table the test changes.
type fakeResolver struct {
	mu    sync.Mutex
	addrs map[string][]string
	err   error
	calls int
}

func newResolver() *fakeResolver { return &fakeResolver{addrs: map[string][]string{}} }

func (r *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return append([]string(nil), r.addrs[host]...), nil
}

func (r *fakeResolver) set(host string, addrs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = nil
	r.addrs[host] = addrs
}

func (r *fakeResolver) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

func (r *fakeResolver) lookups() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// fleet routes fake runner addresses ("10.0.0.1:8080") to test servers; any other address is a
// refused connection.
type fleet struct {
	mu    sync.Mutex
	addrs map[string]string
}

func newFleet() *fleet { return &fleet{addrs: map[string]string{}} }

func (f *fleet) serve(t *testing.T, fake string, h http.Handler) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	f.route(fake, srv.Listener.Addr().String())
}

func (f *fleet) route(fake, actual string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addrs[fake] = actual
}

func (f *fleet) transport(base *http.Transport) *http.Transport {
	t := base.Clone()
	// A new connection per request, so a test can move an address to another server.
	t.DisableKeepAlives = true
	var d net.Dialer
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		f.mu.Lock()
		actual, ok := f.addrs[addr]
		f.mu.Unlock()
		if !ok {
			return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("connection refused")}
		}
		return d.DialContext(ctx, network, actual)
	}
	return t
}

func (f *fleet) client() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: f.transport(&http.Transport{})}
}

// request is what a stub runner saw.
type request struct {
	method, path string
	header       http.Header
	body         []byte
}

// stub is a runner: it answers starts with status and step, and reports its load. With hold, every
// started run stays paused and counts as busy.
type stub struct {
	mu      sync.Mutex
	status  int
	step    string
	busy    int
	workers int
	hold    bool
	noLoad  bool
	seen    []request
	deleted chan string
}

func newStub(busy, workers int) *stub {
	return &stub{status: http.StatusOK, step: doneStep, busy: busy, workers: workers, deleted: make(chan string, 100)}
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, request{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), body: body})
	status, answer := http.StatusOK, s.step
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/readyz":
		answer = fmt.Sprintf(`{"busy":%d,"workers":%d}`, s.busy, s.workers)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/runs":
		status = s.status
		if status == http.StatusOK && s.hold {
			s.busy++
		}
	case r.Method == http.MethodDelete:
		s.load(w)
		w.WriteHeader(http.StatusNoContent)
		s.deleted <- strings.TrimPrefix(r.URL.Path, "/v1/runs/")
		return
	}
	if status != http.StatusOK {
		answer = `{"error":"refused"}`
	}
	s.load(w)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, answer)
}

func (s *stub) load(w http.ResponseWriter) {
	if !s.noLoad {
		w.Header().Set("X-Code-Runner-Load", fmt.Sprintf("%d/%d", s.busy, s.workers))
	}
}

func (s *stub) set(f func(s *stub)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// count is the number of requests with this method and path ("" = any path).
func (s *stub) count(method, path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.seen {
		if r.method == method && (path == "" || r.path == path) {
			n++
		}
	}
	return n
}

func (s *stub) starts() int { return s.count(http.MethodPost, "/v1/runs") }

func (s *stub) requests() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]request(nil), s.seen...)
}

var runCounter atomic.Int64

func newRun() StartRun {
	return StartRun{
		Protocol:  1,
		RunID:     fmt.Sprintf("00000000-0000-4000-8000-%012d", runCounter.Add(1)),
		Script:    "result = 1",
		Functions: []string{"f"},
		Limits:    DefaultLimits,
	}
}

// script is a Rand that answers from a list, then 0.
type script struct {
	mu   sync.Mutex
	next []int
}

func (s *script) pick(n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.next) == 0 {
		return 0
	}
	v := s.next[0]
	s.next = s.next[1:]
	if v >= n {
		return n - 1
	}
	return v
}

func (s *script) load(v ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next = append(s.next[:0], v...)
}

func newClient(t *testing.T, cfg Config) *Client {
	t.Helper()
	if !cfg.Token.IsSet() {
		cfg.Token = kernel.NewSecret(testToken)
	}
	if cfg.Licence == nil {
		cfg.Licence = func() string { return testLicence }
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// runners starts n stubs behind the host name "runners" (10.0.0.1 ... 10.0.0.n, port 8080).
func runners(t *testing.T, stubs ...*stub) (*fleet, *fakeResolver, []string) {
	t.Helper()
	f, r := newFleet(), newResolver()
	ips := make([]string, len(stubs))
	for i, s := range stubs {
		ips[i] = fmt.Sprintf("10.0.0.%d", i+1)
		f.serve(t, ips[i]+":8080", s)
	}
	r.set("runners", ips...)
	return f, r, ips
}

// index is the place of the runner at ip in the client's sorted set.
func index(t *testing.T, c *Client, ip string) int {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.endpoints {
		if strings.Contains(e.label, "://"+ip+":") {
			return i
		}
	}
	t.Fatalf("no runner at %s", ip)
	return -1
}

// primeLoads asks every runner its load, as the client does for a runner it has not heard from.
func primeLoads(c *Client) {
	c.mu.Lock()
	es := append([]*endpoint(nil), c.endpoints...)
	c.mu.Unlock()
	for _, e := range es {
		c.wg.Add(1)
		c.poll(e)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStartSkipsBusy(t *testing.T) {
	busy, free := newStub(0, 2), newStub(0, 2)
	busy.set(func(s *stub) { s.status = http.StatusTooManyRequests })
	f, r, ips := runners(t, busy, free)
	rnd := &script{}
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
	rnd.load(index(t, c, ips[0]))
	run, step, err := c.Start(context.Background(), newRun())
	if err != nil || run == nil || step.Type != "done" {
		t.Fatalf("run %v, step %+v, err %v", run, step, err)
	}
	if busy.starts() != 1 || free.starts() != 1 {
		t.Fatalf("starts: busy %d, free %d", busy.starts(), free.starts())
	}
}

func TestStartSkipsUnreachable(t *testing.T) {
	free := newStub(0, 2)
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.2:8080", free)
	r.set("runners", "10.0.0.1", "10.0.0.2") // nothing listens on 10.0.0.1
	rnd := &script{}
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
	rnd.load(index(t, c, "10.0.0.1"))
	before := r.lookups()
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if free.starts() != 1 {
		t.Fatalf("starts %d", free.starts())
	}
	// A refused connection asks for the names again.
	eventually(t, "a lookup after the refused connection", func() bool { return r.lookups() > before })
}

func TestStartAllBusy(t *testing.T) {
	stubs := []*stub{newStub(2, 2), newStub(2, 2), newStub(2, 2)}
	for _, s := range stubs {
		s.set(func(s *stub) { s.status = http.StatusTooManyRequests })
	}
	f, r, _ := runners(t, stubs...)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if !errors.Is(err, ErrUnavailable) || run != nil {
		t.Fatalf("run %v, err %v", run, err)
	}
	for i, s := range stubs {
		if s.starts() != 1 {
			t.Errorf("runner %d tried %d times", i, s.starts())
		}
	}
}

func TestStartNoRunners(t *testing.T) {
	r := newResolver()
	r.fail(errors.New("no such host"))
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: newFleet().client()})
	if _, _, err := c.Start(context.Background(), newRun()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestStartDoesNotRetryAfterStart(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"500": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusInternalServerError)
		},
		"connection lost after the body": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			var first atomic.Int64
			firstStub, second := newStub(0, 2), newStub(0, 2)
			f, r, ips := runners(t, firstStub, second)
			// The start fails as the case says; the DELETE that follows reaches the stub.
			f.serve(t, ips[0]+":8080", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					firstStub.ServeHTTP(w, r)
					return
				}
				first.Add(1)
				h(w, r)
			}))
			rnd := &script{}
			c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
			rnd.load(index(t, c, ips[0]))
			m := newRun()
			_, _, err := c.Start(context.Background(), m)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err %v", err)
			}
			if first.Load() != 1 || second.starts() != 0 {
				t.Fatalf("first %d, second %d", first.Load(), second.starts())
			}
			// The run may have started: it is cancelled on the runner that got it, and only there.
			waitDeleted(t, firstStub, m.RunID)
			if second.count(http.MethodDelete, "") != 0 {
				t.Fatalf("second runner saw %+v", second.requests())
			}
		})
	}
}

func TestStartContextCancelled(t *testing.T) {
	stubs := []*stub{newStub(0, 2), newStub(0, 2)}
	f, r, _ := runners(t, stubs...)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := c.Start(ctx, newRun())
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if stubs[0].starts()+stubs[1].starts() != 0 {
		t.Fatal("a runner was asked")
	}
}

func TestResumeStaysOnRunner(t *testing.T) {
	old, next := newStub(0, 2), newStub(0, 2)
	old.set(func(s *stub) { s.step = callStep })
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.1:8080", old)
	f.serve(t, "10.0.0.2:8080", next)
	r.set("runners", "10.0.0.1")
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Refresh: 10 * time.Millisecond})
	m := newRun()
	run, step, err := c.Start(context.Background(), m)
	if err != nil || step.Type != "call" {
		t.Fatalf("step %+v, err %v", step, err)
	}
	r.set("runners", "10.0.0.2")
	eventually(t, "the new address set", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.endpoints) == 1 && strings.Contains(c.endpoints[0].label, "10.0.0.2")
	})
	old.set(func(s *stub) { s.step = doneStep })
	step, err = run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage(`{"a":1}`)}})
	if err != nil || step.Type != "done" {
		t.Fatalf("step %+v, err %v", step, err)
	}
	if err := run.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if old.count(http.MethodPost, "/v1/runs/"+m.RunID+"/resume") != 1 || old.count(http.MethodDelete, "") != 1 {
		t.Fatalf("old runner saw %+v", old.requests())
	}
	if len(next.requests()) != 0 {
		t.Fatalf("new runner saw %+v", next.requests())
	}
}

func TestResumeOutcomes(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	// A nil value on success is sent as null: the runner needs the field.
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := run.Resume(context.Background(), Resume{Seq: 2, Outcome: Outcome{Message: "not found"}}); err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, q := range s.requests() {
		if strings.HasSuffix(q.path, "/resume") {
			bodies = append(bodies, string(q.body))
		}
	}
	want := []string{`{"seq":1,"outcome":{"ok":true,"value":null}}`, `{"seq":2,"outcome":{"ok":false,"message":"not found"}}`}
	if fmt.Sprint(bodies) != fmt.Sprint(want) {
		t.Fatalf("bodies %q, want %q", bodies, want)
	}
	// An empty failure message is refused before any request: the runner would answer 400.
	before := len(s.requests())
	if _, err := run.Resume(context.Background(), Resume{Seq: 3, Outcome: Outcome{}}); err == nil {
		t.Fatal("an empty failure message was sent")
	}
	if len(s.requests()) != before {
		t.Fatal("a request was made")
	}
}

func TestResumeFailures(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, ips := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	ok := Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage(`1`)}}
	// 409 and 404 are answers the run cannot go on from.
	for _, code := range []int{http.StatusConflict, http.StatusNotFound} {
		f.serve(t, ips[0]+":8080", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(code)
		}))
		if _, err := run.Resume(context.Background(), ok); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%d: err %v", code, err)
		}
	}
	// A value that is not JSON is refused before any request.
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage(`{`)}}); err == nil {
		t.Fatal("a broken value was sent")
	}
	// The runner went away: the run is lost, and the client says so.
	f.route(ips[0]+":8080", "127.0.0.1:1")
	if _, err := run.Resume(context.Background(), ok); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
	if err := run.Cancel(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("cancel err %v", err)
	}
}

// A long failure message is cut to 2000 code points, at a code point boundary.
func TestResumeLongFailureMessage(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("aé€😀", 750) // 3000 code points of 1 to 4 bytes
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{Message: long}}); err != nil {
		t.Fatal(err)
	}
	var sent Resume
	for _, q := range s.requests() {
		if strings.HasSuffix(q.path, "/resume") {
			if err := json.Unmarshal(q.body, &sent); err != nil {
				t.Fatal(err)
			}
		}
	}
	if want := strings.Repeat("aé€😀", 500); sent.Outcome.Message != want {
		t.Fatalf("sent %d code points, valid UTF-8 %v", utf8.RuneCountInString(sent.Outcome.Message), utf8.ValidString(sent.Outcome.Message))
	}
}

// A 5xx is final, and the run, which may have started, is cancelled on the same runner.
func TestStartServerErrorCancels(t *testing.T) {
	first, second := newStub(0, 2), newStub(0, 2)
	first.set(func(s *stub) { s.status = http.StatusBadGateway })
	f, r, ips := runners(t, first, second)
	rnd := &script{}
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
	rnd.load(index(t, c, ips[0]))
	m := newRun()
	if _, _, err := c.Start(context.Background(), m); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
	waitDeleted(t, first, m.RunID)
	if second.starts() != 0 || second.count(http.MethodDelete, "") != 0 {
		t.Fatalf("second runner saw %+v", second.requests())
	}
}

func TestResumeInvalidStep(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	m := newRun()
	run, _, err := c.Start(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	s.set(func(s *stub) { s.step = `{"type":"done"}` })
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true}}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
	waitDeleted(t, s, m.RunID)
}

func waitDeleted(t *testing.T, s *stub, runID string) {
	t.Helper()
	select {
	case id := <-s.deleted:
		if id != runID {
			t.Fatalf("deleted %q, want %q", id, runID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no DELETE")
	}
}

func TestInvalidStep(t *testing.T) {
	answers := map[string]string{
		"call without fields": `{"type":"call"}`,
		"not JSON":            `{"type":`,
		"trailing data":       doneStep + ` {}`,
		"too large":           `{"type":"done","result":"` + strings.Repeat("a", maxStepBytes) + `"}`,
		"long function name":  `{"type":"call","seq":1,"function":"` + strings.Repeat("f", 129) + `","arguments":{},"line":1}`,
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			s := newStub(0, 2)
			s.set(func(s *stub) { s.step = answer })
			f, r, _ := runners(t, s)
			c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
			m := newRun()
			run, _, err := c.Start(context.Background(), m)
			if !errors.Is(err, ErrUnavailable) || run != nil {
				t.Fatalf("run %v, err %v", run, err)
			}
			waitDeleted(t, s, m.RunID)
		})
	}
}

// A called name of 128 bytes, the protocol's longest, is a step like any other.
func TestLongestFunctionName(t *testing.T) {
	name := strings.Repeat("f", 128)
	s := newStub(0, 2)
	s.set(func(s *stub) {
		s.step = `{"type":"call","seq":1,"function":"` + name + `","arguments":{},"line":1}`
	})
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	_, step, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	if step.Function != name {
		t.Fatalf("function %q", step.Function)
	}
}

func TestStepNumbersKept(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) {
		s.step = `{"type":"call","seq":1,"function":"f","arguments":{"id":12345678901234567890},"line":2}`
	})
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	_, step, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	if string(step.Arguments["id"]) != "12345678901234567890" || step.Function != "f" || step.Line != 2 {
		t.Fatalf("step %+v", step)
	}
}

// An IP literal is used as it is, with no lookup and with the default HTTP client.
// A runner behind a path prefix gets the protocol paths under it.
// The request goes to the resolved address, with the configured name as Host and as the TLS
// server name: the certificate is checked against the name, not the address.
func TestTokenSent(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, _ := runners(t, s)
	licence := testLicence
	var mu sync.Mutex
	c := newClient(t, Config{
		URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(),
		Licence: func() string {
			mu.Lock()
			defer mu.Unlock()
			return licence
		},
	})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	// The licence is read per start: a replaced key is sent from the next start on.
	mu.Lock()
	licence = "replaced-key"
	mu.Unlock()
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	var licences []string
	for _, q := range s.requests() {
		if !strings.HasPrefix(q.path, "/v1/") {
			continue
		}
		if got := q.header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("%s %s: Authorization %q", q.method, q.path, got)
		}
		l := q.header.Get("X-MCP-Registry-Licence")
		if q.method == http.MethodPost && q.path == "/v1/runs" {
			licences = append(licences, l)
		} else if l != "" {
			t.Errorf("%s %s carries the licence", q.method, q.path)
		}
	}
	if fmt.Sprint(licences) != fmt.Sprint([]string{testLicence, "replaced-key"}) {
		t.Fatalf("licences %q", licences)
	}
}

func TestLicenceRefused(t *testing.T) {
	refusing, second := newStub(0, 2), newStub(0, 2)
	refusing.set(func(s *stub) { s.status = http.StatusForbidden })
	f, r, ips := runners(t, refusing, second)
	rnd := &script{}
	var logs bytes.Buffer
	var logMu sync.Mutex
	c := newClient(t, Config{
		URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick,
		Logger: slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil)),
	})
	rnd.load(index(t, c, ips[0]))
	m := newRun()
	_, _, err := c.Start(context.Background(), m)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
	if refusing.starts() != 1 || second.starts() != 0 {
		t.Fatalf("refusing %d, second %d", refusing.starts(), second.starts())
	}
	logMu.Lock()
	out := logs.String()
	logMu.Unlock()
	if !strings.Contains(out, "codemode: runner refused the licence") || !strings.Contains(out, "status=403") || !strings.Contains(out, m.RunID) {
		t.Fatalf("log %q", out)
	}
	if strings.Contains(out, testLicence) || strings.Contains(out, testToken) || strings.Contains(out, m.Script) {
		t.Fatalf("the log holds a secret or the code: %q", out)
	}
}

// Statuses the run cannot be started after: the error is logged, no other runner is tried.
func TestStartRefusals(t *testing.T) {
	for _, code := range []int{400, 401, 404, 409, 413} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			first, second := newStub(0, 2), newStub(0, 2)
			first.set(func(s *stub) { s.status = code })
			f, r, ips := runners(t, first, second)
			rnd := &script{}
			c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), Rand: rnd.pick})
			rnd.load(index(t, c, ips[0]))
			if _, _, err := c.Start(context.Background(), newRun()); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err %v", err)
			}
			if second.starts() != 0 {
				t.Fatal("another runner was tried")
			}
		})
	}
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestCancelStatus(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, ips := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	f.serve(t, ips[0]+":8080", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	if err := run.Cancel(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v", err)
	}
}

func TestCloseTwice(t *testing.T) {
	r := newResolver()
	r.set("runners", "10.0.0.1")
	c, err := New(Config{URLs: []string{"http://runners:8080"}, Token: kernel.NewSecret(testToken), Licence: func() string { return "" }, Resolver: r, HTTP: newFleet().client()})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()
}

// resumeBody is the body of the last resume s saw.
func resumeBody(t *testing.T, s *stub) string {
	t.Helper()
	body := ""
	for _, q := range s.requests() {
		if strings.HasSuffix(q.path, "/resume") {
			body = string(q.body)
		}
	}
	if body == "" {
		t.Fatal("no resume")
	}
	return body
}

// A failure carries no value, even one the caller left in the outcome.
func TestResumeFailureSendsNoValue(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{Message: "no", Value: json.RawMessage(`{"a":1}`)}}); err != nil {
		t.Fatal(err)
	}
	if got, want := resumeBody(t, s), `{"seq":1,"outcome":{"ok":false,"message":"no"}}`; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
}

// The value goes as it is: '<', '>' and '&' are not escaped to six bytes each. encoding/json still
// escapes U+2028 and U+2029, three bytes each, to six: an answer of 2 MiB (the gateway's limit of
// one tool answer) of them, the worst case, fits the runner's 7 MiB body limit.
func TestResumeValueNotEscaped(t *testing.T) {
	const runnerResumeLimit = 7 << 20 // RESUME_LIMIT in ee/code-runner/crates/service/src/server.rs
	cases := map[string]struct{ value, sent string }{
		"html": {value: `"` + strings.Repeat("<", 2<<20) + `&>"`, sent: `"` + strings.Repeat("<", 2<<20) + `&>"`},
		"line separators": {
			value: `"` + strings.Repeat("\u2028", (2<<20)/3) + `"`,
			sent:  `"` + strings.Repeat(`\u2028`, (2<<20)/3) + `"`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := newStub(0, 2)
			s.set(func(s *stub) { s.step = callStep })
			f, r, ips := runners(t, s)
			c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
			run, _, err := c.Start(context.Background(), newRun())
			if err != nil {
				t.Fatal(err)
			}
			f.serve(t, ips[0]+":8080", http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				body, _ := io.ReadAll(q.Body)
				if len(body) > runnerResumeLimit {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
				s.ServeHTTP(w, &http.Request{Method: q.Method, URL: q.URL, Header: q.Header, Body: io.NopCloser(bytes.NewReader(body))})
			}))
			s.set(func(s *stub) { s.step = doneStep })
			step, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true, Value: json.RawMessage(tc.value)}})
			if err != nil || step.Type != "done" {
				t.Fatalf("step %+v, err %v", step, err)
			}
			if got, want := resumeBody(t, s), `{"seq":1,"outcome":{"ok":true,"value":`+tc.sent+`}}`; got != want {
				t.Fatalf("body of %d bytes, want %d", len(got), len(want))
			}
		})
	}
}

// A resume the runner refused leaves a run nobody will resume: it is cancelled on its runner.
func TestResumeRefusedCancels(t *testing.T) {
	for _, code := range []int{http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusInternalServerError} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			s := newStub(0, 2)
			s.set(func(s *stub) { s.step = callStep })
			f, r, ips := runners(t, s)
			c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
			m := newRun()
			run, _, err := c.Start(context.Background(), m)
			if err != nil {
				t.Fatal(err)
			}
			f.serve(t, ips[0]+":8080", http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				if strings.HasSuffix(q.URL.Path, "/resume") {
					_, _ = io.ReadAll(q.Body)
					w.WriteHeader(code)
					return
				}
				s.ServeHTTP(w, q)
			}))
			if _, err := run.Resume(context.Background(), Resume{Seq: 1, Outcome: Outcome{OK: true}}); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err %v", err)
			}
			waitDeleted(t, s, m.RunID)
		})
	}
}

// holding answers a start after hold with s's answer; anything else at once.
func holding(s *stub, hold time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPost && q.URL.Path == "/v1/runs" {
			time.Sleep(hold)
		}
		s.ServeHTTP(w, q)
	})
}

// A runner may take its readyMs (10 s) to find a worker before it answers 429. Such a start is not
// one that may have begun, even when the HTTP client's own timeout is shorter: every runner is
// tried and none is sent a DELETE.
func TestStartWaitsForSlowRefusals(t *testing.T) {
	t.Parallel()
	stubs := []*stub{newStub(0, 2), newStub(0, 2), newStub(0, 2)}
	f, r := newFleet(), newResolver()
	ips := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}
	// Scaled down: readyMs 10 s, a 5 s HTTP client and 8 s refusals become a 1 s grace, a 200 ms
	// HTTP client and 600 ms refusals.
	for i, s := range stubs {
		s.set(func(s *stub) { s.status = http.StatusTooManyRequests })
		f.serve(t, ips[i]+":8080", holding(s, 600*time.Millisecond))
	}
	r.set("runners", ips...)
	var logs bytes.Buffer
	var logMu sync.Mutex
	hc := f.client()
	hc.Timeout = 200 * time.Millisecond
	c := newClient(t, Config{
		URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: hc, startGrace: time.Second,
		Logger: slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &logMu}, nil)),
	})
	m := newRun()
	m.Limits.CPUMs = 100
	_, _, err := c.Start(context.Background(), m)
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "no runner took the run") {
		t.Fatalf("err %v", err)
	}
	time.Sleep(100 * time.Millisecond) // a background DELETE would have been sent by now
	for i, s := range stubs {
		if s.starts() != 1 || s.count(http.MethodDelete, "") != 0 {
			t.Errorf("runner %d saw %d starts, %d deletes", i, s.starts(), s.count(http.MethodDelete, ""))
		}
	}
	logMu.Lock()
	defer logMu.Unlock()
	if strings.Contains(logs.String(), "request failed") {
		t.Fatalf("log %q", logs.String())
	}
}

// StartTimeout bounds the whole Start: a start still unanswered then may have begun, so it is
// cancelled on its runner.
func TestStartTimeout(t *testing.T) {
	s := newStub(0, 2)
	f, r := newFleet(), newResolver()
	f.serve(t, "10.0.0.1:8080", holding(s, 2*time.Second))
	r.set("runners", "10.0.0.1")
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client(), StartTimeout: 200 * time.Millisecond})
	m := newRun()
	began := time.Now()
	_, _, err := c.Start(context.Background(), m)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > time.Second {
		t.Fatalf("err %v after %v", err, time.Since(began))
	}
	waitDeleted(t, s, m.RunID)
}

// countConns serves h and counts the connections clients opened to it.
func countConns(t *testing.T, h http.Handler) (url string, opened *atomic.Int64) {
	t.Helper()
	opened = &atomic.Int64{}
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL, opened
}

// A run's requests go over one kept connection: start, resumes and cancel, and the next start.
func TestKeepAlive(t *testing.T) {
	s := newStub(0, 2)
	s.set(func(s *stub) { s.step = callStep })
	url, opened := countConns(t, s)
	c := newClient(t, Config{URLs: []string{url}, HTTP: &http.Client{}})
	primeLoads(c)
	run, _, err := c.Start(context.Background(), newRun())
	if err != nil {
		t.Fatal(err)
	}
	for seq := int64(1); seq <= 3; seq++ {
		if _, err := run.Resume(context.Background(), Resume{Seq: seq, Outcome: Outcome{OK: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := run.Cancel(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Start(context.Background(), newRun()); err != nil {
		t.Fatal(err)
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("%d connections for one run at a time", n)
	}
}

// Under load the connections of many runs at once are kept for the next ones.
func TestKeepAliveUnderLoad(t *testing.T) {
	const parallel = 50
	s := newStub(0, parallel)
	var arrived, timedOut atomic.Int64
	gate := make(chan struct{})
	var round atomic.Pointer[chan struct{}]
	round.Store(&gate)
	url, opened := countConns(t, http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodPost && q.URL.Path == "/v1/runs" {
			// Every start waits for the others, so all of them hold a connection at once.
			g := *round.Load()
			if arrived.Add(1)%parallel == 0 {
				close(g)
			}
			select {
			case <-g:
			case <-time.After(5 * time.Second):
				// The starts did not overlap: the round proves nothing.
				timedOut.Add(1)
			}
		}
		s.ServeHTTP(w, q)
	}))
	c := newClient(t, Config{URLs: []string{url}, HTTP: &http.Client{}})
	primeLoads(c)
	startAll := func() {
		var wg sync.WaitGroup
		for range parallel {
			wg.Go(func() {
				if _, _, err := c.Start(context.Background(), newRun()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	checkRound := func(want int64) {
		t.Helper()
		if n, late := arrived.Load(), timedOut.Load(); n != want || late != 0 {
			t.Fatalf("%d starts arrived of %d, %d of them waited out the round", n, want, late)
		}
	}
	startAll()
	checkRound(parallel)
	first := opened.Load()
	next := make(chan struct{})
	round.Store(&next)
	startAll()
	checkRound(2 * parallel)
	if n := opened.Load(); n != first {
		t.Fatalf("%d connections for the first %d runs, %d more for the next", first, parallel, n-first)
	}
}

// /readyz is asked with neither the token nor the licence: it needs neither.
func TestReadyzCarriesNoSecret(t *testing.T) {
	s := newStub(0, 2)
	f, r, _ := runners(t, s)
	c := newClient(t, Config{URLs: []string{"http://runners:8080"}, Resolver: r, HTTP: f.client()})
	primeLoads(c)
	polled := 0
	for _, q := range s.requests() {
		if q.path != "/readyz" {
			continue
		}
		polled++
		if q.header.Get("Authorization") != "" || q.header.Get("X-MCP-Registry-Licence") != "" {
			t.Fatalf("/readyz carries %v", q.header)
		}
	}
	if polled != 1 {
		t.Fatalf("%d polls", polled)
	}
}
