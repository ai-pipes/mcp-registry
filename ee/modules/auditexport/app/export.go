// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ExportBatch is the most records one send carries. One job run sends batch after batch while the
// sink is behind, for at most ExportRunBudget (the job runs every 2 s), and ExportPassesPerRun
// bounds it besides (a clock that does not move: the tests'). A fixed 20 passes per run capped a
// sink at 1000 records a second (load test of 2026-12-12: a backlog of 60 000 records at 2000 a
// second, a million records took 17 minutes).
const (
	ExportBatch        = 100
	ExportRunBudget    = 1500 * time.Millisecond
	ExportPassesPerRun = 1000
)

// Audit actions of the sinks (no data write goes with them: Audit.Record).
const (
	ActionSinkFailing   = "audit.sink_failing"
	ActionSinkRecovered = "audit.sink_recovered"
)

// reasonError labels a failure whose cause is not a SendError.
const reasonError = "error"

// failurePanic is the error.type of a batch whose sink panicked.
const failurePanic = "panic"

// Sender is one sink: Send delivers a batch of exported records (domain.ExportRecord) in order, or
// fails; a failure's reason is a SendError's label, never a response body.
type Sender interface {
	Name() string
	Send(ctx context.Context, batch [][]byte) error
}

// SendError is a sink's failure with a stable label (stored and logged as the reason).
type SendError struct{ Reason string }

func (e SendError) Error() string { return "audit export: send failed: " + e.Reason }

// SinkStreaks are the failing sinks' back-off, in the leader process's memory (a restart resets
// it): the failures in a row and when the next attempt is due.
type SinkStreaks struct {
	mu sync.Mutex
	m  map[string]sinkStreak
}

type sinkStreak struct {
	failures int
	retryAt  time.Time
}

// NewSinkStreaks is an empty set of streaks.
func NewSinkStreaks() *SinkStreaks { return &SinkStreaks{m: map[string]sinkStreak{}} }

func (s *SinkStreaks) due(name string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !now.Before(s.m[name].retryAt)
}

// fail counts a failure and returns the failures in a row.
func (s *SinkStreaks) fail(name string, now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.m[name]
	st.failures++
	st.retryAt = now.Add(domain.Backoff(st.failures))
	s.m[name] = st
	return st.failures
}

func (s *SinkStreaks) reset(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, name)
}

// Deliver is one job run of a sink: passes until one sends less than a batch, ExportRunBudget has
// passed on d.Clock, or ExportPassesPerRun passes were made.
func Deliver(ctx context.Context, d Deps, s Sender) (int, error) {
	total := 0
	end := d.Clock.Now().Add(ExportRunBudget)
	for range ExportPassesPerRun {
		n, err := DeliverPass(ctx, d, s)
		total += n
		if err != nil || n < ExportBatch || !d.Clock.Now().Before(end) {
			return total, err
		}
	}
	return total, nil
}

// DeliverPass sends the next batch (at most ExportBatch chain rows after the sink's position, at
// or below the head) and, only after the send succeeded, advances the position over it: the number
// sent. A sink is delivered at least once: a batch sent whose advance failed is sent again. While
// a failing sink's back-off runs it sends nothing; a failure starts or continues its streak (the
// first failure of a streak writes audit.sink_failing, the first in this process one warn), a
// success after a streak writes audit.sink_recovered and one info. A batch, with what is recorded of
// its outcome, is a trace of its own; a pass with nothing to send is none.
func DeliverPass(ctx context.Context, d Deps, s Sender) (sent int, err error) {
	name := s.Name()
	now := d.Clock.Now()
	if !d.Streaks.due(name, now) {
		return 0, nil
	}
	pos, err := d.Sinks.Ensure(ctx, name, d.ExportFromStart)
	if err != nil {
		return 0, err
	}
	items, err := d.Sinks.Pending(ctx, pos, ExportBatch)
	if err != nil || len(items) == 0 {
		return 0, err
	}
	ctx, span := kernel.TracerOr(d.Tracer).StartRoot(ctx, "audit_export.batch", kernel.SpanInternal, kernel.TraceContext{},
		kernel.AttrString("mcp_registry.sink", name), kernel.AttrInt("mcp_registry.records", int64(len(items))))
	failure := failurePanic
	defer func() {
		if failure == "" && err != nil && ctx.Err() == nil {
			failure = kernel.ErrorLabel(err)
		}
		if failure != "" {
			span.Fail(failure)
		}
		span.End()
	}()
	batch := make([][]byte, len(items))
	for i, it := range items {
		batch[i] = domain.ExportRecord(it.Seq, it.Record, it.Hash, it.AuditID)
	}
	err = s.Send(ctx, batch)
	failure = ""
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		failure = reasonOf(err)
		return 0, d.sinkFailed(ctx, name, failure, now)
	}
	recovered, err := d.Sinks.Advance(ctx, name, pos, items[len(items)-1].Seq, now)
	if err != nil {
		return 0, err
	}
	d.Streaks.reset(name)
	if recovered {
		if err := d.Audit.Record(ctx, kernel.AuditEntry{Action: ActionSinkRecovered, Meta: map[string]any{"sink": name}}); err != nil {
			return len(items), err
		}
		d.Logger.InfoContext(ctx, "audit export: "+name+" recovered")
	}
	return len(items), nil
}

func (d Deps) sinkFailed(ctx context.Context, name, reason string, now time.Time) error {
	failures := d.Streaks.fail(name, now)
	first, err := d.Sinks.Failing(ctx, name, reason, now)
	if err != nil {
		return err
	}
	if first {
		if err := d.Audit.Record(ctx, kernel.AuditEntry{Action: ActionSinkFailing, Meta: map[string]any{"sink": name, "reason": reason}}); err != nil {
			return err
		}
	}
	if failures == 1 {
		d.Logger.WarnContext(ctx, "audit export: "+name+" failing", "reason", reason)
	}
	return nil
}

func reasonOf(err error) string {
	var se SendError
	if errors.As(err, &se) && se.Reason != "" {
		return se.Reason
	}
	return reasonError
}
