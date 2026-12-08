// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// newMAC is another key: its sums differ from testMAC's.
type newMAC struct{}

func (newMAC) Sum(prev, data []byte) []byte {
	return append(append([]byte("new:"), prev...), data...)
}

// sealed is a fake log with ids sealed under the key "k1" (testMAC).
func sealedLog(t *testing.T, ids ...int64) *fakeLog {
	t.Helper()
	f := &fakeLog{}
	f.add(ids...)
	if _, err := SealPass(context.Background(), depsOver(f, true, "k1")); err != nil {
		t.Fatal(err)
	}
	return f
}

func verifyOver(t *testing.T, f *fakeLog, keys map[string]domain.MAC) (Report, *fakeAudit) {
	t.Helper()
	a := &fakeAudit{}
	r, err := Verify(context.Background(), Deps{Verify: f, Journal: f, Audit: a}, keys)
	if err != nil {
		t.Fatal(err)
	}
	return r, a
}

var k1 = map[string]domain.MAC{"k1": testMAC{}}

func kinds(r Report) []string {
	var out []string
	for _, p := range r.Problems {
		out = append(out, string(p.Kind))
	}
	return out
}

func TestVerifyACleanChain(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	r, a := verifyOver(t, f, k1)
	if r.Sealed != 3 || r.Verified != 3 || r.Pruned != 0 || r.Unsealed != 0 || len(r.Problems) != 0 || r.Failed() {
		t.Fatalf("%+v", r)
	}
	if !slices.Equal(r.Segments, []SegmentStatus{{FromSeq: 1, Check: domain.SegmentVerified}}) {
		t.Fatalf("%+v", r.Segments)
	}
	if len(a.entries) != 1 || a.entries[0].Action != ActionVerified {
		t.Fatalf("%+v", a.entries)
	}
	m := a.entries[0].Meta
	if m["sealed"] != int64(3) || m["verified"] != int64(3) || m["pruned"] != int64(0) || m["unsealed"] != int64(0) || m["problems"] != int64(0) {
		t.Fatalf("%+v", m)
	}
}

func TestVerifyFindsAChangedRecord(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.records[1].Action = "edited"
	r, _ := verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 2, AuditID: 2}}) || r.Verified != 2 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// A seal that was removed (null) is changed too.
	f = sealedLog(t, 1, 2)
	f.chain[0].Hash = nil
	if r, _ := verifyOver(t, f, k1); !slices.Equal(kinds(r), []string{"changed"}) {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyJudgesAMissingRecord(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.remove(2)
	r, _ := verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemDeleted, Seq: 2, AuditID: 2}}) || r.Verified != 2 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// A recorded pruning of its prefix covers it.
	d := depsOver(f, true, "k1")
	if err := RecordPruned(context.Background(), d, PrunedRun{RunAt: time.Unix(100, 0), BeforeID: 3, Items: []PrunedItem{{Prefix: "x", Cutoff: time.Unix(50, 0), Deleted: 1}}}); err != nil {
		t.Fatal(err)
	}
	r, _ = verifyOver(t, f, k1)
	if len(r.Problems) != 0 || r.Pruned != 1 || r.Verified != 2 || r.Failed() {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyIgnoresAForgedPruning(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.remove(2)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(100, 0), Prefix: "x", Cutoff: time.Unix(50, 0), BeforeID: 3, Deleted: 1})
	f.macs = append(f.macs, []byte("forged"))
	r, _ := verifyOver(t, f, k1)
	want := []Problem{{Kind: ProblemChangedPruning, PruningID: 1}, {Kind: ProblemDeleted, Seq: 2, AuditID: 2}}
	if !slices.Equal(r.Problems, want) || r.Pruned != 0 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// Without the segment's key the pruning is used unverified.
	r, _ = verifyOver(t, f, nil)
	if len(r.Problems) != 0 || r.Pruned != 1 || r.Failed() {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyFindsABrokenChain(t *testing.T) {
	f := sealedLog(t, 1, 2, 3, 4)
	f.chain = slices.Delete(f.chain, 1, 2) // seq 2
	r, _ := verifyOver(t, f, k1)
	// seq 3 cannot be checked (its predecessor is gone); seq 4 is; record 2 lost its seal.
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChainBroken, Seq: 2}, {Kind: ProblemUnsealed, AuditID: 2}}) || r.Sealed != 3 || r.Verified != 2 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// The tail cut off: the head says seq 4.
	f = sealedLog(t, 1, 2, 3, 4)
	f.chain = f.chain[:3]
	r, _ = verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChainBroken, Seq: 4}, {Kind: ProblemUnsealed, AuditID: 4}}) {
		t.Fatalf("%+v", r)
	}
	// The start cut off (no anchor).
	f = sealedLog(t, 1, 2, 3)
	f.chain = f.chain[1:]
	r, _ = verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChainBroken, Seq: 1}, {Kind: ProblemUnsealed, AuditID: 1}}) || r.Verified != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestVerifySegments(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2)
	ctx := context.Background()
	if _, err := SealPass(ctx, depsOver(f, true, "k1")); err != nil {
		t.Fatal(err)
	}
	f.add(3, 4)
	d := depsOver(f, true, "k2")
	d.MAC = newMAC{}
	if _, err := SealPass(ctx, d); err != nil {
		t.Fatal(err)
	}
	f.add(5)
	if _, err := SealPass(ctx, depsOver(f, false, "")); err != nil {
		t.Fatal(err)
	}
	// Only the new key: the old segment is not verified, nothing fails.
	r, _ := verifyOver(t, f, map[string]domain.MAC{"k2": newMAC{}})
	want := []SegmentStatus{{1, domain.SegmentKeyNotGiven}, {3, domain.SegmentVerified}, {5, domain.SegmentNoHash}}
	if !slices.Equal(r.Segments, want) || r.Sealed != 5 || r.Verified != 2 || len(r.Problems) != 0 || r.Failed() {
		t.Fatalf("%+v", r)
	}
	// Both keys: all keyed records verify.
	r, _ = verifyOver(t, f, map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}})
	if r.Verified != 4 || r.Segments[0].Check != domain.SegmentVerified {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyStartsFromTheAnchor(t *testing.T) {
	f := sealedLog(t, 1, 2, 3, 4)
	f.remove(1, 2)
	f.anchor = &domain.Sealed{Seq: 2, Hash: f.chain[1].Hash}
	f.chain = f.chain[2:]
	r, _ := verifyOver(t, f, k1)
	if r.Sealed != 2 || r.Verified != 2 || len(r.Problems) != 0 || !slices.Equal(r.Segments, []SegmentStatus{{1, domain.SegmentVerified}}) {
		t.Fatalf("%+v", r)
	}
	// An anchor whose hash was changed makes the next record changed.
	f.anchor.Hash = []byte("x")
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 3, AuditID: 3}}) {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyListsUnsealedRecords(t *testing.T) {
	f := sealedLog(t, 1, 2)
	f.add(7)
	r, _ := verifyOver(t, f, k1)
	if r.Unsealed != 1 || !slices.Equal(r.Problems, []Problem{{Kind: ProblemUnsealed, AuditID: 7}}) || r.Failed() {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyCapsTheProblemLines(t *testing.T) {
	f := sealedLog(t, 1)
	for id := int64(2); id <= 160; id++ {
		f.add(id)
	}
	r, a := verifyOver(t, f, k1)
	if r.Unsealed != 159 || len(r.Problems) != MaxProblems || r.More != 59 {
		t.Fatalf("%d %d %d", r.Unsealed, len(r.Problems), r.More)
	}
	if a.entries[0].Meta["problems"] != int64(159) {
		t.Fatalf("%+v", a.entries[0].Meta)
	}
}

func TestVerifyBatchesTheChain(t *testing.T) {
	f := &fakeLog{}
	for id := int64(1); id <= 12; id++ {
		f.add(id)
	}
	if _, err := SealPass(context.Background(), depsOver(f, true, "k1")); err != nil {
		t.Fatal(err)
	}
	r, err := verify(context.Background(), Deps{Verify: f, Journal: f, Audit: &fakeAudit{}}, k1, 5, 4)
	if err != nil || r.Verified != 12 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestVerifyARowOutsideEverySegment(t *testing.T) {
	f := sealedLog(t, 1, 2)
	f.segments = nil
	r, _ := verifyOver(t, f, k1)
	if r.Sealed != 2 || r.Verified != 0 || len(r.Segments) != 0 || r.Failed() {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyFailures(t *testing.T) {
	for _, call := range []string{"snapshot", "anchor", "last", "segments", "prunings", "chain", "unsealed"} {
		f := sealedLog(t, 1, 2)
		f.failOn = call
		a := &fakeAudit{}
		if _, err := Verify(context.Background(), Deps{Verify: f, Journal: f, Audit: a}, k1); !errors.Is(err, errStore) || len(a.entries) != 0 {
			t.Errorf("%s: %v %d", call, err, len(a.entries))
		}
	}
	f := sealedLog(t, 1)
	if _, err := Verify(context.Background(), Deps{Verify: f, Journal: f, Audit: &fakeAudit{err: errStore}}, k1); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}
