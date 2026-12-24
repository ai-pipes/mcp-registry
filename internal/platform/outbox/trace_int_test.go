//go:build integration

package outbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/jackc/pgx/v5/pgxpool"
)

const agentParent = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func appendIn(ctx context.Context, t *testing.T, pool *pgxpool.Pool, events ...kernel.Event) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := Append(ctx, tx, events); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func storedPayload(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(context.Background(), `select payload::text from platform.outbox order by id desc limit 1`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// changeIn is a span as a request that changes something has it, ended, with what follows it.
func changeIn(r *tracetest.Recorder) (context.Context, kernel.TraceContext) {
	remote, _ := kernel.ParseTraceContext(agentParent, "vendor=1")
	ctx, span := r.StartRoot(context.Background(), "change", kernel.SpanServer, remote)
	span.End()
	return ctx, span.Context()
}

func deliveries(r *tracetest.Recorder) []tracetest.Span {
	var out []tracetest.Span
	for _, s := range r.Spans() {
		if strings.HasPrefix(s.Name, "outbox.") {
			out = append(out, s)
		}
	}
	return out
}

func tracedLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(logging.WithTrace(logging.New("info", buf).Handler()))
}

// A delivery belongs to the trace of the change, whether or not its handler fails, and every
// attempt is a span of its own. Neither Key nor the handler sees the reserved key.
func TestADeliveryContinuesTheTraceOfTheChange(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	ctx, change := changeIn(r)
	payload := map[string]any{"n": 1.0}
	appendIn(ctx, t, pool, kernel.Event{Type: "t", Payload: payload}, kernel.Event{Type: "t"})
	if !maps.Equal(payload, map[string]any{"n": 1.0}) {
		t.Fatalf("Append changed the event: %v", payload)
	}
	if _, err := pool.Exec(ctx, `delete from platform.outbox where payload->>'n' is null`); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := pool.QueryRow(ctx, `select id from platform.outbox`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	var seen []string
	var inside []kernel.TraceContext
	fail := true
	stop := startWorker(WorkerOptions{
		Pool: pool, Interval: time.Hour, Logger: tracedLogger(&buf), Tracer: r,
		Key: func(_ string, p map[string]any) string { seen = append(seen, fmt.Sprint(p)); return "" },
		Handlers: map[string]Handler{"t": func(ctx context.Context, p map[string]any) error {
			seen = append(seen, fmt.Sprint(p))
			tc, _ := kernel.ActiveSpanOf(ctx)
			inside = append(inside, tc)
			if fail {
				fail = false
				return errors.New("private-text")
			}
			return nil
		}},
	}, timers.clock())
	next := timers.passDone(t)
	if _, err := pool.Exec(ctx, `update platform.outbox set next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	next <- time.Time{}
	timers.passDone(t)
	stopWorker(t, stop)

	if len(seen) != 4 || strings.Join(seen, "") != strings.Repeat("map[n:1]", 4) {
		t.Errorf("Key and the handler saw %q", seen)
	}
	got := deliveries(r)
	if len(got) != 2 {
		t.Fatalf("spans %+v", got)
	}
	for i, errorType := range []string{"errors.errorString", ""} {
		s := got[i]
		want := map[string]any{"mcp_registry.event.type": "t", "mcp_registry.outbox.id": id, "mcp_registry.attempt": int64(i + 1)}
		if s.Name != "outbox.deliver t" || s.Kind != kernel.SpanConsumer || s.TraceID != change.TraceID() || s.ParentID != change.SpanID() ||
			s.ErrorType != errorType || !maps.Equal(s.Attrs, want) {
			t.Errorf("attempt %d: %+v", i+1, s)
		}
		if inside[i].SpanID() != s.SpanID || inside[i].Tracestate != "vendor=1" {
			t.Errorf("attempt %d ran in %+v", i+1, inside[i])
		}
	}
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("records %s: %v", buf.String(), err)
	}
	if rec["msg"] != "outbox: handler failed, will retry" || rec["traceId"] != got[0].TraceID || rec["spanId"] != got[0].SpanID {
		t.Errorf("record %v", rec)
	}
	if strings.Contains(buf.String(), traceKey) {
		t.Errorf("the reserved key is logged: %s", buf.String())
	}
}

// What a handler emits goes on in the same trace.
func TestEventsOfAHandlerStayInTheTrace(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	ctx, change := changeIn(r)
	appendIn(ctx, t, pool, ev("first", 1))
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Hour, Tracer: r, Handlers: map[string]Handler{
		"first":  func(ctx context.Context, _ map[string]any) error { appendIn(ctx, t, pool, ev("second", 1)); return nil },
		"second": func(context.Context, map[string]any) error { return nil },
	}}, timers.clock())
	timers.passDone(t) <- time.Time{}
	timers.passDone(t)
	stopWorker(t, stop)
	got := deliveries(r)
	if len(got) != 2 || got[1].Name != "outbox.deliver second" || got[1].ParentID != got[0].SpanID || got[1].TraceID != change.TraceID() {
		t.Fatalf("spans %+v", got)
	}
}

// The row stays as it was before there was tracing, whatever trace context the agent sent; the
// reserved key is never an event's own.
func TestAppendStoresATraceOnlyInASpan(t *testing.T) {
	pool := fresh(t)
	agent, _ := kernel.ParseTraceContext(agentParent, "vendor=1")
	for name, ctx := range map[string]context.Context{
		"tracing off": context.Background(),
		"an agent's":  kernel.WithTraceContext(context.Background(), agent),
	} {
		appendIn(ctx, t, pool, kernel.Event{Type: "t", Payload: map[string]any{"b": 1, "a": "x"}})
		if got := storedPayload(t, pool); got != `{"a": "x", "b": 1}` {
			t.Errorf("%s: stored %s", name, got)
		}
		appendIn(ctx, t, pool, kernel.Event{Type: "t"})
		if got := storedPayload(t, pool); got != `{}` {
			t.Errorf("%s: stored %s", name, got)
		}
		own := map[string]any{"a": "x", traceKey: map[string]any{"traceparent": agentParent}}
		appendIn(ctx, t, pool, kernel.Event{Type: "t", Payload: own})
		if got := storedPayload(t, pool); got != `{"a": "x"}` {
			t.Errorf("%s: stored %s", name, got)
		}
		if len(own) != 2 {
			t.Errorf("%s: Append changed the event: %v", name, own)
		}
	}

	r := tracetest.New()
	ctx, change := changeIn(r)
	own := map[string]any{traceKey: "mine"}
	appendIn(ctx, t, pool, kernel.Event{Type: "t", Payload: own})
	var got map[string]map[string]string
	if err := json.Unmarshal([]byte(storedPayload(t, pool)), &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"traceparent": change.Traceparent, "tracestate": "vendor=1"}; !maps.Equal(got[traceKey], want) {
		t.Errorf("stored %v, want %v", got, want)
	}
	plain, span := r.StartRoot(context.Background(), "plain", kernel.SpanInternal, kernel.TraceContext{})
	span.End()
	appendIn(plain, t, pool, ev("t", 1))
	if s := storedPayload(t, pool); strings.Contains(s, "tracestate") || !strings.Contains(s, span.Context().Traceparent) {
		t.Errorf("stored %s", s)
	}
}

// A row without a usable trace context is delivered in a trace of its own, and the reserved key is
// removed all the same, also by a process that does not trace.
func TestAnUnusableTraceIsDroppedSilently(t *testing.T) {
	pool := fresh(t)
	for name, tracer := range map[string]*tracetest.Recorder{"on": tracetest.New(), "off": nil} {
		t.Run(name, func(t *testing.T) {
			stored := []string{
				`{"n":1}`, `{"n":1,"_trace":null}`, `{"n":1,"_trace":"x"}`, `{"n":1,"_trace":{"traceparent":7}}`,
				`{"n":1,"_trace":{"traceparent":"00-0-0-01","tracestate":"a=1"}}`, `{"n":1,"_trace":[]}`,
			}
			for _, p := range stored {
				if _, err := pool.Exec(context.Background(), `insert into platform.outbox (type, payload) values ('t', $1::text::jsonb)`, p); err != nil {
					t.Fatal(err)
				}
			}
			var buf bytes.Buffer
			var seen []string
			timers := newFakeTimers()
			o := WorkerOptions{Pool: pool, Interval: time.Hour, Logger: tracedLogger(&buf), Handlers: map[string]Handler{
				"t": func(_ context.Context, p map[string]any) error { seen = append(seen, fmt.Sprint(p)); return nil },
			}}
			if tracer != nil {
				o.Tracer = tracer
			}
			stop := startWorker(o, timers.clock())
			timers.passDone(t)
			stopWorker(t, stop)
			if strings.Join(seen, "") != strings.Repeat("map[n:1]", len(stored)) || buf.Len() != 0 {
				t.Errorf("handled %q, log %s", seen, buf.String())
			}
			if tracer == nil {
				return
			}
			traces := map[string]bool{}
			for _, s := range tracer.Spans() {
				if s.ParentID != "" || s.ErrorType != "" {
					t.Errorf("span %+v", s)
				}
				traces[s.TraceID] = true
			}
			if len(traces) != len(stored) {
				t.Errorf("%d traces of %d events", len(traces), len(stored))
			}
		})
	}
}

// The type of an event nobody handles is not named: only the handler table's types are known.
func TestAnUnhandledTypeIsOther(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	appendEvents(t, pool, ev("stale-type", 1))
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Hour, Logger: tracedLogger(&bytes.Buffer{}), Tracer: r}, timers.clock())
	timers.passDone(t)
	stopWorker(t, stop)
	got := r.Spans()
	if len(got) != 1 || got[0].Name != "outbox.deliver _OTHER" || got[0].Attrs["mcp_registry.event.type"] != "_OTHER" || got[0].ErrorType != "" {
		t.Fatalf("spans %+v", got)
	}
}

func TestAPanickingHandlerFailsItsSpan(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	appendEvents(t, pool, ev("p", 1))
	var buf bytes.Buffer
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Hour, Logger: tracedLogger(&buf), Tracer: r, Handlers: map[string]Handler{
		"p": func(context.Context, map[string]any) error { panicHere(); return nil },
	}}, timers.clock())
	timers.passDone(t)
	stopWorker(t, stop)
	got := r.Spans()
	if len(got) != 1 || got[0].ErrorType != "panic" {
		t.Fatalf("spans %+v", got)
	}
	if n := strings.Count(buf.String(), `"spanId":"`+got[0].SpanID+`"`); n != 2 { // the panic and the retry
		t.Errorf("%d records name the span: %s", n, buf.String())
	}
}

// A delivery whose outcome could not be written failed: the event comes again.
func TestAnUnrecordedDeliveryFailsItsSpan(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	appendEvents(t, pool, ev("t", 1))
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Hour, Logger: tracedLogger(&bytes.Buffer{}), Tracer: r, Handlers: map[string]Handler{
		"t": func(ctx context.Context, _ map[string]any) error {
			_, err := pool.Exec(ctx, `alter table platform.outbox rename column processed_at to gone`)
			return err
		},
	}}, timers.clock())
	timers.passDone(t)
	stopWorker(t, stop)
	if got := r.Spans(); len(got) != 1 || got[0].ErrorType != "pgconn.PgError: 42703" {
		t.Fatalf("spans %+v", got)
	}
}

func TestAReleasedDeliveryDidNotFail(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	appendEvents(t, pool, ev("t", 1), ev("t", 2))
	started := make(chan struct{})
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Hour, Logger: tracedLogger(&bytes.Buffer{}), Tracer: r, Handlers: map[string]Handler{
		"t": func(ctx context.Context, _ map[string]any) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	}}, timers.clock())
	recv(t, started, "handler start")
	stopWorker(t, stop)
	if got := r.Spans(); len(got) != 1 || got[0].ErrorType != "" { // the second row was never delivered
		t.Fatalf("spans %+v", got)
	}
}

func TestSweepsAreTracesAndIdlePassesAreNot(t *testing.T) {
	pool, r, timers := fresh(t), tracetest.New(), newFakeTimers()
	var buf bytes.Buffer
	results := []func() error{
		func() error { return nil },
		func() error { return errors.New("private-text") },
		func() error { panic("private-text") },
		func() error { return fmt.Errorf("cut: %w", context.Canceled) },
	}
	var inside []kernel.TraceContext
	stop := startWorker(WorkerOptions{Pool: pool, Interval: time.Second, Logger: tracedLogger(&buf), Tracer: r, Sweep: &Sweep{
		Every: time.Minute, Run: func(ctx context.Context) error {
			tc, _ := kernel.ActiveSpanOf(ctx)
			inside = append(inside, tc)
			return results[len(inside)-1]()
		},
	}}, timers.clock())
	for range results {
		timers.passDone(t) <- time.Time{} // an idle pass: neither rows nor a sweep that is due
		next := timers.passDone(t)
		timers.advance(time.Minute)
		if len(inside) == len(results) {
			break
		}
		next <- time.Time{}
	}
	stopWorker(t, stop)
	got := r.Spans()
	if len(got) != len(results) {
		t.Fatalf("spans %+v", got)
	}
	for i, want := range []string{"", "errors.errorString", "panic", ""} {
		s := got[i]
		if s.Name != "outbox.sweep" || s.Kind != kernel.SpanInternal || s.ParentID != "" || s.ErrorType != want || inside[i].SpanID() != s.SpanID {
			t.Errorf("sweep %d: %+v in %+v", i, s, inside[i])
		}
	}
	for i, records := range []int{0, 1, 2, 0} {
		if n := strings.Count(buf.String(), `"traceId":"`+got[i].TraceID+`"`); n != records {
			t.Errorf("sweep %d: %d records name its trace, want %d\n%s", i, n, records, buf.String())
		}
	}
}
