package tracing

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// PgxTracer makes the wait for a pooled connection and every query a span of the span around them;
// without one there is none (the outbox poll, the probes, the lease). A span carries no SQL and no
// parameter, and of an error only its code. It is pgx's ConnConfig.Tracer: pgxpool finds its
// AcquireTracer side there. Batches and COPY are not traced: the repository uses neither.
func PgxTracer(t kernel.Tracer) pgx.QueryTracer { return pgxTracer{t} }

type pgxTracer struct{ t kernel.Tracer }

var _ pgxpool.AcquireTracer = pgxTracer{}

// The keys under which the context pgx hands back to the end of a call carries its span.
type (
	querySpanKey   struct{}
	acquireSpanKey struct{}
)

// TraceQueryStart implements pgx.QueryTracer.
func (p pgxTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	_, span := p.t.Start(ctx, statementName(data.SQL), kernel.SpanClient, kernel.AttrString("db.system.name", "postgresql"))
	return context.WithValue(ctx, querySpanKey{}, span)
}

// TraceQueryEnd implements pgx.QueryTracer. pgx calls it when the rows are closed, possibly on
// another goroutine; rows that are never closed leave a span that is never exported.
func (pgxTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	endSpan(ctx, querySpanKey{}, data.Err)
}

// TraceAcquireStart implements pgxpool.AcquireTracer.
func (p pgxTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	_, span := p.t.Start(ctx, "db.acquire", kernel.SpanInternal)
	return context.WithValue(ctx, acquireSpanKey{}, span)
}

// TraceAcquireEnd implements pgxpool.AcquireTracer.
func (pgxTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, data pgxpool.TraceAcquireEndData) {
	endSpan(ctx, acquireSpanKey{}, data.Err)
}

// endSpan ends the span stored under key; error.type is the SQLSTATE of a Postgres error.
func endSpan(ctx context.Context, key any, err error) {
	span, ok := ctx.Value(key).(kernel.Span)
	if !ok {
		return
	}
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			span.Fail(pg.Code)
		} else {
			span.Fail(kernel.ErrorLabel(err))
		}
	}
	span.End()
}

var (
	// qualifiedTable is a table of one of the gateway's schemas.
	qualifiedTable = regexp.MustCompile(`\b(identity|catalog|connections|search|gateway|artifacts|platform|ee_[a-z]+)\.[a-z_]+`)
	firstWord      = regexp.MustCompile(`^\s*([A-Za-z]+)`)
)

// statementName is a span name made of two things that are part of the program, never of the data:
// the statement's first keyword, when it is a known one, and its first schema-qualified table.
// Anything else is "SQL".
func statementName(sql string) string {
	m := firstWord.FindStringSubmatch(sql)
	if m == nil {
		return "SQL"
	}
	word := strings.ToUpper(m[1])
	switch word {
	case "SELECT", "INSERT", "UPDATE", "DELETE", "WITH", "BEGIN", "COMMIT", "ROLLBACK", "SET":
	default:
		return "SQL"
	}
	if table := qualifiedTable.FindString(sql); table != "" {
		return word + " " + table
	}
	return word
}
