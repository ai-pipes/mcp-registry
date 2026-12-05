package httpx_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/jackc/pgx/v5/pgxpool"
)

func notDraining() bool { return false }

// Liveness never asks the database: a nil pool still answers ok.
func TestLivezNeedsNoDatabase(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		w := httptest.NewRecorder()
		httpx.Livez().ServeHTTP(w, httptest.NewRequest(method, "/livez", nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("%s: %d %q", method, w.Code, w.Header().Get("Content-Type"))
		}
		if method == "GET" && w.Body.String() != "ok" {
			t.Fatalf("body %q", w.Body)
		}
	}
}

func TestReadyzNilPoolIs503(t *testing.T) {
	assertFail(t, httpx.Readyz(nil, notDraining), time.Second)
}

func TestReadyzNilDrainingMeansNotDraining(t *testing.T) {
	assertFail(t, httpx.Readyz(nil, nil), time.Second)
}

func TestReadyzClosedPoolIs503(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://u:p@127.0.0.1:1/db")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	assertFail(t, httpx.Readyz(pool, notDraining), time.Second)
}

// A database that never answers: readiness gives up after 1 s (shorter than /healthz's 1.5 s, so
// a probe with a timeout of a few seconds always gets an answer).
func TestReadyzStalledDatabaseIs503Within1s(t *testing.T) {
	addr, stop := stalledListener(t)
	defer stop()
	pool, err := pgxpool.New(context.Background(), "postgres://u:p@"+addr+"/db?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	assertFail(t, httpx.Readyz(pool, notDraining), time.Second+400*time.Millisecond)
}

// Draining is checked first: no database is asked once the shutdown has begun.
func TestReadyzWhileDrainingIs503WithoutTheDatabase(t *testing.T) {
	addr, stop := stalledListener(t)
	defer stop()
	pool, err := pgxpool.New(context.Background(), "postgres://u:p@"+addr+"/db?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	assertFail(t, httpx.Readyz(pool, func() bool { return true }), 200*time.Millisecond)
}
