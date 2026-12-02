package infra_test

import (
	"sync"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/infra"
)

func TestLimiterRefusesAboveTheLimitPerPerson(t *testing.T) {
	l := infra.NewConcurrencyLimiter(2)
	if l.Limit() != 2 {
		t.Fatalf("limit %d, want 2", l.Limit())
	}
	for i := range 2 {
		if _, ok := l.Acquire("alice"); !ok {
			t.Fatalf("acquire %d refused below the limit", i+1)
		}
	}
	if _, ok := l.Acquire("alice"); ok {
		t.Fatal("a third call in flight was let through at limit 2")
	}
	if _, ok := l.Acquire("bob"); !ok {
		t.Fatal("another person was refused because of alice's calls")
	}
}

func TestLimiterReleaseIsIdempotent(t *testing.T) {
	l := infra.NewConcurrencyLimiter(1)
	release, ok := l.Acquire("alice")
	if !ok {
		t.Fatal("first acquire refused")
	}
	release()
	release()
	held, ok := l.Acquire("alice")
	if !ok {
		t.Fatal("acquire after release refused")
	}
	// A repeated release of the earlier slot must not free the one just taken.
	release()
	if _, ok := l.Acquire("alice"); ok {
		t.Fatal("a repeated release freed a slot that was still held")
	}
	held()
	if _, ok := l.Acquire("alice"); !ok {
		t.Fatal("acquire after the held slot was released refused")
	}
}

func TestLimiterHoldsUnderConcurrentUse(t *testing.T) {
	const limit, workers = 3, 64
	l := infra.NewConcurrencyLimiter(limit)
	var (
		mu       sync.Mutex
		inFlight int
		peak     int
		wg       sync.WaitGroup
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				release, ok := l.Acquire("alice")
				if !ok {
					continue
				}
				mu.Lock()
				inFlight++
				peak = max(peak, inFlight)
				mu.Unlock()
				mu.Lock()
				inFlight--
				mu.Unlock()
				release()
			}
		}()
	}
	wg.Wait()
	if peak > limit {
		t.Fatalf("peak %d calls in flight, limit %d", peak, limit)
	}
	for range limit {
		if _, ok := l.Acquire("alice"); !ok {
			t.Fatal("a slot leaked under concurrent use")
		}
	}
}

func TestLimiterRefusesALimitBelowOne(t *testing.T) {
	for _, n := range []int{0, -1} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("NewConcurrencyLimiter(%d) did not panic", n)
				}
			}()
			infra.NewConcurrencyLimiter(n)
		}()
	}
}
