package onnx

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedSession is a slow native session: every run announces itself on entered and waits for one
// value on gate, so a test decides when each run ends. It records the peak number of runs at once.
type gatedSession struct {
	fakeSession
	peak atomic.Int32
	now  atomic.Int32
}

func newGatedSession() *gatedSession {
	s := &gatedSession{}
	s.gate = make(chan struct{})
	s.entered = make(chan struct{}, 64)
	return s
}

func (s *gatedSession) Run(ids []int64) ([]float32, error) {
	n := s.now.Add(1)
	for {
		p := s.peak.Load()
		if n <= p || s.peak.CompareAndSwap(p, n) {
			break
		}
	}
	defer s.now.Add(-1)
	return s.fakeSession.Run(ids)
}

func gatedEmbedder(t *testing.T, n, indexCap int) (*Embedder, *fakeTokenizer, *gatedSession) {
	t.Helper()
	tk, sess := &fakeTokenizer{n: 3}, newGatedSession()
	e := newEmbedder(func(context.Context) (Backend, error) {
		return Backend{Tokenizer: tk, Session: sess}, nil
	}, n, indexCap)
	if err := e.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(sess.gate) // lets every remaining run finish
		_ = e.Close()
	})
	return e, tk, sess
}

func waitEntered(t *testing.T, s *gatedSession, k int) {
	t.Helper()
	for range k {
		select {
		case <-s.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for a run to start")
		}
	}
}

func noneEntered(t *testing.T, s *gatedSession) {
	t.Helper()
	select {
	case <-s.entered:
		t.Fatal("a run started that should wait")
	case <-time.After(30 * time.Millisecond): // negative check: nothing to wait on but the absence of an event
	}
}

func waiting(e *Embedder) (queries, passages int) {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	return len(e.slots.queries), len(e.slots.passages)
}

func TestRunsGoConcurrentlyUpToTheConfiguredNumber(t *testing.T) {
	e, _, sess := gatedEmbedder(t, 4, 3)
	errs := make(chan error, 8)
	for range 4 {
		go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	}
	waitEntered(t, sess, 4)
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	noneEntered(t, sess)
	for range 5 {
		sess.gate <- struct{}{}
	}
	for range 5 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if p := sess.peak.Load(); p != 4 {
		t.Fatalf("peak runs at once = %d, want 4", p)
	}
}

func TestPassagesLeaveOneSlotForQueries(t *testing.T) {
	e, _, sess := gatedEmbedder(t, 3, 2)
	errs := make(chan error, 16)
	for range 6 {
		go func() { _, err := e.EmbedPassage(context.Background(), "p"); errs <- err }()
	}
	waitEntered(t, sess, 2)
	noneEntered(t, sess) // the third slot is the queries'
	eventually(t, "four passages queued", func() bool { _, p := waiting(e); return p == 4 })
	// A query starts at once, while every passage slot is busy and passages wait.
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	waitEntered(t, sess, 1)
	if p := sess.peak.Load(); p != 3 {
		t.Fatalf("peak runs at once = %d, want 3", p)
	}
	for range 7 {
		sess.gate <- struct{}{}
	}
	for range 7 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if p := sess.peak.Load(); p != 3 {
		t.Fatalf("peak runs at once = %d, want 3 (passages must never take the last slot)", p)
	}
}

func TestWithOneSlotAWaitingQueryGoesBeforeWaitingPassages(t *testing.T) {
	e, tk, sess := gatedEmbedder(t, 1, 1)
	errs := make(chan error, 8)
	go func() { _, err := e.EmbedPassage(context.Background(), "p0"); errs <- err }()
	waitEntered(t, sess, 1)
	for _, text := range []string{"p1", "p2"} {
		go func() { _, err := e.EmbedPassage(context.Background(), text); errs <- err }()
	}
	eventually(t, "two passages queued", func() bool { _, p := waiting(e); return p == 2 })
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	eventually(t, "the query queued", func() bool { q, _ := waiting(e); return q == 1 })
	// The query starts within one passage time: as soon as the running passage ends.
	sess.gate <- struct{}{}
	waitEntered(t, sess, 1)
	if got := tk.seen(); got[len(got)-1] != QueryPrefix+"q" {
		t.Fatalf("after the first passage ran %q, want the query", got[len(got)-1])
	}
	for range 3 {
		sess.gate <- struct{}{}
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	want := []string{PassagePrefix + "p0", QueryPrefix + "q"}
	if got := tk.seen(); !slices.Equal(got[:2], want) {
		t.Fatalf("order %q, want %q first", got, want)
	}
	if sess.peak.Load() != 1 {
		t.Fatalf("peak runs at once = %d, want 1", sess.peak.Load())
	}
}

func TestWaitingQueriesAndPassagesKeepTheirOrderWithinALane(t *testing.T) {
	e, tk, sess := gatedEmbedder(t, 1, 1)
	errs := make(chan error, 8)
	go func() { _, err := e.EmbedPassage(context.Background(), "p0"); errs <- err }()
	waitEntered(t, sess, 1)
	for i, text := range []string{"p1", "p2", "p3"} {
		go func() { _, err := e.EmbedPassage(context.Background(), text); errs <- err }()
		eventually(t, "the passage queued", func() bool { _, p := waiting(e); return p == i+1 })
	}
	for i, text := range []string{"q1", "q2"} {
		go func() { _, err := e.EmbedQuery(context.Background(), text); errs <- err }()
		eventually(t, "the query queued", func() bool { q, _ := waiting(e); return q == i+1 })
	}
	for range 6 {
		sess.gate <- struct{}{}
	}
	for range 6 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"p0", "q1", "q2", "p1", "p2", "p3"}
	got := tk.seen()
	for i := range got {
		got[i] = got[i][len(got[i])-2:]
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order %q, want %q", got, want)
	}
}

func TestACancelledWaiterGivesUpItsPlaceWithoutLeakingASlot(t *testing.T) {
	e, _, sess := gatedEmbedder(t, 2, 1)
	errs := make(chan error, 8)
	go func() { _, err := e.EmbedPassage(context.Background(), "p0"); errs <- err }()
	waitEntered(t, sess, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := make(chan error, 1)
	go func() { _, err := e.EmbedPassage(ctx, "p1"); cancelled <- err }()
	eventually(t, "the passage queued", func() bool { _, p := waiting(e); return p == 1 })
	cancel()
	if err := <-cancelled; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, p := waiting(e); p != 0 {
		t.Fatalf("%d passages still queued after the cancel", p)
	}
	sess.gate <- struct{}{}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	// Both slots are free again: one passage and one query run at once.
	go func() { _, err := e.EmbedPassage(context.Background(), "p2"); errs <- err }()
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	waitEntered(t, sess, 2)
	sess.gate <- struct{}{}
	sess.gate <- struct{}{}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCloseWaitsForEveryRunInFlightAndWakesTheWaiters(t *testing.T) {
	tk, sess := &fakeTokenizer{n: 3}, newGatedSession()
	e := newEmbedder(func(context.Context) (Backend, error) {
		return Backend{Tokenizer: tk, Session: sess}, nil
	}, 3, 2)
	if err := e.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	runs := make(chan error, 8)
	for range 2 {
		go func() { _, err := e.EmbedPassage(context.Background(), "p"); runs <- err }()
	}
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); runs <- err }()
	waitEntered(t, sess, 3)
	queued := make(chan error, 1)
	go func() { _, err := e.EmbedPassage(context.Background(), "late"); queued <- err }()
	eventually(t, "the passage queued", func() bool { _, p := waiting(e); return p == 1 })
	closed := make(chan struct{})
	go func() { _ = e.Close(); close(closed) }()
	if err := <-queued; !errors.Is(err, ErrClosed) {
		t.Fatalf("a queued call after Close: %v, want ErrClosed", err)
	}
	for k := range 3 {
		select {
		case <-closed:
			t.Fatalf("Close returned with %d runs in flight", 3-k)
		case <-time.After(20 * time.Millisecond): // negative check
		}
		if sess.closed.Load() != 0 {
			t.Fatal("the session was closed under a running call")
		}
		sess.gate <- struct{}{}
		if err := <-runs; err != nil {
			t.Fatal(err)
		}
	}
	<-closed
	if sess.closed.Load() != 1 {
		t.Fatal("the session was not closed")
	}
	if _, err := e.EmbedQuery(context.Background(), "q"); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v, want ErrClosed", err)
	}
}

func TestTheWaitIsReportedPerLane(t *testing.T) {
	e, _, sess := gatedEmbedder(t, 1, 1)
	var mu sync.Mutex
	got := map[string]int{}
	e.onWait = func(lane string, d time.Duration) {
		if d < 0 {
			t.Errorf("negative wait %v", d)
		}
		mu.Lock()
		got[lane]++
		mu.Unlock()
	}
	errs := make(chan error, 2)
	go func() { _, err := e.EmbedPassage(context.Background(), "p"); errs <- err }()
	waitEntered(t, sess, 1)
	go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	eventually(t, "the query queued", func() bool { q, _ := waiting(e); return q == 1 })
	sess.gate <- struct{}{}
	sess.gate <- struct{}{}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if got[LaneQuery] != 1 || got[LanePassage] != 1 {
		t.Fatalf("reported waits %v, want one per lane", got)
	}
}

func TestTheSlotSizesAreClampedToTheirRanges(t *testing.T) {
	for _, c := range []struct{ n, index, size, passageCap int }{
		{0, 0, 1, 1},
		{-3, 2, 1, 1}, // below one means one; one slot is shared
		{1, 1, 1, 1},
		{1, 5, 1, 1},
		{4, 0, 4, 1},
		{4, 1, 4, 1},
		{4, 3, 4, 3},
		{4, 9, 4, 3}, // the index lane never takes the last slot
	} {
		s := newSlots(c.n, c.index)
		if s.size != c.size || s.passageCap != c.passageCap {
			t.Errorf("newSlots(%d, %d): size %d, passage cap %d, want %d and %d", c.n, c.index, s.size, s.passageCap, c.size, c.passageCap)
		}
	}
}

// EMBED_INDEX_CONCURRENCY (default 1) caps the passage lane on its own: with four slots and an
// index cap of one, a backlog of passages runs one at a time and three queries start at once beside it.
func TestTheIndexLaneRunsOnlyItsCapAndQueriesTakeTheRest(t *testing.T) {
	e, _, sess := gatedEmbedder(t, 4, 1)
	errs := make(chan error, 16)
	for range 5 {
		go func() { _, err := e.EmbedPassage(context.Background(), "p"); errs <- err }()
	}
	waitEntered(t, sess, 1)
	noneEntered(t, sess)
	eventually(t, "four passages queued", func() bool { _, p := waiting(e); return p == 4 })
	for range 3 {
		go func() { _, err := e.EmbedQuery(context.Background(), "q"); errs <- err }()
	}
	waitEntered(t, sess, 3)
	if p := sess.peak.Load(); p != 4 {
		t.Fatalf("peak runs at once = %d, want 4 (1 passage + 3 queries)", p)
	}
	for range 8 {
		sess.gate <- struct{}{}
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}
