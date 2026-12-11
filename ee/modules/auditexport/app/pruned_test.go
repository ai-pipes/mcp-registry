// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

func TestRecordPrunedWritesTheRowsAndTheRecords(t *testing.T) {
	f := &fakeLog{}
	d := depsOver(f, true, "fp")
	runAt := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	run := PrunedRun{RunAt: runAt, BeforeID: 900, Items: []PrunedItem{
		{Prefix: "auth.", Cutoff: runAt.AddDate(0, 0, -90), Deleted: 12},
		{Prefix: "token.", Cutoff: runAt.AddDate(0, 0, -365), Deleted: 0},
		{Prefix: "", Cutoff: runAt.AddDate(0, 0, -400), Deleted: 3},
	}}
	if err := RecordPruned(context.Background(), d, run); err != nil {
		t.Fatal(err)
	}
	if len(f.prunings) != 3 || len(f.macs) != 3 {
		t.Fatalf("one row per item: %+v", f.prunings)
	}
	want := domain.PruningRecord{RunAt: runAt, Prefix: "token.", Cutoff: runAt.AddDate(0, 0, -365), BeforeID: 900}
	if f.prunings[1] != want || !bytes.Equal(f.macs[1], domain.PruningMAC(testMAC{}, want)) {
		t.Fatalf("%+v", f.prunings[1])
	}
	if len(f.audit) != 2 || f.audit[0].Action != "audit.pruned" || f.audit[1].Meta["prefix"] != "" {
		t.Fatalf("a record per item that deleted: %+v", f.audit)
	}
	m := f.audit[0].Meta
	if m["prefix"] != "auth." || m["deleted"] != int64(12) || m["beforeId"] != int64(900) || m["cutoff"] != "2026-09-09T03:00:00Z" {
		t.Fatalf("meta %+v", m)
	}
}

func TestRecordPrunedWithoutAKeyOrAHold(t *testing.T) {
	f := &fakeLog{}
	run := PrunedRun{RunAt: time.Unix(0, 0), BeforeID: math.MaxInt64, Items: []PrunedItem{{Prefix: "a", Deleted: 1}}}
	if err := RecordPruned(context.Background(), depsOver(f, false, ""), run); err != nil {
		t.Fatal(err)
	}
	if f.macs[0] != nil || f.audit[0].Meta["beforeId"] != int64(math.MaxInt64) {
		t.Fatalf("%+v %+v", f.macs, f.audit)
	}
	f.err = errStore
	if err := RecordPruned(context.Background(), depsOver(f, false, ""), run); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

// prunedLog seals records 1..n (at Unix 1..n) under "fp" at Unix 100 and records one retention
// run at Unix 200 that removed ids below n+1 older than Unix 50.
func prunedLog(t *testing.T, n int64) (*fakeLog, Deps) {
	t.Helper()
	f := &fakeLog{}
	for id := int64(1); id <= n; id++ {
		f.add(id)
	}
	d := depsOver(f, true, "fp")
	d.Clock = fixedAt(time.Unix(100, 0))
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	f.audit = nil
	if err := RecordPruned(context.Background(), d, PrunedRun{RunAt: time.Unix(200, 0), BeforeID: n + 1, Items: []PrunedItem{{Prefix: "x", Cutoff: time.Unix(50, 0), Deleted: 1}}}); err != nil {
		t.Fatal(err)
	}
	f.audit = nil
	d.Clock = depsOver(f, true, "fp").Clock
	return f, d
}

func TestChainPrune(t *testing.T) {
	ctx := context.Background()
	f, d := prunedLog(t, 5)
	// Without retention nothing is pruned, even a gone record's row.
	f.remove(1, 2)
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 || len(f.chain) != 5 {
		t.Fatalf("%d %v", n, err)
	}
	// Records at Unix 1..5 are far older than any cutoff: the gone prefix 1, 2 goes; 4 is gone
	// too but 3 is still there.
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	f.remove(4)
	n, err := chainPrune(ctx, d, 2)
	if err != nil || n != 2 || len(f.chain) != 3 || f.anchor == nil || f.anchor.Seq != 2 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	// The anchor is authenticated with the key in force.
	if !domain.MACMatches(testMAC{}, domain.CanonicalAnchor(2, f.anchor.Hash), f.anchorMAC) {
		t.Fatal("anchor MAC")
	}
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	// Rows newer than the cutoff stay.
	f.remove(3)
	d.Clock = fixedAt(time.Unix(4, 0).AddDate(0, 0, 31))
	if n, err := ChainPrune(ctx, d); err != nil || n != 1 || f.anchor.Seq != 3 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	f.failOn = "snapshot"
	if _, err := ChainPrune(ctx, d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

// The chain prune also stays at or below the lowest position of every configured sink: chain rows
// a configured sink has not passed are never dropped.
func TestChainPruneStaysBelowEveryConfiguredSink(t *testing.T) {
	ctx := context.Background()
	f, d := prunedLog(t, 5)
	f.remove(1, 2, 3, 4)
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	d.Sinks, d.Configured, d.ExportFromStart = f, []string{"stdout", "webhook"}, true
	// Both sinks start at the anchor (nothing sent): nothing may go.
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 || len(f.chain) != 5 {
		t.Fatalf("%d %v %d", n, err, len(f.chain))
	}
	// The faster sink is at 4, the slower at 2: the anchor stops at 2.
	f.sinks["stdout"].position, f.sinks["webhook"].position = 4, 2
	if n, err := ChainPrune(ctx, d); err != nil || n != 2 || f.anchor == nil || f.anchor.Seq != 2 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	// A sink that is not configured any more holds nothing back.
	d.Configured = []string{"stdout"}
	if n, err := ChainPrune(ctx, d); err != nil || n != 2 || f.anchor.Seq != 4 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	// A failing store is the answer.
	f.sinkFail = "ensure"
	if _, err := ChainPrune(ctx, d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

// The chain prune moves the anchor only over rows it verified as verify-audit does: a record gone
// without a recorded run covering it, or a chain row whose metadata was edited, stops it before it
// moves anything (ErrChainDoesNotVerify).
func TestChainPruneMovesOnlyOverVerifiedRows(t *testing.T) {
	ctx := context.Background()
	for name, attack := range map[string]func(*fakeLog){
		"no recorded run": func(f *fakeLog) {
			f.prunings, f.macs = nil, nil
		},
		"a row moved back in time": func(f *fakeLog) {
			f.chain[1].Record.At = time.Unix(0, 0)
		},
		"a forged anchor": func(f *fakeLog) {
			f.anchor, f.anchorMAC = &domain.Sealed{Seq: 1, Hash: f.chain[0].Hash}, []byte("x")
			f.chain = f.chain[1:]
		},
	} {
		f, d := prunedLog(t, 3)
		d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
		f.remove(1, 2)
		attack(f)
		anchor := f.anchor
		if n, err := ChainPrune(ctx, d); !errors.Is(err, ErrChainDoesNotVerify) || n != 0 || f.anchor != anchor {
			t.Errorf("%s: %d %v", name, n, err)
		}
	}
	// A row in a segment whose key is not held stops it there (PruneStoppedError naming the
	// segment); without any key nothing is done.
	f, d := prunedLog(t, 2)
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	f.remove(1)
	d.MAC, d.KeyFingerprint = newMAC{}, "k2"
	var stopped PruneStoppedError
	if n, err := ChainPrune(ctx, d); !errors.As(err, &stopped) || stopped.FromSeq != 1 || n != 0 || f.anchor != nil {
		t.Fatalf("%d %v", n, err)
	}
	if stopped.Error() != "audit export: chain pruning stopped at segment 1: its key is not configured" {
		t.Fatal(stopped.Error())
	}
	// With the earlier key as the previous one it goes on, and signs the anchor with the new key.
	d.Previous, d.PreviousFingerprint = testMAC{}, "fp"
	if n, err := ChainPrune(ctx, d); err != nil || n != 1 || f.anchor == nil ||
		!domain.MACMatches(newMAC{}, domain.CanonicalAnchor(1, f.anchor.Hash), f.anchorMAC) {
		t.Fatalf("%d %v", n, err)
	}
	// An anchor no held key verifies: nothing moves, stopped at the anchor's segment.
	f.remove(2)
	d.Previous = nil
	f.anchorMAC = domain.KeyedMAC(otherKeyMAC{}, domain.CanonicalAnchor(1, f.anchor.Hash))
	if n, err := ChainPrune(ctx, d); !errors.As(err, &stopped) || stopped.FromSeq != 1 || n != 0 || f.anchor.Seq != 1 {
		t.Fatalf("%d %v", n, err)
	}
	d.MAC = nil
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 || f.anchor.Seq != 1 {
		t.Fatalf("%d %v", n, err)
	}
}

// A chain whose oldest segment was sealed without a key: the prune can vouch for none of its rows,
// so it stops there and says so (PruneStoppedError, Unkeyed), as for a key that is not held.
func TestPruneStopsAtUnkeyed(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	f.add(1, 2)
	unkeyed := depsOver(f, false, "")
	unkeyed.Clock = fixedAt(time.Unix(100, 0))
	if _, err := SealPass(ctx, unkeyed); err != nil {
		t.Fatal(err)
	}
	d := depsOver(f, true, "fp")
	d.Clock = fixedAt(time.Unix(100, 0))
	f.add(3)
	if _, err := SealPass(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := RecordPruned(ctx, d, PrunedRun{RunAt: time.Unix(200, 0), BeforeID: 4, Items: []PrunedItem{{Prefix: "x", Cutoff: time.Unix(50, 0), Deleted: 1}}}); err != nil {
		t.Fatal(err)
	}
	f.remove(1)
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	d.Clock = depsOver(f, true, "fp").Clock
	var stopped PruneStoppedError
	if n, err := ChainPrune(ctx, d); !errors.As(err, &stopped) || stopped.FromSeq != 1 || !stopped.Unkeyed || n != 0 || f.anchor != nil {
		t.Fatalf("%d %v", n, err)
	}
	if stopped.Error() != "audit export: chain pruning stopped at segment 1: it was sealed without a key" {
		t.Fatal(stopped.Error())
	}
}

// otherKeyMAC is a key nobody holds.
type otherKeyMAC struct{}

func (otherKeyMAC) Sum(prev, data []byte) []byte {
	return append(append([]byte("nobody:"), prev...), data...)
}

// A forged segment with a foreign fingerprint, placed above the head, and a forged pruning it would
// judge (re-review, Critical B): the prune never takes that pruning, so it moves nothing over the
// records it would excuse.
func TestChainPruneTakesNoPruningAForeignSegmentJudged(t *testing.T) {
	f, d := prunedLog(t, 3)
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	f.prunings, f.macs = nil, nil
	f.remove(1, 2)
	f.segments = append(f.segments, fakeSegment{id: 9, fromSeq: 50, fingerprint: sp("x"), createdAt: time.Unix(150, 0)})
	f.prunings = []domain.PruningRecord{{Prefix: "", Cutoff: time.Unix(50, 0), BeforeID: 4, Deleted: 2, RunAt: time.Unix(200, 0)}}
	f.macs = [][]byte{[]byte("junk")}
	var stopped PruneStoppedError
	if n, err := ChainPrune(context.Background(), d); !errors.As(err, &stopped) || stopped.FromSeq != 50 || n != 0 || f.anchor != nil {
		t.Fatalf("%d %v", n, err)
	}
	// verify-audit fails it: the foreign segment took the pruning unverified.
	if r, _ := verifyOver(t, f, map[string]domain.MAC{"fp": testMAC{}}); !r.Failed() {
		t.Fatalf("%+v", r)
	}
}

type dropFails struct{ *fakeLog }

func (dropFails) DropThrough(context.Context, int64, []byte, []byte) error { return errStore }

func TestChainPruneDropFails(t *testing.T) {
	f, d := prunedLog(t, 1)
	f.remove(1)
	d.Chain = dropFails{f}
	d.RestDays = 1
	if _, err := ChainPrune(context.Background(), d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

func sp(v string) *string { return &v }

// With the feature off at start (a lapsed licence), a run is still recorded once a chain exists,
// so verify-audit excuses what it deleted; an install that never sealed records nothing.
func TestRecordPrunedIfChained(t *testing.T) {
	run := PrunedRun{RunAt: time.Unix(10, 0), BeforeID: math.MaxInt64, Items: []PrunedItem{{Cutoff: time.Unix(1, 0), Deleted: 2}}}
	f := &fakeLog{}
	if err := RecordPrunedIfChained(context.Background(), depsOver(f, true, "fp"), run); err != nil || len(f.prunings) != 0 || len(f.audit) != 0 {
		t.Fatalf("no chain: %v %+v %+v", err, f.prunings, f.audit)
	}
	f = sealedLog(t, 3)
	if err := RecordPrunedIfChained(context.Background(), depsOver(f, true, "fp"), run); err != nil || len(f.prunings) != 1 || f.macs[0] == nil {
		t.Fatalf("chained: %v %+v", err, f.prunings)
	}
	f = sealedLog(t, 3)
	if err := RecordPrunedIfChained(context.Background(), depsOver(f, false, ""), run); err != nil || len(f.prunings) != 1 || f.macs[0] != nil {
		t.Fatalf("chained, no key: %v %+v", err, f.macs)
	}
	f.err = errStore
	if err := RecordPrunedIfChained(context.Background(), depsOver(f, false, ""), run); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}
