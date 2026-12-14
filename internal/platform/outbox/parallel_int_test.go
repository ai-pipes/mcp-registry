//go:build integration

package outbox

import (
	"context"
	"io"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

func evKey(key string, n int) kernel.Event {
	return kernel.Event{Type: "k", Payload: map[string]any{"key": key, "n": float64(n)}}
}

func payloadKey(_ string, p map[string]any) string { k, _ := p["key"].(string); return k }

// With Concurrency above one, events of different keys are delivered at once and events of one
// key one after another in id order: a slow event of key a holds back the later a events only.
func TestEventsOfDifferentKeysAreDeliveredAtOnceAndOneKeyInOrder(t *testing.T) {
	pool := fresh(t)
	appendEvents(t, pool, evKey("a", 1), evKey("b", 2), evKey("a", 3), evKey("b", 4), evKey("c", 5))
	timers := newFakeTimers()
	release := make(chan struct{})
	var mu sync.Mutex
	got := map[string][]int{}
	delivered := make(chan int, 8)
	stop := startWorker(WorkerOptions{
		Pool: pool, Interval: time.Hour, Logger: logging.New("silent", io.Discard),
		Concurrency: 3, Key: payloadKey,
		Handlers: map[string]Handler{"k": func(_ context.Context, p map[string]any) error {
			n := int(p["n"].(float64))
			if n == 1 {
				<-release // the first a event is slow
			}
			mu.Lock()
			got[p["key"].(string)] = append(got[p["key"].(string)], n)
			mu.Unlock()
			delivered <- n
			return nil
		}},
	}, timers.clock())
	defer stopWorker(t, stop)
	// b and c are delivered while event 1 still runs; event 3 (key a) waits for it.
	var early []int
	for range 3 {
		early = append(early, recv(t, delivered, "a delivery of another key"))
	}
	slices.Sort(early)
	if !slices.Equal(early, []int{2, 4, 5}) {
		t.Fatalf("delivered while key a was busy: %v, want 2 4 5", early)
	}
	close(release)
	recv(t, delivered, "event 1")
	recv(t, delivered, "event 3")
	timers.passDone(t)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got["a"], []int{1, 3}) || !slices.Equal(got["b"], []int{2, 4}) {
		t.Fatalf("per-key order: %v", got)
	}
}

// A stop while groups run waits for every delivery in flight and gives back the rows not started,
// without counting an attempt.
func TestStopWithParallelGroupsWaitsAndReleasesTheRest(t *testing.T) {
	pool := fresh(t)
	appendEvents(t, pool, evKey("a", 1), evKey("b", 2), evKey("a", 3), evKey("b", 4))
	timers := newFakeTimers()
	started := make(chan int, 4)
	release := make(chan struct{})
	stop := startWorker(WorkerOptions{
		Pool: pool, Interval: time.Hour, Logger: logging.New("silent", io.Discard),
		Concurrency: 2, Key: payloadKey,
		Handlers: map[string]Handler{"k": func(_ context.Context, p map[string]any) error {
			started <- int(p["n"].(float64))
			<-release
			return nil
		}},
	}, timers.clock())
	first := []int{recv(t, started, "a first delivery"), recv(t, started, "a second delivery")}
	slices.Sort(first)
	if !slices.Equal(first, []int{1, 2}) {
		t.Fatalf("started %v, want the first event of each key", first)
	}
	stopped := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		stopped <- stop(ctx)
	}()
	select {
	case err := <-stopped:
		t.Fatalf("stop returned (%v) while deliveries were in flight", err)
	case <-time.After(50 * time.Millisecond): // negative check
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(context.Background(), `select payload->>'n', attempts, processed_at is not null from platform.outbox order by id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var states []string
	for rows.Next() {
		var n string
		var attempts int
		var processed bool
		if err := rows.Scan(&n, &attempts, &processed); err != nil {
			t.Fatal(err)
		}
		states = append(states, n+":"+strconv.Itoa(attempts)+":"+strconv.FormatBool(processed))
	}
	want := []string{"1:1:true", "2:1:true", "3:0:false", "4:0:false"}
	if !slices.Equal(states, want) {
		t.Fatalf("rows %v, want %v", states, want)
	}
}

// A full batch is followed by the next pass at once: a backlog larger than a batch is delivered
// without waiting for the interval.
func TestAFullBatchIsFollowedByTheNextWithoutWaiting(t *testing.T) {
	pool := fresh(t)
	var evs []kernel.Event
	for i := range batchSize*2 + 5 {
		evs = append(evs, ev("t", i))
	}
	appendEvents(t, pool, evs...)
	timers := newFakeTimers()
	got := make(chan int, batchSize*3)
	stop := startWorker(WorkerOptions{
		Pool: pool, Interval: time.Hour, Logger: logging.New("silent", io.Discard),
		Handlers: map[string]Handler{"t": func(_ context.Context, p map[string]any) error {
			got <- int(p["n"].(float64))
			return nil
		}},
	}, timers.clock())
	defer stopWorker(t, stop)
	timers.passDone(t) // the first timer comes only after the backlog is gone
	if len(got) != batchSize*2+5 {
		t.Fatalf("delivered %d before the first wait, want %d", len(got), batchSize*2+5)
	}
	for i := range batchSize*2 + 5 {
		if n := <-got; n != i {
			t.Fatalf("event %d delivered at position %d", n, i)
		}
	}
}
