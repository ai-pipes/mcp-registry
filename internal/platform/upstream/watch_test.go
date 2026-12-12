package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// watchUpstream is a hand-written upstream that keeps a change stream open: a subscriptions/listen
// stream (modern) or the session's GET stream (legacy). What the test writes to events goes out on
// the open stream as it is; closing events ends the stream.
type watchUpstream struct {
	srv    *httptest.Server
	modern bool
	events chan string

	// subscriptions/listen
	ackFilter    string // the acknowledged filter ("" = {"toolsListChanged":true})
	listenStatus int    // answer listen with this status and listenBody instead of a stream
	listenBody   string
	listenCT     string
	hangListen   bool // never answer listen
	// GET
	getStatus int // answer GET with this status instead of a stream
	getCT     string

	mu       sync.Mutex
	reqs     []seen
	deletes  atomic.Int64
	listened atomic.Int64
}

func newWatchUpstream(t *testing.T, modern bool) *watchUpstream {
	t.Helper()
	u := &watchUpstream{modern: modern, events: make(chan string, 1000)}
	u.srv = httptest.NewServer(u)
	t.Cleanup(u.srv.Close)
	return u
}

func (u *watchUpstream) url() string { return u.srv.URL + "/mcp" }

func (u *watchUpstream) target(over ...func(*kernel.UpstreamTarget)) kernel.UpstreamTarget {
	t := kernel.UpstreamTarget{
		URL:              u.url(),
		Headers:          hdr(map[string]string{"Authorization": "Bearer tok-1"}),
		Timeout:          5 * time.Second,
		MaxResponseBytes: 4 << 10,
	}
	for _, o := range over {
		o(&t)
	}
	return t
}

func (u *watchUpstream) requests() []seen {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]seen(nil), u.reqs...)
}

func (u *watchUpstream) methods() []string {
	var out []string
	for _, r := range u.requests() {
		out = append(out, strings.TrimSpace(r.HTTP+" "+r.RPC))
	}
	return out
}

func (u *watchUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var in struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	_ = json.Unmarshal(body, &in)
	u.mu.Lock()
	u.reqs = append(u.reqs, seen{HTTP: r.Method, RPC: in.Method, Header: r.Header.Clone(), Body: body})
	u.mu.Unlock()
	rpc := func(status int, payload string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, in.ID, payload)
	}
	switch {
	case r.Method == http.MethodDelete:
		u.deletes.Add(1)
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet:
		if u.getStatus != 0 {
			w.Header().Set("Content-Type", u.getCT)
			w.WriteHeader(u.getStatus)
			_, _ = io.WriteString(w, "<html>no</html>")
			return
		}
		ct := u.getCT
		if ct == "" {
			ct = "text/event-stream"
		}
		u.stream(w, r, ct, "")
	case in.Method == "server/discover":
		if !u.modern {
			rpc(http.StatusOK, `"error":{"code":-32601,"message":"Method not found"}`)
			return
		}
		rpc(http.StatusOK, `"result":{"supportedVersions":["2026-07-28"],"capabilities":{"tools":{"listChanged":true}},"serverInfo":{"name":"w","version":"1"},"resultType":"complete"}`)
	case in.Method == "initialize":
		if u.modern {
			rpc(http.StatusBadRequest, `"error":{"code":-32022,"message":"x","data":{"supported":["2026-07-28"]}}`)
			return
		}
		w.Header().Set("Mcp-Session-Id", "sess-1")
		rpc(http.StatusOK, `"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{"listChanged":true}},"serverInfo":{"name":"w","version":"1"}}`)
	case in.Method == "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case in.Method == "subscriptions/listen":
		u.listened.Add(1)
		if u.hangListen {
			<-r.Context().Done()
			return
		}
		if u.listenStatus != 0 {
			ct := u.listenCT
			if ct == "" {
				ct = "application/json"
			}
			w.Header().Set("Content-Type", ct)
			w.WriteHeader(u.listenStatus)
			_, _ = io.WriteString(w, u.listenBody)
			return
		}
		filter := u.ackFilter
		if filter == "" {
			filter = `{"toolsListChanged":true}`
		}
		ack := `{"jsonrpc":"2.0","method":"notifications/subscriptions/acknowledged","params":{"notifications":` + filter + `,"_meta":{"io.modelcontextprotocol/subscriptionId":` + string(in.ID) + `}}}`
		u.stream(w, r, "text/event-stream", "data: "+ack+"\n\n")
	default:
		rpc(http.StatusOK, `"result":{}`)
	}
}

func (u *watchUpstream) stream(w http.ResponseWriter, r *http.Request, ct, first string) {
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, first)
	w.(http.Flusher).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case e, ok := <-u.events:
			if !ok {
				return
			}
			_, _ = io.WriteString(w, e)
			w.(http.Flusher).Flush()
		}
	}
}

const listChangedEvent = "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"

// watch runs WatchTools in the background and counts its handlers' calls.
type watchRun struct {
	established, changed atomic.Int64
	done                 chan error
}

func startWatch(ctx context.Context, c *Client, tg kernel.UpstreamTarget) *watchRun {
	w := &watchRun{done: make(chan error, 1)}
	go func() {
		w.done <- c.WatchTools(ctx, tg, kernel.UpstreamWatchHandlers{
			Established: func() { w.established.Add(1) },
			Changed:     func() { w.changed.Add(1) },
		})
	}()
	return w
}

func (w *watchRun) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-w.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("WatchTools did not return")
		return nil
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

func TestWatchModernCallsChanged(t *testing.T) {
	u := newWatchUpstream(t, true)
	w := startWatch(context.Background(), newClient(), u.target())
	eventually(t, "established", func() bool { return w.established.Load() == 1 })
	u.events <- listChangedEvent
	u.events <- ": keep-alive\n\n"
	u.events <- "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n"
	u.events <- listChangedEvent
	eventually(t, "two changes", func() bool { return w.changed.Load() == 2 })
	close(u.events)
	if err := w.wait(t); err != nil {
		t.Fatalf("an ended stream: %v", err)
	}
	if got := fmt.Sprint(u.methods()); got != "[POST server/discover POST subscriptions/listen]" {
		t.Fatalf("sent %s", got)
	}
	listen := u.requests()[1]
	checkModernRequest(t, listen)
	if p := paramsOf(t, listen); !sameJSON(t, p["notifications"], `{"toolsListChanged":true}`) {
		t.Fatalf("params %v", p)
	}
	if listen.Header.Get("Accept") != "application/json, text/event-stream" {
		t.Fatalf("Accept %q", listen.Header.Get("Accept"))
	}
}

// A stored modern version or the URL's cached era is spoken without a probe.
func TestWatchUsesTheKnownEra(t *testing.T) {
	u := newWatchUpstream(t, true)
	close(u.events)
	c := newClient()
	if err := c.WatchTools(context.Background(), u.target(func(tg *kernel.UpstreamTarget) { tg.Protocol = "2026-07-28" }), kernel.UpstreamWatchHandlers{}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(u.methods()); got != "[POST subscriptions/listen]" {
		t.Fatalf("stored: sent %s", got)
	}
	u2 := newWatchUpstream(t, true)
	close(u2.events)
	c2 := newClient()
	if err := c2.WatchTools(context.Background(), u2.target(), kernel.UpstreamWatchHandlers{}); err != nil {
		t.Fatal(err)
	}
	if err := c2.WatchTools(context.Background(), u2.target(), kernel.UpstreamWatchHandlers{}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(u2.methods()); got != "[POST server/discover POST subscriptions/listen POST subscriptions/listen]" {
		t.Fatalf("cached: sent %s", got)
	}
}

func TestWatchModernNoStream(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*watchUpstream)
	}{
		{"acknowledged without toolsListChanged", func(u *watchUpstream) { u.ackFilter = `{}` }},
		{"method not found (JSON, 404)", func(u *watchUpstream) {
			u.listenStatus, u.listenBody = 404, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`
		}},
		{"method not found (JSON, 200)", func(u *watchUpstream) {
			u.listenStatus, u.listenBody = 200, `{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`
		}},
		{"a JSON result", func(u *watchUpstream) {
			u.listenStatus, u.listenBody = 200, `{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete"}}`
		}},
		{"an error event first", func(u *watchUpstream) {
			u.listenStatus, u.listenCT = 200, "text/event-stream"
			u.listenBody = "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":-32601,\"message\":\"no\"}}\n\n"
		}},
		{"HTML", func(u *watchUpstream) { u.listenStatus, u.listenCT, u.listenBody = 404, "text/html", "<html></html>" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newWatchUpstream(t, true)
			c.set(u)
			w := startWatch(context.Background(), newClient(), u.target(func(tg *kernel.UpstreamTarget) { tg.Protocol = "2026-07-28" }))
			if err := w.wait(t); !errors.Is(err, kernel.ErrNoUpstreamStream) {
				t.Fatalf("err %v", err)
			}
			if w.established.Load() != 0 {
				t.Fatal("established")
			}
		})
	}
}

// A response to the listen request on the stream is the graceful closure: the watch ends at once.
func TestWatchModernGracefulClosure(t *testing.T) {
	u := newWatchUpstream(t, true)
	w := startWatch(context.Background(), newClient(), u.target())
	eventually(t, "established", func() bool { return w.established.Load() == 1 })
	u.events <- "data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"resultType\":\"complete\"}}\n\n"
	if err := w.wait(t); err != nil {
		t.Fatalf("graceful closure: %v", err)
	}
}

func TestWatchLegacyGETStream(t *testing.T) {
	u := newWatchUpstream(t, false)
	w := startWatch(context.Background(), newClient(), u.target())
	eventually(t, "established", func() bool { return w.established.Load() == 1 })
	u.events <- listChangedEvent
	u.events <- "data: {\"jsonrpc\":\"2.0\",\"id\":5,\"method\":\"ping\"}\n\n"
	u.events <- listChangedEvent
	eventually(t, "two changes", func() bool { return w.changed.Load() == 2 })
	close(u.events)
	if err := w.wait(t); err != nil {
		t.Fatalf("an ended stream: %v", err)
	}
	got := u.methods()
	if fmt.Sprint(got[:4]) != "[POST server/discover POST initialize POST notifications/initialized GET]" {
		t.Fatalf("sent %v", got)
	}
	var get seen
	for _, r := range u.requests() {
		if r.HTTP == http.MethodGet {
			get = r
		}
	}
	if get.Header.Get("Mcp-Session-Id") != "sess-1" || get.Header.Get("Mcp-Protocol-Version") != "2025-11-25" ||
		get.Header.Get("Accept") != "text/event-stream" || get.Header.Get("Authorization") != "Bearer tok-1" {
		t.Fatalf("GET headers %v", get.Header)
	}
	eventually(t, "the session ended", func() bool { return u.deletes.Load() == 1 })
}

func TestWatchLegacyNoStream(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		ct     string
	}{{"405", 405, ""}, {"404", 404, "text/plain"}, {"an HTML 200", 200, "text/html"}, {"a JSON 200", 200, "application/json"}} {
		t.Run(c.name, func(t *testing.T) {
			u := newWatchUpstream(t, false)
			u.getStatus, u.getCT = c.status, c.ct
			if c.status == 200 {
				u.getStatus = 0 // a stream of the wrong type
			}
			w := startWatch(context.Background(), newClient(), u.target())
			if err := w.wait(t); !errors.Is(err, kernel.ErrNoUpstreamStream) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestWatchFailures(t *testing.T) {
	modern := func(tg *kernel.UpstreamTarget) { tg.Protocol = "2026-07-28" }
	for _, c := range []struct {
		name string
		set  func(*watchUpstream)
		kind kernel.UpstreamErrorKind
	}{
		{"401", func(u *watchUpstream) { u.listenStatus, u.listenBody = 401, "" }, kernel.UpstreamUnauthorized},
		{"500", func(u *watchUpstream) { u.listenStatus, u.listenBody = 500, "{}" }, kernel.UpstreamTransport},
		{"429", func(u *watchUpstream) { u.listenStatus, u.listenBody = 429, "{}" }, kernel.UpstreamTransport},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newWatchUpstream(t, true)
			c.set(u)
			_ = wantKind(t, startWatch(context.Background(), newClient(), u.target(modern)).wait(t), c.kind)
		})
	}
	t.Run("legacy GET 401", func(t *testing.T) {
		u := newWatchUpstream(t, false)
		u.getStatus = 401
		_ = wantKind(t, startWatch(context.Background(), newClient(), u.target()).wait(t), kernel.UpstreamUnauthorized)
	})
	t.Run("an event over 64 KiB", func(t *testing.T) {
		u := newWatchUpstream(t, true)
		w := startWatch(context.Background(), newClient(), u.target(modern))
		eventually(t, "established", func() bool { return w.established.Load() == 1 })
		u.events <- "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"x\":\"" + strings.Repeat("a", watchEventMax) + "\"}}\n\n"
		_ = wantKind(t, w.wait(t), kernel.UpstreamTooLarge)
	})
	t.Run("the setup deadline", func(t *testing.T) {
		u := newWatchUpstream(t, true)
		u.hangListen = true
		start := time.Now()
		_ = wantKind(t, startWatch(context.Background(), newClient(), u.target(modern, func(tg *kernel.UpstreamTarget) { tg.Timeout = 300 * time.Millisecond })).wait(t), kernel.UpstreamTimeout)
		if time.Since(start) > 3*time.Second {
			t.Fatal("not bounded by the target's timeout")
		}
	})
}

// An open stream has no deadline and no total budget: keep-alives and ignored events far past
// MaxResponseBytes and the setup timeout change nothing.
func TestWatchIgnoresNoiseWithoutLimit(t *testing.T) {
	u := newWatchUpstream(t, true)
	tg := u.target(func(tg *kernel.UpstreamTarget) { tg.Timeout, tg.MaxResponseBytes = 200*time.Millisecond, 1<<10 })
	w := startWatch(context.Background(), newClient(), tg)
	eventually(t, "established", func() bool { return w.established.Load() == 1 })
	for i := 0; i < 500; i++ {
		u.events <- ": keep-alive\n\n"
		u.events <- "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"level\":\"info\"}}\n\n"
	}
	time.Sleep(400 * time.Millisecond) // past the setup timeout
	u.events <- listChangedEvent
	eventually(t, "the change", func() bool { return w.changed.Load() == 1 })
	close(u.events)
	if err := w.wait(t); err != nil {
		t.Fatalf("err %v", err)
	}
}

func TestWatchCancelledByCaller(t *testing.T) {
	for _, modern := range []bool{true, false} {
		u := newWatchUpstream(t, modern)
		ctx, cancel := context.WithCancel(context.Background())
		w := startWatch(ctx, newClient(), u.target())
		eventually(t, "established", func() bool { return w.established.Load() == 1 })
		cancel()
		if err := w.wait(t); !errors.Is(err, context.Canceled) {
			t.Fatalf("modern %v: %v", modern, err)
		}
	}
}

// The stream carries the target's headers and never a trace context.
func TestWatchSendsTargetHeadersAndNoTrace(t *testing.T) {
	u := newWatchUpstream(t, true)
	close(u.events)
	if err := newClient().WatchTools(traced("a=1"), u.target(), kernel.UpstreamWatchHandlers{}); err != nil {
		t.Fatal(err)
	}
	for _, r := range u.requests() {
		if r.Header.Get("Authorization") != "Bearer tok-1" || r.Header.Get("traceparent") != "" || strings.Contains(string(r.Body), "traceparent") {
			t.Fatalf("%s: %v %s", r.RPC, r.Header, r.Body)
		}
	}
}

func TestWatchRefusesABadURL(t *testing.T) {
	err := newClient().WatchTools(context.Background(), kernel.UpstreamTarget{URL: "ftp://x", Timeout: time.Second}, kernel.UpstreamWatchHandlers{})
	_ = wantKind(t, err, kernel.UpstreamTransport)
}
