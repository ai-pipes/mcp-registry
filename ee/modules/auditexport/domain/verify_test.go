// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"slices"
	"testing"
	"time"
)

func TestSegmentCheckOf(t *testing.T) {
	if got := SegmentCheckOf(nil, false); got != SegmentNoHash {
		t.Fatal(got)
	}
	if got := SegmentCheckOf(nil, true); got != SegmentNoHash {
		t.Fatal(got)
	}
	if got := SegmentCheckOf(sp("fp"), false); got != SegmentKeyNotGiven {
		t.Fatal(got)
	}
	if got := SegmentCheckOf(sp("fp"), true); got != SegmentVerified {
		t.Fatal(got)
	}
	if SegmentVerified != "verified" || SegmentKeyNotGiven != "not verified: key not given" || SegmentNoHash != "not verified: no hash" {
		t.Fatal("the texts are stable surface")
	}
}

func TestSegmentHolding(t *testing.T) {
	segs := []Segment{{FromSeq: 1}, {FromSeq: 5}, {FromSeq: 9}}
	for seq, want := range map[int64]int{1: 0, 4: 0, 5: 1, 8: 1, 9: 2, 100: 2, 0: -1} {
		if got := SegmentHolding(segs, seq); got != want {
			t.Errorf("seq %d: %d, want %d", seq, got, want)
		}
	}
	if SegmentHolding(nil, 3) != -1 {
		t.Fatal("no segments")
	}
}

func TestSegmentsAroundATime(t *testing.T) {
	t0 := mustTime(t, "2026-01-01T00:00:00Z")
	segs := []Segment{{FromSeq: 1, CreatedAt: t0}, {FromSeq: 5, CreatedAt: t0.Add(time.Hour)}, {FromSeq: 9, CreatedAt: t0.Add(2 * time.Hour)}}
	for _, tc := range []struct {
		at   time.Time
		want []int
	}{
		{t0.Add(-time.Minute), []int{0}},        // before any segment: the first
		{t0, []int{0, 1}},                       // in force and the next
		{t0.Add(90 * time.Minute), []int{1, 2}}, // the middle
		{t0.Add(3 * time.Hour), []int{2}},       // the last
		{t0.Add(time.Hour), []int{1, 2}},        // at a segment's creation
	} {
		if got := SegmentsAround(segs, tc.at); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.at, got, tc.want)
		}
	}
	if SegmentsAround(nil, t0) != nil {
		t.Fatal("no segments")
	}
}

func TestPruningJudge(t *testing.T) {
	p := PruningRecord{RunAt: mustTime(t, "2026-01-01T00:00:00Z"), Prefix: "auth.", Cutoff: mustTime(t, "2025-10-01T00:00:00Z"), BeforeID: 9, Deleted: 3}
	good := PruningMAC(fakeMAC{}, p)
	forged := []byte("forged")
	keyed := PruningJudge{Keyed: true, MAC: fakeMAC{}}
	keyless := PruningJudge{Keyed: true}
	unkeyed := PruningJudge{}
	for _, tc := range []struct {
		name     string
		mac      []byte
		judges   []PruningJudge
		anyKeyed bool
		want     int
	}{
		{"no segment at all", forged, nil, false, -1},
		{"verifies", good, []PruningJudge{keyed}, true, 0},
		{"forged", forged, []PruningJudge{keyed}, true, -1},
		{"no mac under a key", nil, []PruningJudge{keyed}, true, -1},
		{"key not given", forged, []PruningJudge{keyless}, true, 0},
		{"a verifying judge before one whose key was not given", good, []PruningJudge{keyless, keyed}, true, 1},
		{"unkeyed segment, no mac, no keyed segment anywhere", nil, []PruningJudge{unkeyed}, false, 0},
		{"unkeyed segment, no mac, a keyed segment elsewhere", nil, []PruningJudge{unkeyed}, true, -1},
		{"unkeyed segment, a mac", good, []PruningJudge{unkeyed}, false, -1},
		{"the next segment's key verifies", good, []PruningJudge{{Keyed: true, MAC: otherMAC{}}, keyed}, true, 1},
		{"the next segment is unkeyed (key removed)", nil, []PruningJudge{keyed, unkeyed}, true, -1},
		{"neither verifies", forged, []PruningJudge{keyed, unkeyed}, true, -1},
	} {
		if got := JudgePruning(p, tc.mac, tc.judges, tc.anyKeyed); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	// A changed field fails the MAC.
	q := p
	q.Deleted = 4
	if JudgePruning(q, good, []PruningJudge{keyed}, true) >= 0 {
		t.Fatal("a changed pruning verified")
	}
	// A cutoff after the run never happened, whatever the MAC.
	q = p
	q.Cutoff = p.RunAt.Add(time.Second)
	if JudgePruning(q, PruningMAC(fakeMAC{}, q), []PruningJudge{keyed}, true) >= 0 {
		t.Fatal("a cutoff after its run accepted")
	}
}

// A run excuses only records sealed by its time: its BeforeID is capped one above the largest
// audit id sealed at or before it.
func TestPruningRunCapped(t *testing.T) {
	r := PruningRun{BeforeID: 100}
	if r.Capped(9).BeforeID != 10 || r.Capped(500).BeforeID != 100 || r.Capped(0).BeforeID != 1 {
		t.Fatal(r)
	}
}

type otherMAC struct{}

func (otherMAC) Sum(prev, data []byte) []byte {
	return append(append([]byte("other:"), prev...), data...)
}

func TestHashMatches(t *testing.T) {
	r := Record{ID: 1, At: mustTime(t, "2026-01-01T00:00:00Z"), Action: "a"}
	h := NextHash(fakeMAC{}, ZeroHash, r)
	if !HashMatches(fakeMAC{}, ZeroHash, r, h) {
		t.Fatal("the seal")
	}
	if HashMatches(fakeMAC{}, ZeroHash, r, nil) {
		t.Fatal("no hash")
	}
	r.Action = "b"
	if HashMatches(fakeMAC{}, ZeroHash, r, h) {
		t.Fatal("a changed record")
	}
}

func TestRunsOfGroupsByRunTime(t *testing.T) {
	t1 := mustTime(t, "2026-01-01T00:00:00Z")
	t2 := t1.Add(24 * time.Hour)
	runs := RunsOf([]PruningRecord{
		{RunAt: t1, Prefix: "a.", Cutoff: t1, BeforeID: 5},
		{RunAt: t2, Prefix: "", Cutoff: t2, BeforeID: 9},
		{RunAt: t1, Prefix: "", Cutoff: t1, BeforeID: 5},
	})
	if len(runs) != 2 || !runs[0].At.Equal(t1) || len(runs[0].Items) != 2 || runs[0].BeforeID != 5 ||
		!runs[1].At.Equal(t2) || len(runs[1].Items) != 1 || runs[1].BeforeID != 9 {
		t.Fatalf("%+v", runs)
	}
	if RunsOf(nil) != nil {
		t.Fatal("none")
	}
}

func TestSegmentAuthentic(t *testing.T) {
	s := Segment{ID: 2, FromSeq: 5, Fingerprint: sp("fp"), CreatedAt: time.Unix(7, 0)}
	s.MAC = KeyedMAC(fakeMAC{}, CanonicalSegment(2, 5, sp("fp"), time.Unix(7, 0)))
	if !SegmentAuthentic(s, fakeMAC{}) {
		t.Fatal("its own MAC")
	}
	for _, change := range []func(*Segment){
		func(x *Segment) { x.FromSeq = 6 },
		func(x *Segment) { x.ID = 3 },
		func(x *Segment) { x.Fingerprint = sp("other") },
		func(x *Segment) { x.MAC = nil },
		func(x *Segment) { x.CreatedAt = time.Unix(8, 0) },
	} {
		c := s
		change(&c)
		if SegmentAuthentic(c, fakeMAC{}) {
			t.Errorf("%+v verified", c)
		}
	}
}

func TestChainSegmentFrom(t *testing.T) {
	for meta, want := range map[string]int64{`{"fromSeq": 12}`: 12, `{"fromSeq": 3, "x": 1}`: 3} {
		if got, ok := ChainSegmentFrom(meta); !ok || got != want {
			t.Errorf("%s: %d %v", meta, got, ok)
		}
	}
	for _, meta := range []string{``, `[]`, `{"fromSeq": "1"}`, `{"fromSeq": 1.5}`, `{}`, `{"fromSeq": 0}`} {
		if _, ok := ChainSegmentFrom(meta); ok {
			t.Errorf("%s accepted", meta)
		}
	}
}
