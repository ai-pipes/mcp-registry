package kernel_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

func TestRetentionBatchIsTenThousand(t *testing.T) {
	if kernel.RetentionBatch != 10000 {
		t.Fatalf("RetentionBatch = %d", kernel.RetentionBatch)
	}
}

// fakeTable removes up to limit of its rows per step and records each step's limit.
type fakeTable struct {
	rows  int64
	steps []int
	fail  error
	after func()
}

func (f *fakeTable) step(_ context.Context, limit int) (int64, error) {
	f.steps = append(f.steps, limit)
	if f.fail != nil && len(f.steps) == 2 {
		return 0, f.fail
	}
	n := min(f.rows, int64(limit))
	f.rows -= n
	if f.after != nil {
		f.after()
	}
	return n, nil
}

func TestInBatchesDeletesUntilAStepRemovesLessThanTheBatch(t *testing.T) {
	cases := []struct {
		rows      int64
		wantSteps int
	}{
		{0, 1}, {1, 1}, {2, 1}, {3, 2}, {6, 3}, {7, 3},
	}
	for _, c := range cases {
		f := &fakeTable{rows: c.rows}
		total, err := kernel.InBatches(context.Background(), 3, f.step)
		if err != nil || total != c.rows || f.rows != 0 || len(f.steps) != c.wantSteps {
			t.Errorf("%d rows: total %d, left %d, steps %v, err %v", c.rows, total, f.rows, f.steps, err)
		}
		for _, l := range f.steps {
			if l != 3 {
				t.Errorf("%d rows: a step got limit %d", c.rows, l)
			}
		}
	}
}

func TestInBatchesStopsOnAnErrorWithTheCountSoFar(t *testing.T) {
	boom := errors.New("boom")
	f := &fakeTable{rows: 10, fail: boom}
	total, err := kernel.InBatches(context.Background(), 3, f.step)
	if !errors.Is(err, boom) || total != 3 || len(f.steps) != 2 {
		t.Fatalf("total %d, steps %v, err %v", total, f.steps, err)
	}
}

func TestInBatchesChecksTheContextBetweenBatches(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := &fakeTable{rows: 10}
	f.after = cancel // cancelled during the first batch
	total, err := kernel.InBatches(ctx, 3, f.step)
	if !errors.Is(err, context.Canceled) || total != 3 || len(f.steps) != 1 {
		t.Fatalf("total %d, steps %v, err %v", total, f.steps, err)
	}
	// Already cancelled: nothing runs.
	g := &fakeTable{rows: 10}
	if total, err := kernel.InBatches(ctx, 3, g.step); !errors.Is(err, context.Canceled) || total != 0 || len(g.steps) != 0 {
		t.Fatalf("total %d, steps %v, err %v", total, g.steps, err)
	}
}

func TestInBatchesRefusesABatchBelowOne(t *testing.T) {
	f := &fakeTable{rows: 1}
	if _, err := kernel.InBatches(context.Background(), 0, f.step); err == nil || len(f.steps) != 0 {
		t.Fatalf("err %v, steps %v", err, f.steps)
	}
}
