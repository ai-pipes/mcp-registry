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

// sealedLog is a fake log with ids sealed under the key "k1" (testMAC) at time.Unix(60, 0).
func sealedLog(t *testing.T, ids ...int64) *fakeLog {
	t.Helper()
	f := &fakeLog{}
	f.add(ids...)
	pass(t, f, testMAC{}, "k1", 60)
	return f
}

// passUnkeyed runs one pass without a key as a sealer from before the head check did: it continues
// after a keyed segment (the stretch verify-audit must report).
func passUnkeyed(t *testing.T, f *fakeLog, at int64) {
	t.Helper()
	d := depsOver(f, false, "")
	d.Clock = fixedAt(time.Unix(at, 0))
	recs, err := f.Unsealed(context.Background(), SealWindow, SealMargin, SealBatch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Append(context.Background(), recs, func(h Head, fresh []domain.Record) (Plan, error) {
		h.AnyKeyed = false
		if h.Segment != nil && h.Segment.Fingerprint != nil {
			d.PreviousFingerprint = *h.Segment.Fingerprint
			d.Previous = testKeys[d.PreviousFingerprint]
		}
		return d.plan(h, fresh)
	}); err != nil {
		t.Fatal(err)
	}
}

// pass runs one sealing pass with the key m (fingerprint fp; nil: none) at time.Unix(at, 0).
func pass(t *testing.T, f *fakeLog, m domain.MAC, fp string, at int64) {
	t.Helper()
	d := depsOver(f, m != nil, fp)
	d.MAC = m
	d.Clock = fixedAt(time.Unix(at, 0))
	// A rotation is configured with the head's key as the previous one.
	if h := f.view(); m != nil && h.Segment != nil && h.Segment.Fingerprint != nil && *h.Segment.Fingerprint != fp {
		d.PreviousFingerprint = *h.Segment.Fingerprint
		d.Previous = testKeys[d.PreviousFingerprint]
	}
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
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
	pass(t, f, testMAC{}, "k1", 10)
	publishAudit(f) // audit.chain_started, id 3
	f.add(4)
	pass(t, f, newMAC{}, "k2", 20) // seq 3, 4: a segment from 3
	publishAudit(f)                // its audit.chain_segment, id 5
	pass(t, f, newMAC{}, "k2", 25) // seq 5: the announcement sealed
	f.add(6)
	passUnkeyed(t, f, 30) // seq 6: an unkeyed segment from 6
	publishAudit(f)
	passUnkeyed(t, f, 35) // seq 7: its announcement
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	// Both keys: every keyed record verifies; the unkeyed segment after a keyed one is changed.
	r, _ := verifyOver(t, f, both)
	want := []SegmentStatus{{1, domain.SegmentVerified}, {3, domain.SegmentVerified}, {6, domain.SegmentNoHash}}
	if !slices.Equal(r.Segments, want) || r.Sealed != 7 || r.Verified != 5 ||
		!slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedSegment, Seq: 6}}) || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	// Only the new key: the old segment is not verified, the announcement of 3 still is.
	r, _ = verifyOver(t, f, map[string]domain.MAC{"k2": newMAC{}})
	if r.Segments[0].Check != domain.SegmentKeyNotGiven || !slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedSegment, Seq: 6}}) {
		t.Fatalf("%+v", r)
	}
	// Only the old key: the announcement of 3 cannot be authenticated.
	r, _ = verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedSegment, Seq: 3}, {Kind: ProblemChangedSegment, Seq: 6}}) {
		t.Fatalf("%+v", r)
	}
}

// An announcement counts only once sealed and verified: an unsealed audit.chain_segment record
// announces nothing.
func TestVerifyCountsOnlyAuthenticatedAnnouncements(t *testing.T) {
	f := &fakeLog{}
	f.add(1)
	pass(t, f, testMAC{}, "k1", 10)
	f.add(2)
	pass(t, f, newMAC{}, "k2", 20)
	f.audit = nil
	f.add(3)
	f.records[2].Action, f.records[2].MetaText = ActionChainSegment, `{"fromSeq":2}`
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	if r, _ := verifyOver(t, f, both); !slices.Contains(kinds(r), "changed_segment") {
		t.Fatalf("%+v", r)
	}
	pass(t, f, newMAC{}, "k2", 30)
	if r, _ := verifyOver(t, f, both); r.Failed() {
		t.Fatalf("%+v", r)
	}
}

// A pruning taken without a verified MAC lists the segment that took it as not verified, even one
// wholly behind the anchor; an unkeyed segment takes none once a keyed one exists.
func TestVerifyListsTheSegmentThatTookAPruning(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2)
	pass(t, f, testMAC{}, "k1", 10)
	f.audit = nil
	f.add(3, 4)
	pass(t, f, newMAC{}, "k2", 20)
	publishAudit(f)
	pass(t, f, newMAC{}, "k2", 30)
	f.anchor = &domain.Sealed{Seq: 2, Hash: f.chain[1].Hash}
	f.anchorMAC = domain.KeyedMAC(newMAC{}, domain.CanonicalAnchor(2, f.anchor.Hash))
	f.chain = f.chain[2:]
	f.remove(1, 2)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(15, 0), Prefix: "x", Cutoff: time.Unix(5, 0), BeforeID: 4, Deleted: 1})
	f.macs = append(f.macs, []byte("forged"))
	r, _ := verifyOver(t, f, map[string]domain.MAC{"k2": newMAC{}})
	want := []SegmentStatus{{1, domain.SegmentKeyNotGiven}, {3, domain.SegmentVerified}}
	if !slices.Equal(r.Segments, want) || len(r.Problems) != 0 || !r.Failed() {
		t.Fatalf("%+v", r)
	}
	if r, _ := verifyOver(t, f, map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}); !slices.Equal(kinds(r), []string{"changed_pruning"}) {
		t.Fatalf("%+v", r)
	}

	f = &fakeLog{}
	f.add(1)
	pass(t, f, nil, "", 10)
	f.audit = nil
	f.add(2)
	pass(t, f, testMAC{}, "k1", 20)
	publishAudit(f)
	pass(t, f, testMAC{}, "k1", 30)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(15, 0), Prefix: "x", Cutoff: time.Unix(1, 0), BeforeID: 2})
	f.macs = append(f.macs, nil)
	if r, _ := verifyOver(t, f, k1); !slices.Contains(kinds(r), "changed_pruning") {
		t.Fatalf("%+v", r)
	}
	// Nor the anchor without a MAC.
	f.anchor = &domain.Sealed{Seq: 1}
	f.chain = f.chain[1:]
	if r, _ := verifyOver(t, f, k1); !slices.Contains(kinds(r), "changed_anchor") {
		t.Fatalf("%+v", r)
	}
}

// A run excuses no record sealed after it, whatever its before_id says.
func TestVerifyCapsAPruningByWhatWasSealedBeforeIt(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.remove(2)
	add := func(runAt int64) {
		p := domain.PruningRecord{RunAt: time.Unix(runAt, 0), Prefix: "x", Cutoff: time.Unix(10, 0), BeforeID: 100, Deleted: 1}
		f.prunings, f.macs = []domain.PruningRecord{p}, [][]byte{domain.PruningMAC(testMAC{}, p)}
	}
	add(30) // before the seal at 60
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemDeleted, Seq: 2, AuditID: 2}}) {
		t.Fatalf("%+v", r)
	}
	add(100)
	if r, _ := verifyOver(t, f, k1); r.Failed() || r.Pruned != 1 {
		t.Fatalf("%+v", r)
	}
	// The cap counts only rows whose metadata verified: a row whose seal time was moved back is
	// changed and raises nothing.
	add(40)
	f.chain[2].SealedAt = time.Unix(30, 0)
	r, _ := verifyOver(t, f, k1)
	want := []Problem{{Kind: ProblemDeleted, Seq: 2, AuditID: 2}, {Kind: ProblemChanged, Seq: 3, AuditID: 3}}
	if !slices.Equal(r.Problems, want) {
		t.Fatalf("%+v", r)
	}
}

func TestPruningCaps(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.chain[2].SealedAt = time.Unix(90, 0) // changed: not counted
	f.chain[1].SealedAt = time.Unix(80, 0)
	f.chain[1].RowMAC = domain.KeyedMAC(testMAC{}, domain.CanonicalRow(2, 2, f.chain[1].Record.At, "x", f.chain[1].Hash, f.chain[1].SealedAt))
	w := &walk{r: &Report{}, keys: k1, segs: mustSegments(t, f), runs: []domain.PruningRun{
		{At: time.Unix(70, 0), BeforeID: 100}, {At: time.Unix(85, 0), BeforeID: 100}, {At: time.Unix(95, 0), BeforeID: 2},
	}}
	if err := w.capRuns(context.Background(), f, 2); err != nil {
		t.Fatal(err)
	}
	if w.runs[0].BeforeID != 2 || w.runs[1].BeforeID != 3 || w.runs[2].BeforeID != 2 {
		t.Fatalf("%+v", w.runs)
	}
	f.failOn = "chain"
	if err := w.capRuns(context.Background(), f, 2); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

func mustSegments(t *testing.T, f *fakeLog) []domain.Segment {
	t.Helper()
	segs, err := f.Segments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return segs
}

// A missing record sealed after a run is not that run's: deleted, even when the id cap would let
// the run cover it (a later id was sealed before the run).
func TestVerifyARecordSealedAfterTheRun(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 3)
	pass(t, f, testMAC{}, "k1", 50)
	f.audit = nil
	f.add(2) // committed late, sealed by a later pass
	pass(t, f, testMAC{}, "k1", 60)
	f.remove(2)
	p := domain.PruningRecord{RunAt: time.Unix(59, 0), Prefix: "x", Cutoff: time.Unix(10, 0), BeforeID: 4, Deleted: 1}
	f.prunings, f.macs = []domain.PruningRecord{p}, [][]byte{domain.PruningMAC(testMAC{}, p)}
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemDeleted, Seq: 3, AuditID: 2}}) {
		t.Fatalf("%+v", r)
	}
	// Run at the seal's time or later: pruned.
	p.RunAt = time.Unix(60, 0)
	f.prunings, f.macs = []domain.PruningRecord{p}, [][]byte{domain.PruningMAC(testMAC{}, p)}
	if r, _ := verifyOver(t, f, k1); r.Failed() || r.Pruned != 1 {
		t.Fatalf("%+v", r)
	}
}

// Rows the chain prune left at or behind the anchor are authenticated too.
func TestVerifyRowsBehindTheAnchor(t *testing.T) {
	f := sealedLog(t, 1, 2, 3)
	f.anchor = &domain.Sealed{Seq: 2, Hash: f.chain[1].Hash}
	f.anchorMAC = domain.KeyedMAC(testMAC{}, domain.CanonicalAnchor(2, f.anchor.Hash))
	if r, _ := verifyOver(t, f, k1); r.Failed() || r.Sealed != 1 {
		t.Fatalf("%+v", r)
	}
	f.chain[0].Record.Action = "moved"
	f.segments = append([]fakeSegment(nil), f.segments...)
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 1, AuditID: 1}}) {
		t.Fatalf("%+v", r)
	}
	f.chain[0].Record.Action = "x"
	f.segments[0].fromSeq = 2 // seq 1 outside every segment
	if r, _ := verifyOver(t, f, k1); !slices.Contains(kinds(r), "changed") {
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
	f = sealedLog(t, 1, 2)
	f.chain[0].SealedAt = time.Unix(1, 0)
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 1, AuditID: 1}}) {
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
	pass(t, f, newMAC{}, "k2", 20)
	publishAudit(f)
	pass(t, f, newMAC{}, "k2", 30)
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	if r, _ := verifyOver(t, f, both); r.Failed() {
		t.Fatalf("%+v", r)
	}
	f.segments[1].createdAt = time.Unix(5, 0)
	if r, _ := verifyOver(t, f, both); r.Failures != 1 || r.Problems[0] != (Problem{Kind: ProblemChangedSegment, Seq: 2}) {
		t.Fatalf("%+v", r)
	}
	f.segments[1].createdAt = time.Unix(20, 0)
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
	f.chain[0].Hash = []byte("other") // its row_mac covers the hash too
	if r, _ := verifyOver(t, f, k1); !slices.Equal(r.Problems, []Problem{{Kind: ProblemChanged, Seq: 1, AuditID: 1}, {Kind: ProblemChainBroken, Seq: 1}}) {
		t.Fatalf("%+v", r)
	}
	f.failOn = "chain"
	if _, err := Verify(context.Background(), Deps{Verify: f, Journal: f, Audit: &fakeAudit{}}, k1); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

// An unkeyed segment after a keyed one is changed, announced or not; a keyed one announced by an
// authenticated audit.chain_segment row sealed after its start, whose record retention removed, is
// taken.
func TestVerifyAnnouncementsOfLaterSegments(t *testing.T) {
	f := sealedLog(t, 1)
	f.add(2)
	passUnkeyed(t, f, 70)
	publishAudit(f)
	passUnkeyed(t, f, 80)
	r, _ := verifyOver(t, f, k1)
	if !slices.Equal(r.Problems, []Problem{{Kind: ProblemChangedSegment, Seq: 2}}) {
		t.Fatalf("%+v", r)
	}
	f = sealedLog(t, 1)
	f.add(2)
	pass(t, f, newMAC{}, "k2", 200)
	row := &f.chain[1]
	row.Record.Action = ActionChainSegment
	row.RowMAC = domain.KeyedMAC(newMAC{}, domain.CanonicalRow(2, 2, row.Record.At, ActionChainSegment, row.Hash, row.SealedAt))
	f.remove(2)
	f.prunings = append(f.prunings, domain.PruningRecord{RunAt: time.Unix(300, 0), Prefix: "audit.", Cutoff: time.Unix(50, 0), BeforeID: 3, Deleted: 1})
	f.macs = append(f.macs, domain.PruningMAC(newMAC{}, f.prunings[0]))
	both := map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}}
	r, _ = verifyOver(t, f, both)
	if r.Failed() || r.Pruned != 1 {
		t.Fatalf("%+v", r)
	}
}
