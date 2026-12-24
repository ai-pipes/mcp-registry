package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lazyPool is a pool that never connects: the shutdown only closes it.
func lazyPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@127.0.0.1:1/none")
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

// drainedServer serves POST /mcp through the real chain and server; stop is the real shutdown.
func drainedServer(t *testing.T) (addr string, stop func() int) {
	t.Helper()
	var draining drain
	h := handler(testConfig(), discardLogger(), kernel.NoTracer, nil, t.TempDir(), []httpx.Route{{Method: "POST", Path: "/mcp", Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(w, r.Body)
	})}}, nil, &draining, modulePaths{})
	srv := newHTTPServer(h, &draining, discardLogger())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), func() int {
		return shutdown(Options{}, discardLogger(), srv, lazyPool(t), &draining, func() {}, nil, nil, 0)
	}
}

// Behind a Service or a proxy new connections already go to another replica, while the clients of the
// stopping one still hold theirs. A server that closes a kept connection the moment it is idle cuts
// off the request just sent on it, and a client does not repeat a POST by itself.
func TestTheShutdownCutsOffNoActiveKeptConnection(t *testing.T) {
	const rounds, clients = 20, 30
	var failed, sent atomic.Int64
	var wg sync.WaitGroup
	for range rounds {
		wg.Go(func() {
			addr, stop := drainedServer(t)
			other, stopOther := drainedServer(t)
			var target atomic.Value
			target.Store(addr)
			done := make(chan struct{})
			var load sync.WaitGroup
			for range clients {
				client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, target.Load().(string))
				}}}
				load.Go(func() {
					defer client.CloseIdleConnections()
					for {
						select {
						case <-done:
							return
						case <-time.After(2 * time.Millisecond):
						}
						kept := false
						ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{GotConn: func(c httptrace.GotConnInfo) { kept = c.Reused }})
						req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://gateway/mcp", strings.NewReader("{}"))
						req.Header.Set("Authorization", "Bearer sk_x")
						resp, err := client.Do(req)
						if kept {
							sent.Add(1)
						}
						if err != nil {
							// A new connection still on its way to the stopping server is not judged: in a
							// cluster the pause before the signal is there for those.
							if kept {
								failed.Add(1)
							}
							continue
						}
						_, _ = io.Copy(io.Discard, resp.Body)
						_ = resp.Body.Close()
					}
				})
			}
			time.Sleep(100 * time.Millisecond)
			target.Store(other)
			if code := stop(); code != 0 {
				t.Errorf("exit %d", code)
			}
			time.Sleep(50 * time.Millisecond)
			close(done)
			load.Wait()
			stopOther()
		})
	}
	wg.Wait()
	if failed.Load() != 0 {
		t.Fatalf("%d of %d requests on kept connections were cut off in %d shutdowns", failed.Load(), sent.Load(), rounds)
	}
}

// An idle client holds the stop up for retireFor and no longer; without a connection there is no wait.
// While it retires the server answers everyone, and tells them to close.
func TestTheShutdownWaitsForIdleConnectionsOnlyAMoment(t *testing.T) {
	_, stop := drainedServer(t)
	start := time.Now()
	if code := stop(); code != 0 || time.Since(start) > retireFor/2 {
		t.Fatalf("without a connection: exit %d after %s", code, time.Since(start))
	}

	addr, stop := drainedServer(t)
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	exit := make(chan int, 1)
	start = time.Now()
	time.AfterFunc(50*time.Millisecond, func() { exit <- stop() })
	time.Sleep(retireFor / 2)
	resp, err := http.Get("http://" + addr + "/livez")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !resp.Close {
		t.Fatalf("while retiring: %d, closes %v", resp.StatusCode, resp.Close)
	}
	// http.Server gives a connection that never sent anything 5 seconds more.
	if code := <-exit; code != 0 || time.Since(start) < retireFor || time.Since(start) > shutdownLimit {
		t.Fatalf("with an idle connection: exit %d after %s", code, time.Since(start))
	}
}
