//go:build integration

package httpx_test

import (
	"context"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// tcpProxy forwards connections to target until cut, which closes the listener and every
// connection: the database is gone for whoever reaches it through the proxy.
type tcpProxy struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func startProxy(t *testing.T, target string) *tcpProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &tcpProxy{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.Dial("tcp", target)
			if err != nil {
				_ = c.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, c, up)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(up, c); _ = up.Close() }()
			go func() { _, _ = io.Copy(c, up); _ = c.Close() }()
		}
	}()
	t.Cleanup(p.cut)
	return p
}

func (p *tcpProxy) cut() {
	_ = p.ln.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// Review point 4 of the 2.3.0 plan: the database is unreachable, so readiness fails (traffic is
// taken away) within its bound, while liveness keeps answering (the process is not restarted).
func TestReadyzFailsWhenTheDatabaseIsDownButLivezDoesNot(t *testing.T) {
	u, err := url.Parse(pgtest.StartURL(t))
	if err != nil {
		t.Fatal(err)
	}
	proxy := startProxy(t, u.Host)
	u.Host = proxy.ln.Addr().String()
	pool, err := pgxpool.New(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	readyz, livez := httpx.Readyz(pool, notDraining), httpx.Livez()

	w := httptest.NewRecorder()
	readyz.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 200 || w.Body.String() != "ok" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("readyz with the database up: %d %q %q", w.Code, w.Body, w.Header().Get("Content-Type"))
	}

	proxy.cut()
	assertFail(t, readyz, 1500*time.Millisecond)
	l := httptest.NewRecorder()
	livez.ServeHTTP(l, httptest.NewRequest("GET", "/livez", nil))
	if l.Code != 200 || l.Body.String() != "ok" {
		t.Fatalf("livez with the database down: %d %q", l.Code, l.Body)
	}
}

// Review point 4: once the shutdown has begun readiness fails although the database answers.
func TestReadyzFailsOnceTheShutdownBegins(t *testing.T) {
	pool := pgtest.Start(t)
	var draining bool
	readyz := httpx.Readyz(pool, func() bool { return draining })
	w := httptest.NewRecorder()
	readyz.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 200 || w.Body.String() != "ok" {
		t.Fatalf("before the shutdown: %d %q", w.Code, w.Body)
	}
	draining = true
	assertFail(t, readyz, 200*time.Millisecond)
}
