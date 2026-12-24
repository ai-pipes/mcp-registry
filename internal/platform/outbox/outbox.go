// Package outbox is the transactional outbox (platform.outbox): events are appended in the
// transaction of the change and delivered at least once by a polling worker.
//
// Notes for handler authors:
//   - The payload is decoded from JSON: every number arrives as float64, so ids must travel as
//     strings.
//   - Handlers must be idempotent and insensitive to order. A failed event does not hold back
//     the next one of the same batch, and a handler that runs longer than the 60 s lease can be
//     delivered concurrently by another replica.
//   - Within one process, events of one WorkerOptions.Key are delivered one after another in id
//     order; events of different keys may be delivered at once (WorkerOptions.Concurrency), so
//     a handler must be safe to run concurrently with the handlers of other keys.
//   - The context handed to a handler is cancelled by stop. An error returned after that is not
//     counted as a failed attempt.
//   - A delivery runs in a span of the trace in which the event was written. The key "_trace" of a
//     payload is reserved for that; a handler never sees it.
//   - The composition root closes the pool only after the stop function has returned.
package outbox

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxAttempts is the number of failed deliveries after which an event is left alone (see the recovery sweep).
const MaxAttempts = 10

// leaseSeconds: a claimed row stays invisible to other claimers for this long; a failure
// replaces the lease with backoff.
const leaseSeconds = 60

// traceKey is the reserved key of a payload that carries the trace context of the change.
//
// A key and no column: a migration would end the rollback to the previous release, whose handlers do
// not read keys they do not know.
const traceKey = "_trace"

type row struct {
	id       int64
	typ      string
	payload  map[string]any
	attempts int32
	trace    kernel.TraceContext // of the change; zero: none
}

// Append writes the events in tx, so they commit or roll back with the change. No events, no query.
// Inside a span of the gateway each payload also carries its trace context under traceKey, which is
// never an event's own; an agent's trace context alone is not stored.
func Append(ctx context.Context, tx pgx.Tx, events []kernel.Event) error {
	if len(events) == 0 {
		return nil
	}
	type item struct {
		Type    string         `json:"type"`
		Payload map[string]any `json:"payload"`
	}
	span, traced := kernel.ActiveSpanOf(ctx)
	items := make([]item, len(events))
	for i, e := range events {
		p := e.Payload
		if p == nil {
			p = map[string]any{}
		}
		if _, taken := p[traceKey]; taken || traced {
			p = maps.Clone(p) // the event stays as its aggregate made it
			delete(p, traceKey)
		}
		if traced {
			p[traceKey] = storedTrace(span)
		}
		items[i] = item{Type: e.Type, Payload: p}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into platform.outbox (type, payload)
		select type, payload from jsonb_to_recordset($1::text::jsonb) as x(type text, payload jsonb)`, string(raw))
	return err
}

// storedTrace is what a payload carries of a trace context.
func storedTrace(t kernel.TraceContext) map[string]string {
	out := map[string]string{"traceparent": t.Traceparent}
	if t.Tracestate != "" {
		out["tracestate"] = t.Tracestate
	}
	return out
}

// takeTrace removes traceKey from a payload and returns the trace context it held, zero when it
// is not a valid one.
func takeTrace(payload map[string]any) kernel.TraceContext {
	stored, _ := payload[traceKey].(map[string]any)
	delete(payload, traceKey)
	parent, _ := stored["traceparent"].(string)
	state, _ := stored["tracestate"].(string)
	t, _ := kernel.ParseTraceContext(parent, state)
	return t
}

// claim takes up to limit due rows in one transaction (for update skip locked), counts the
// attempt and leases them, and returns them in id order.
func claim(ctx context.Context, pool *pgxpool.Pool, limit int) ([]row, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	picked, err := tx.Query(ctx, `select id from platform.outbox
		where processed_at is null and next_attempt_at <= now() and attempts < $1
		order by id
		limit $2
		for update skip locked`, MaxAttempts, limit)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(picked, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	claimed, err := tx.Query(ctx, `update platform.outbox
		set attempts = attempts + 1,
		    next_attempt_at = now() + make_interval(secs => $2)
		where id = any($1::bigint[])
		returning id, type, payload, attempts`, ids, leaseSeconds)
	if err != nil {
		return nil, err
	}
	rows, err := pgx.CollectRows(claimed, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.typ, &x.payload, &x.attempts)
		x.trace = takeTrace(x.payload)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	slices.SortFunc(rows, func(a, b row) int {
		switch {
		case a.id < b.id:
			return -1
		case a.id > b.id:
			return 1
		}
		return 0
	})
	return rows, nil
}

func markProcessed(ctx context.Context, pool *pgxpool.Pool, id int64) error {
	_, err := pool.Exec(ctx, `update platform.outbox set processed_at = now(), last_error = null
		where id = $1`, id)
	return err
}

// markFailed schedules a retry with backoff. last_error gets only a content-free label: the
// message can quote values.
func markFailed(ctx context.Context, pool *pgxpool.Pool, id int64, err error) error {
	_, e := pool.Exec(ctx, `update platform.outbox
		set last_error = $2,
		    next_attempt_at = now() + make_interval(secs => least(power(2, attempts), 300))
		where id = $1`, id, kernel.ErrorLabel(err))
	return e
}

// release gives back rows that were claimed but not delivered because the worker stopped: the
// attempt is not counted and they are due at once. It is compare-and-set: a row is released
// only while its attempts still equal the value the claim returned, so a row another replica
// claimed after the lease ran out is left alone.
func release(ctx context.Context, pool *pgxpool.Pool, rows []row) error {
	ids := make([]int64, len(rows))
	attempts := make([]int32, len(rows))
	for i, r := range rows {
		ids[i], attempts[i] = r.id, r.attempts
	}
	_, err := pool.Exec(ctx, `update platform.outbox o
		set attempts = o.attempts - 1, next_attempt_at = now()
		from unnest($1::bigint[], $2::int[]) as c(id, attempts)
		where o.id = c.id and o.attempts = c.attempts and o.processed_at is null`, ids, attempts)
	return err
}
