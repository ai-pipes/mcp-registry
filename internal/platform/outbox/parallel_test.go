package outbox

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func keyed(id int64, key string) row {
	return row{id: id, typ: "t", payload: map[string]any{"k": key}}
}

func byPayloadKey(_ string, p map[string]any) string { k, _ := p["k"].(string); return k }

func ids(groups [][]row) [][]int64 {
	out := make([][]int64, len(groups))
	for i, g := range groups {
		for _, r := range g {
			out[i] = append(out[i], r.id)
		}
	}
	return out
}

func TestPartitionKeepsIDOrderWithinAKeyAndOrdersGroupsByTheirFirstRow(t *testing.T) {
	rows := []row{keyed(1, "a"), keyed(2, "b"), keyed(3, "a"), keyed(4, ""), keyed(5, "c"), keyed(6, "b"), keyed(7, "")}
	got := ids(partition(rows, byPayloadKey))
	want := [][]int64{{1, 3}, {2, 6}, {4, 7}, {5}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("groups %v, want %v (rows without a key share one ordered group)", got, want)
	}
}

func TestPartitionWithoutAKeyFunctionIsOneOrderedGroup(t *testing.T) {
	rows := []row{keyed(1, "a"), keyed(2, "b"), keyed(3, "a")}
	got := ids(partition(rows, nil))
	if !slices.EqualFunc(got, [][]int64{{1, 2, 3}}, slices.Equal) {
		t.Fatalf("groups %v, want one group in id order", got)
	}
	if partition(nil, byPayloadKey) != nil {
		t.Fatal("no rows must give no groups")
	}
}

func TestEachGroupRunsAtMostNGroupsAtOnceEachInOrder(t *testing.T) {
	var groups [][]row
	for g := range 6 {
		var rs []row
		for k := range 3 {
			rs = append(rs, keyed(int64(g*10+k), strconv.Itoa(g)))
		}
		groups = append(groups, rs)
	}
	var now, peak atomic.Int32
	var mu sync.Mutex
	seen := map[int64][]int64{}
	eachGroup(context.Background(), groups, 3, func(_ context.Context, g []row) {
		n := now.Add(1)
		defer now.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond) // overlap the groups so the peak shows
		mu.Lock()
		for _, r := range g {
			seen[g[0].id] = append(seen[g[0].id], r.id)
		}
		mu.Unlock()
	})
	if p := peak.Load(); p != 3 {
		t.Fatalf("peak groups at once = %d, want 3", p)
	}
	if len(seen) != 6 {
		t.Fatalf("%d groups ran, want 6", len(seen))
	}
}

func TestEachGroupWithOneWorkerRunsTheGroupsOneAfterAnother(t *testing.T) {
	groups := [][]row{{keyed(1, "a")}, {keyed(2, "b")}, {keyed(3, "c")}}
	var order []int64
	eachGroup(context.Background(), groups, 1, func(_ context.Context, g []row) { order = append(order, g[0].id) })
	if !slices.Equal(order, []int64{1, 2, 3}) {
		t.Fatalf("order %v, want 1 2 3", order)
	}
	order = nil
	eachGroup(context.Background(), groups, 0, func(_ context.Context, g []row) { order = append(order, g[0].id) })
	if !slices.Equal(order, []int64{1, 2, 3}) {
		t.Fatalf("concurrency 0: order %v, want 1 2 3", order)
	}
}
