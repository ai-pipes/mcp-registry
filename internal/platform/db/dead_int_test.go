//go:build integration

package db_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// silencer passes connections to Postgres until silence: from then on those it has get no answer
// and no close, as after the loss of a database server; new ones work, as on its successor.
type silencer struct {
	mu    sync.Mutex
	muted []chan struct{}
}

func (s *silencer) silence() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.muted {
		close(c)
	}
	s.muted = nil
}

func (s *silencer) serve(t *testing.T, target string) (addr string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
			muted := make(chan struct{})
			s.mu.Lock()
			s.muted = append(s.muted, muted)
			s.mu.Unlock()
			go func() { _, _ = io.Copy(server, client) }()
			go func() {
				buf := make([]byte, 32<<10)
				for {
					n, err := server.Read(buf)
					select {
					case <-muted:
						return // neither the answer nor a close
					default:
					}
					if err != nil {
						_ = client.Close()
						return
					}
					if _, err := client.Write(buf[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

// A caller without a deadline gets past the pool's connections to a database server that is gone.
func TestThePoolLeavesConnectionsThatNoLongerAnswer(t *testing.T) {
	u, err := url.Parse(pgtest.StartURL(t))
	if err != nil {
		t.Fatal(err)
	}
	var s silencer
	u.Host = s.serve(t, u.Host)
	pool, err := db.Open(context.Background(), u.String(), nil, db.Options{MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	a, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	a.Release()
	b.Release()

	s.silence()
	time.Sleep(1100 * time.Millisecond) // the pool checks a connection that was idle for a second
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		_, err := pool.Exec(context.Background(), `select 1`)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("answered after %v", time.Since(start).Round(time.Millisecond))
		pool.Close()
	// Both connections fail their check (3 s each); the driver then holds a slot for up to 15 s more.
	case <-time.After(30 * time.Second):
		t.Fatal("still waiting for a server that is gone")
	}
}
