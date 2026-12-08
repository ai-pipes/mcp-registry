// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"encoding/json"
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
	// Without the segment's key the pruning is used unverified; the segment fails the run.
	r, _ = verifyOver(t, f, nil)
	if len(r.Problems) != 0 || r.Pruned != 1 || !r.Failed() || r.Segments[0].Check != domain.SegmentKeyNotGiven {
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
	publishAudit(f) // the audit.chain_segment records, not sealed yet
	// Only the new key: the old segment and the unkeyed one are not verified: the run fails.
	r, _ := verifyOver(t, f, map[string]domain.MAC{"k2": newMAC{}})
	want := []SegmentStatus{{1, domain.SegmentKeyNotGiven}, {3, domain.SegmentVerified}, {5, domain.SegmentNoHash}}
	if !slices.Equal(r.Segments, want) || r.Sealed != 5 || r.Verified != 2 || slices.Contains(kinds(r), "changed_segment") || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// Both keys: all keyed records verify; the unkeyed stretch still fails the run.
	r, _ = verifyOver(t, f, map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}})
	if r.Verified != 4 || r.Segments[0].Check != domain.SegmentVerified || r.Failures != 0 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// Without their announcements, the later segments are changed.
	f.records = slices.DeleteFunc(f.records, func(x domain.Record) bool { return x.Action == ActionChainSegment })
	r, _ = verifyOver(t, f, map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}})
	if !slices.Equal(r.Problems[:2], []Problem{{Kind: ProblemChangedSegment, Seq: 3}, {Kind: ProblemChangedSegment, Seq: 5}}) {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyStartsFromTheAnchor(t *testing.T) {
	f := sealedLog(t, 1, 2, 3, 4)
	f.remove(1, 2)
	f.anchor = &domain.Sealed{Seq: 2, Hash: f.chain[1].Hash}
	f.anchorMAC = domain.KeyedMAC(testMAC{}, domain.CanonicalAnchor(2, f.anchor.Hash))
	f.chain = f.chain[2:]
	r, _ := verifyOver(t, f, k1)
	if r.Sealed != 2 || r.Verified != 2 || len(r.Problems) != 0 || !slices.Equal(r.Segments, []SegmentStatus{{1, domain.SegmentVerified}}) {
		t.Fatalf("%+v", r)
	}
	// Without the key the anchor is taken unverified and its segment fails the run.
	if r, _ := verifyOver(t, f, nil); len(r.Problems) != 0 || !r.Failed() || r.Segments[0].Check != domain.SegmentKeyNotGiven {
		t.Fatalf("%+v", r)
	}
	// An anchor whose hash was changed is changed, and the next record cannot be checked.
	f.anchor.Hash = []byte("x")
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedAnchor}}) || r.Verified != 1 {
		t.Fatalf("%+v", r)
	}
	f.anchor.Hash, f.anchorMAC = f.chain[0].Hash, nil
	if r, _ := verifyOver(t, f, k1); !slices.Contains(kinds(r), "changed_anchor") {
		t.Fatalf("%+v", r)
	}
	// An anchor outside every segment.
	f.anchor.Seq = 0
	f.anchor = &domain.Sealed{Seq: 2}
	f.segments[0].fromSeq = 3
	if r, _ := verifyOver(t, f, k1); !slices.Contains(kinds(r), "changed_anchor") {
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
	want := []Problem{{Kind: ProblemChanged, Seq: 1, AuditID: 1}, {Kind: ProblemChanged, Seq: 2, AuditID: 2}, {Kind: ProblemChainBroken, Seq: 3}}
	if r.Sealed != 2 || r.Verified != 0 || len(r.Segments) != 0 || !slices.Equal(r.Problems, want) || !r.Failed() {
		t.Fatalf("%+v", r)
	}
}

func TestVerifyFailures(t *testing.T) {
	for _, call := range []string{"snapshot", "anchor", "head", "segments", "prunings", "chain", "unsealed"} {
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

// publishAudit commits the audit records the fake chain store wrote as journal records (with
// their meta as text), as the real store's audit insert does.
func publishAudit(f *fakeLog) {
	var next int64
	for _, r := range f.records {
		next = max(next, r.ID)
	}
	for _, e := range f.audit {
		next++
		meta, _ := json.Marshal(e.Meta)
		f.records = append(f.records, domain.Record{ID: next, At: time.Unix(next, 0).UTC(), Action: e.Action, MetaText: string(meta)})
	}
	f.audit = nil
}

// A chain row's own metadata is authenticated: a gone record whose row was moved back in time is
// deleted, never pruned; a changed action on a present record is changed.
func TestVerifyAuthenticatesTheRowMetadata(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.remove(2)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(100, 0), Prefix: "x", Cutoff: time.Unix(1, 0), BeforeID: 3, Deleted: 1})
	f.macs = append(f.macs, domain.PruningMAC(testMAC{}, f.prunings[0]))
	f.chain[1].Record.At = time.Unix(0, 0) // the attacker's: now inside the run's cutoff
	r, _ := verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemDeleted, Seq: 2, AuditID: 2}}) || r.Pruned != 0 {
		t.Fatalf("%+v", r)
	}
	f = sealedLog(t, 1, 2)
	f.chain[0].Record.Action = "y"
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 1, AuditID: 1}}) || r.Verified != 1 {
		t.Fatalf("%+v", r)
	}
}

// A segment row that its key did not write is changed; downgrading one (no key, an unknown key)
// fails the run by its segment line.
func TestVerifyJudgesTheSegments(t *testing.T) {
	f := &fakeLog{}
	f.add(1)
	ctx := context.Background()
	if _, err := SealPass(ctx, depsOver(f, true, "k1")); err != nil {
		t.Fatal(err)
	}
	f.add(2)
	d := depsOver(f, true, "k2")
	d.MAC = newMAC{}
	if _, err := SealPass(ctx, d); err != nil {
		t.Fatal(err)
	}
	publishAudit(f)
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	if r, _ := verifyOver(t, f, both); r.Failed() {
		t.Fatalf("%+v", r)
	}
	f.segments[1].mac = []byte("x")
	if r, _ := verifyOver(t, f, both); r.Failures != 1 || r.Problems[0] != (Problem{Kind: ProblemChangedSegment, Seq: 2}) {
		t.Fatalf("%+v", r)
	}
	f.segments[1].mac = nil
	f.segments[1].fingerprint = nil
	if r, _ := verifyOver(t, f, both); !r.Failed() || r.Segments[1].Check != domain.SegmentNoHash {
		t.Fatalf("%+v", r)
	}
	other := "k9"
	f.segments[1].fingerprint = &other
	if r, _ := verifyOver(t, f, both); !r.Failed() || r.Segments[1].Check != domain.SegmentKeyNotGiven {
		t.Fatalf("%+v", r)
	}
}

// The state's head must be the chain's end: a replayed older head, a changed hash or MAC, are a
// broken chain after the last row.
func TestVerifyChecksTheHead(t *testing.T) {
	for name, change := range map[string]func(*fakeLog){
		"older seq":  func(f *fakeLog) { f.head.Seq = 2 },
		"other hash": func(f *fakeLog) { f.head.Hash = []byte("x") },
		"no MAC":     func(f *fakeLog) { f.headMAC = nil },
	} {
		f := sealedLog(t, 1, 2, 3)
		change(f)
		if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChainBroken, Seq: 4}}) {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// A chain row the prune left at the anchor must agree with it.
func TestVerifyARowAtTheAnchor(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.anchor = &domain.Sealed{Seq: 1, Hash: f.chain[0].Hash}
	f.anchorMAC = domain.KeyedMAC(testMAC{}, domain.CanonicalAnchor(1, f.anchor.Hash))
	if r, _ := verifyOver(t, f, k1); r.Failed() || r.Sealed != 2 {
		t.Fatalf("%+v", r)
	}
	f.chain[0].Hash = []byte("other")
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChainBroken, Seq: 1}}) {
		t.Fatalf("%+v", r)
	}
	f.failOn = "chain"
	if _, err := Verify(context.Background(), Deps{Verify: f, Journal: f, Audit: &fakeAudit{}}, k1); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

// An unkeyed segment after a keyed one must be announced; one announced by a record retention
// removed is taken.
func TestVerifyAnUnkeyedSegmentAfterAKeyedOne(t *testing.T) {
	f := sealedLog(t, 1)
	f.add(2)
	if _, err := SealPass(context.Background(), depsOver(f, false, "")); err != nil {
		t.Fatal(err)
	}
	f.audit = nil
	r, _ := verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedSegment, Seq: 2}}) {
		t.Fatalf("%+v", r)
	}
	// A keyed segment announced by an authenticated audit.chain_segment row sealed after its
	// start, whose record retention removed.
	f = sealedLog(t, 1)
	f.add(2)
	f.segmentAt = time.Unix(200, 0)
	d := depsOver(f, true, "k2")
	d.MAC = newMAC{}
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	row := &f.chain[1]
	row.Record.Action = ActionChainSegment
	row.RowMAC = domain.KeyedMAC(newMAC{}, domain.CanonicalRow(2, 2, row.Record.At, ActionChainSegment, row.Hash))
	f.remove(2)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(300, 0), Prefix: "audit.", Cutoff: time.Unix(50, 0), BeforeID: 3, Deleted: 1})
	f.macs = append(f.macs, domain.PruningMAC(newMAC{}, f.prunings[0]))
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	r, _ = verifyOver(t, f, both)
	if r.Failed() || r.Pruned != 1 {
		t.Fatalf("%+v", r)
	}
}
