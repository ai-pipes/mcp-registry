package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/search/app"
)

// peakEmbedder wraps the world's embedder: it counts the passage calls in flight, keeps the peak
// and holds each call for hold (so concurrent calls overlap), or longer for texts in slow.
type peakEmbedder struct {
	*fakeEmbedder
	now, peak atomic.Int32
	hold      time.Duration
	slow      map[string]time.Duration
}

func (p *peakEmbedder) EmbedPassage(ctx context.Context, text string) ([]float32, error) {
	n := p.now.Add(1)
	defer p.now.Add(-1)
	for {
		old := p.peak.Load()
		if n <= old || p.peak.CompareAndSwap(old, n) {
			break
		}
	}
	d := p.hold
	for marker, extra := range p.slow {
		if strings.Contains(text, marker) {
			d = extra
		}
	}
	time.Sleep(d) // overlap the calls so the peak shows; nothing to block on in a fake
	return p.fakeEmbedder.EmbedPassage(ctx, text)
}

func parallelWorld(t *testing.T, n int) (*world, *peakEmbedder) {
	t.Helper()
	w := newWorld(t)
	pe := &peakEmbedder{fakeEmbedder: w.emb, hold: 3 * time.Millisecond}
	w.d.Embedder = pe
	w.d.Parallelism = n
	return w, pe
}

func TestReindexArtifactsIndexesUpToParallelismAtOnce(t *testing.T) {
	w, pe := parallelWorld(t, 3)
	for i := range 10 {
		w.art.put(fmt.Sprintf("a%02d", i), fmt.Sprintf("skill%02d", i), "does things", "body")
	}
	n, err := app.ReindexArtifacts(ctx, w.d)
	if err != nil || n != 10 {
		t.Fatalf("ReindexArtifacts = %d, %v", n, err)
	}
	if p := pe.peak.Load(); p != 3 {
		t.Fatalf("peak passages at once = %d, want 3", p)
	}
	for i := range 10 {
		if doc, ok := w.artifact(fmt.Sprintf("a%02d", i)); !ok || doc.Embedding == nil {
			t.Fatalf("a%02d not indexed with a vector: %+v", i, doc)
		}
	}
}

// The failures of a parallel run do not stop it, and the error returned is that of the first
// failing artifact in the run's order, as in a sequential run, whichever finished first.
func TestParallelReindexArtifactsReturnsTheFirstFailureInOrder(t *testing.T) {
	w, pe := parallelWorld(t, 4)
	for i := range 8 {
		w.art.put(fmt.Sprintf("a%02d", i), fmt.Sprintf("skill%02d", i), "does things", "body")
	}
	pe.slow = map[string]time.Duration{"skill02": 30 * time.Millisecond}
	w.emb.fail = func(_ int, text string) error {
		for _, bad := range []string{"skill02", "skill05"} {
			if strings.Contains(text, bad) {
				return fmt.Errorf("embedding %s failed", bad)
			}
		}
		return nil
	}
	_, err := app.ReindexArtifacts(ctx, w.d)
	if err == nil || !strings.Contains(err.Error(), "skill02") {
		t.Fatalf("err = %v, want the failure of skill02 (the first in order, finished last)", err)
	}
	for i := range 8 {
		doc, ok := w.artifact(fmt.Sprintf("a%02d", i))
		if !ok {
			t.Fatalf("a%02d has no document: a failure must not stop the run", i)
		}
		if failed := i == 2 || i == 5; failed != (doc.Embedding == nil) {
			t.Fatalf("a%02d: vector %v", i, doc.Embedding != nil)
		}
	}
}

func TestACancelledParallelReindexStopsStartingArtifacts(t *testing.T) {
	w, _ := parallelWorld(t, 2)
	for i := range 20 {
		w.art.put(fmt.Sprintf("a%02d", i), fmt.Sprintf("skill%02d", i), "does things", "body")
	}
	cctx, cancel := context.WithCancel(ctx)
	var started atomic.Int32
	w.emb.fail = func(_ int, _ string) error {
		if started.Add(1) == 4 {
			cancel()
		}
		return nil
	}
	if _, err := app.ReindexArtifacts(cctx, w.d); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := started.Load(); got > 6 {
		t.Fatalf("%d embeddings ran after a cancel at the 4th (two in flight at most)", got)
	}
}

func TestIndexToolsEmbedsUpToParallelismAtOnceAndWritesAfterTheLastEmbedding(t *testing.T) {
	w, pe := parallelWorld(t, 4)
	tools := map[string]string{}
	for i := range 12 {
		tools[fmt.Sprintf("t%02d", i)] = fmt.Sprintf("tool number %d", i)
	}
	w.cat.put("g", tools)
	if err := app.IndexTools(ctx, w.d, "g"); err != nil {
		t.Fatal(err)
	}
	if p := pe.peak.Load(); p != 4 {
		t.Fatalf("peak passages at once = %d, want 4", p)
	}
	if len(w.refs()) != 12 || w.missing() != 0 {
		t.Fatalf("refs %v, missing vectors %d", w.refs(), w.missing())
	}
	calls := w.j.all()
	var seenUpsert bool
	for _, c := range calls {
		if strings.HasPrefix(c, "upsert") {
			seenUpsert = true
		}
		if seenUpsert && strings.HasPrefix(c, "embed ") {
			t.Fatalf("an embedding after the first write: %v", calls)
		}
	}
}

// After a failure no new embedding starts; every tool still gets its text row, those without a
// vector through UpsertEmbedFailed, and the error is that of the first failing tool in order.
func TestParallelIndexToolsStopsEmbeddingAfterAFailureAndWritesEveryRow(t *testing.T) {
	w, pe := parallelWorld(t, 3)
	tools := map[string]string{}
	for i := range 12 {
		tools[fmt.Sprintf("t%02d", i)] = fmt.Sprintf("tool number %02d", i)
	}
	w.cat.put("g", tools)
	pe.slow = map[string]time.Duration{"number 02": 30 * time.Millisecond}
	w.emb.fail = func(_ int, text string) error {
		for _, bad := range []string{"number 02", "number 03"} {
			if strings.Contains(text, bad) {
				return fmt.Errorf("embedding %s failed", bad)
			}
		}
		return nil
	}
	err := app.IndexTools(ctx, w.d, "g")
	if err == nil || !strings.Contains(err.Error(), "number 02") {
		t.Fatalf("err = %v, want the failure of tool 02 (first in order, finished last)", err)
	}
	if len(w.refs()) != 12 {
		t.Fatalf("refs %v, want every tool written", w.refs())
	}
	if n := len(w.emb.passages); n >= 12 {
		t.Fatalf("%d embeddings: none may start after the failure", n)
	}
	for i := range 2 {
		if w.doc(fmt.Sprintf("g.t%02d", i)).Embedding == nil {
			t.Fatalf("tool %d before the failure lost its vector", i)
		}
	}
	if w.doc("g.t02").Embedding != nil || w.doc("g.t11").Embedding != nil {
		t.Fatal("a failed or skipped tool has a vector")
	}
}

func TestACancelledParallelIndexToolsWritesNothing(t *testing.T) {
	w, _ := parallelWorld(t, 3)
	tools := map[string]string{}
	for i := range 9 {
		tools[fmt.Sprintf("t%02d", i)] = "tool"
	}
	w.cat.put("g", tools)
	cctx, cancel := context.WithCancel(ctx)
	w.emb.fail = func(n int, _ string) error {
		if n == 3 {
			cancel()
			return context.Canceled
		}
		return nil
	}
	if err := app.IndexTools(cctx, w.d, "g"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if w.j.count("upsert") != 0 {
		t.Fatalf("a cancelled run wrote: %v", w.j.all())
	}
}
