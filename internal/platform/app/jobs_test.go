package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/kernel/tracetest"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Every scheduled job of the server over a database that is away: each run is one failed trace and
// one record of the job's own, whether the job logs its failure itself or not. A new job is judged
// without a change here.
func TestAFailedRunOfEveryJobFailsItsSpan(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://u@127.0.0.1:1/x")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	logs := &logBuf{}
	rt := Runtime{
		Config: config.Config{PublicURL: wiringOrigin, SyncIntervalHours: 6, UpstreamMaxResponseBytes: 12345, SyncMaxTools: 777, AuditRetentionDays: 30, CallLogRetentionDays: 30},
		Logger: logging.New("info", logs), Pool: pool, Clock: kernel.SystemClock{}, Audit: &countingAudit{},
		Metrics: kernel.NoMetrics, Tracer: kernel.NoTracer, Box: testBox(t),
	}
	asm, err := assemble(modules(rt))
	if err != nil {
		t.Fatal(err)
	}
	var jobs []scheduler.Job
	for _, j := range asm.jobs {
		if j.Every > 0 && !j.OwnSpans {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) < 6 {
		t.Fatalf("%d jobs", len(jobs))
	}
	r := tracetest.New()
	stop := scheduler.Start(rt.Logger, r, jobs)
	for deadline := time.Now().Add(30 * time.Second); len(r.Spans()) < len(jobs); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d runs ended", len(r.Spans()), len(jobs))
		}
	}
	if err := stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, s := range r.Spans() {
		if !strings.HasPrefix(s.Name, "job ") || s.ErrorType != "pgconn.ConnectError" {
			t.Errorf("span %s: error.type %q", s.Name, s.ErrorType)
		}
	}
	if recs := logs.records(t); len(recs) != len(jobs) {
		t.Errorf("%d records of %d failed runs:\n%s", len(recs), len(jobs), logs.String())
	}
	if n := len(logs.find(t, "scheduler: job failed")); n != 0 {
		t.Errorf("%d runs were logged by the scheduler as well:\n%s", n, logs.String())
	}
}
