//go:build integration

package app

// tracing.PgxTracer against a real pool. It lives in the composition: internal/platform/tracing
// may import neither db nor pgtest.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/db"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
	"github.com/ai-pipes/mcp-registry/internal/platform/tracing"
)

const (
	pgxMarker    = "marker-parameter-value"
	pgxSQLMarker = "marker_sql_text"
)

func tracedPool(t *testing.T, r *tracetest.Recorder) *pgxpool.Pool {
	t.Helper()
	pool, err := db.Open(context.Background(), pgtest.StartURL(t), nil, db.Options{MaxConns: 2, Tracer: tracing.PgxTracer(r)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// spansNamed returns the spans of one name.
func spansNamed(spans []tracetest.Span, name string) []tracetest.Span {
	var out []tracetest.Span
	for _, s := range spans {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

// noContent fails when a span carries the parameter or the statement's text.
func noContent(t *testing.T, spans []tracetest.Span) {
	t.Helper()
	for _, s := range spans {
		for _, text := range []string{s.Name, s.ErrorType, fmt.Sprint(s.Attrs)} {
			if strings.Contains(text, pgxMarker) || strings.Contains(text, pgxSQLMarker) {
				t.Errorf("span %s carries statement content: %q", s.Name, text)
			}
		}
	}
}

func TestQueriesAreSpansOnlyUnderASpan(t *testing.T) {
	r := tracetest.New()
	pool := tracedPool(t, r)
	const query = "select $1::text as " + pgxSQLMarker

	var got string
	if err := pool.QueryRow(context.Background(), query, pgxMarker).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if spans := r.Spans(); len(spans) != 0 {
		t.Fatalf("spans without a span around them: %+v", spans)
	}

	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	if err := pool.QueryRow(ctx, query, pgxMarker).Scan(&got); err != nil {
		t.Fatal(err)
	}
	root.End()

	spans := r.Spans()
	if len(spans) != 3 {
		t.Fatalf("spans %+v", spans)
	}
	acquire, statement := spansNamed(spans, "db.acquire"), spansNamed(spans, "SELECT")
	if len(acquire) != 1 || len(statement) != 1 {
		t.Fatalf("spans %+v", spans)
	}
	rootID := root.Context().SpanID()
	if a := acquire[0]; a.ParentID != rootID || a.Kind != kernel.SpanInternal || a.ErrorType != "" {
		t.Errorf("acquire %+v", a)
	}
	if s := statement[0]; s.ParentID != rootID || s.Kind != kernel.SpanClient || s.ErrorType != "" ||
		s.Attrs["db.system.name"] != "postgresql" || len(s.Attrs) != 1 {
		t.Errorf("statement %+v", s)
	}
	noContent(t, spans)
}

func TestAFailedQuerySpanHasTheSQLState(t *testing.T) {
	r := tracetest.New()
	pool := tracedPool(t, r)
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})

	// The message of this error quotes the parameter.
	var n int
	if err := pool.QueryRow(ctx, "select $1::text::int as "+pgxSQLMarker, pgxMarker).Scan(&n); err == nil {
		t.Fatal("no error")
	}
	if _, err := pool.Exec(ctx, "insert into nowhere."+pgxSQLMarker+" values ($1)", pgxMarker); err == nil {
		t.Fatal("no error")
	}
	root.End()

	spans := r.Spans()
	if s := spansNamed(spans, "SELECT"); len(s) != 1 || s[0].ErrorType != "22P02" {
		t.Errorf("select %+v", s)
	}
	if s := spansNamed(spans, "INSERT"); len(s) != 1 || s[0].ErrorType != "42P01" {
		t.Errorf("insert %+v", s)
	}
	noContent(t, spans)
}

func TestACancelledAcquireIsAFailedSpan(t *testing.T) {
	r := tracetest.New()
	pool := tracedPool(t, r)
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	_, err := pool.Exec(ctx, "select 1")
	if err == nil {
		t.Fatal("no error")
	}
	root.End()

	spans := r.Spans()
	if a := spansNamed(spans, "db.acquire"); len(a) != 1 || a[0].ErrorType != kernel.ErrorLabel(err) {
		t.Errorf("acquire %+v, want %q", a, kernel.ErrorLabel(err))
	}
}

// A transaction's statements are spans of the span around the caller, not of each other.
func TestATransactionIsSpansPerStatement(t *testing.T) {
	r := tracetest.New()
	pool := tracedPool(t, r)
	ctx, root := r.StartRoot(context.Background(), "root", kernel.SpanServer, kernel.TraceContext{})
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, "select generate_series(1, 3)")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	root.End()

	spans := r.Spans()
	for _, name := range []string{"BEGIN", "SELECT", "COMMIT"} {
		if s := spansNamed(spans, name); len(s) != 1 || s[0].ParentID != root.Context().SpanID() {
			t.Errorf("%s: %+v", name, s)
		}
	}
}
