package onnx

import (
	"context"
	"sync"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The two lanes of the embedder's run slots, also the values of the wait metric's lane label.
const (
	// LaneQuery is a search query (EmbedQuery): a person waits for it.
	LaneQuery = kernel.EmbedLaneQuery
	// LanePassage is a document being indexed (EmbedPassage, Embed): nobody waits for it but the
	// outbox, the sweep or the reindex command.
	LanePassage = kernel.EmbedLanePassage
)

// slots bounds the model runs in flight (EMBED_CONCURRENCY) and keeps a search query from waiting
// behind documents being indexed:
//
//   - at most size runs at once;
//   - passages take at most passageCap of them (EMBED_INDEX_CONCURRENCY, default 1), never more
//     than size-1 when size > 1, so at least one slot is always left for queries; with one slot
//     the slot is shared;
//   - a query may take any free slot;
//   - a waiting query is granted before any waiting passage (with one slot it waits for the run in
//     flight to end, never for the passages queued before it);
//   - within a lane the waiters are served in arrival order.
//
// drain closes it: every waiter and every later acquire gets ErrClosed, and drain returns once no
// run holds a slot.
type slots struct {
	size, passageCap int

	mu       sync.Mutex
	inUse    int // slots held, both lanes
	busy     int // slots held by passages
	queries  []*slotWaiter
	passages []*slotWaiter
	closed   bool
	idle     chan struct{} // set by drain while runs are in flight; closed by the last release
}

type slotWaiter struct {
	ready   chan struct{} // closed when granted or when the slots close
	granted bool
}

// newSlots makes n slots (below 1 means 1) of which passages may hold index, clamped to
// 1..max(1, n-1).
func newSlots(n, index int) *slots {
	n = max(n, 1)
	return &slots{size: n, passageCap: min(max(index, 1), max(n-1, 1))}
}

// acquire takes a slot of the lane, waiting while none is free to it. It returns ErrClosed after
// drain and ctx.Err() when the caller gives up first; only a nil error must be paired with a release.
func (s *slots) acquire(ctx context.Context, lane string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.mayStart(lane) {
		s.take(lane)
		s.mu.Unlock()
		return nil
	}
	w := &slotWaiter{ready: make(chan struct{})}
	if lane == LaneQuery {
		s.queries = append(s.queries, w)
	} else {
		s.passages = append(s.passages, w)
	}
	s.mu.Unlock()

	select {
	case <-w.ready:
		if w.granted {
			return nil
		}
		return ErrClosed
	case <-ctx.Done():
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case w.granted:
			// Granted while giving up: hand the slot on.
			s.releaseLocked(lane)
		case s.closed:
		default:
			s.queries = without(s.queries, w)
			s.passages = without(s.passages, w)
		}
		return ctx.Err()
	}
}

// mayStart reports whether a new call of the lane may take a slot now without overtaking a waiter
// that goes first. Called with mu held.
func (s *slots) mayStart(lane string) bool {
	if s.inUse >= s.size {
		return false
	}
	if lane == LaneQuery {
		return len(s.queries) == 0
	}
	return s.busy < s.passageCap && len(s.queries) == 0 && len(s.passages) == 0
}

func (s *slots) take(lane string) {
	s.inUse++
	if lane == LanePassage {
		s.busy++
	}
}

// release gives back a slot acquire granted.
func (s *slots) release(lane string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked(lane)
}

func (s *slots) releaseLocked(lane string) {
	s.inUse--
	if lane == LanePassage {
		s.busy--
	}
	if s.closed {
		if s.inUse == 0 && s.idle != nil {
			close(s.idle)
			s.idle = nil
		}
		return
	}
	for len(s.queries) > 0 && s.inUse < s.size {
		s.grant(&s.queries, LaneQuery)
	}
	for len(s.queries) == 0 && len(s.passages) > 0 && s.inUse < s.size && s.busy < s.passageCap {
		s.grant(&s.passages, LanePassage)
	}
}

func (s *slots) grant(queue *[]*slotWaiter, lane string) {
	w := (*queue)[0]
	*queue = (*queue)[1:]
	s.take(lane)
	w.granted = true
	close(w.ready)
}

// drain refuses every waiting and later acquire with ErrClosed and returns once no slot is held.
// Safe to call twice.
func (s *slots) drain() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		for _, w := range append(s.queries, s.passages...) {
			close(w.ready)
		}
		s.queries, s.passages = nil, nil
	}
	if s.inUse == 0 {
		s.mu.Unlock()
		return
	}
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	idle := s.idle
	s.mu.Unlock()
	<-idle
}

func without(queue []*slotWaiter, w *slotWaiter) []*slotWaiter {
	for i, x := range queue {
		if x == w {
			return append(queue[:i:i], queue[i+1:]...)
		}
	}
	return queue
}
