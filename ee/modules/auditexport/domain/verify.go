// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"encoding/json"
	"time"
)

// SegmentCheck is what verification could say about a segment of the chain; the texts are what
// verify-audit prints (stable surface).
type SegmentCheck string

// The states: its key was given, its key was not given, or it was sealed without a key.
const (
	SegmentVerified    SegmentCheck = "verified"
	SegmentKeyNotGiven SegmentCheck = "not verified: key not given"
	SegmentNoHash      SegmentCheck = "not verified: no hash"
)

// Segment is a stretch of the chain sealed with one key (Fingerprint nil: without a key), from
// FromSeq to the next segment's start; CreatedAt is when the sealer opened it; MAC is seg_mac, the
// MAC of CanonicalSegment under the segment's own key (nil for an unkeyed one).
type Segment struct {
	ID          int64
	FromSeq     int64
	Fingerprint *string
	CreatedAt   time.Time
	MAC         []byte
}

// SegmentAuthentic says whether a keyed segment's row is the one its key wrote.
func SegmentAuthentic(s Segment, m MAC) bool {
	return MACMatches(m, CanonicalSegment(s.ID, s.FromSeq, s.Fingerprint, s.CreatedAt), s.MAC)
}

// ChainSegmentFrom reads the fromSeq an audit.chain_segment record's meta names (a positive
// integer); false when it names none.
func ChainSegmentFrom(metaText string) (int64, bool) {
	var m struct {
		FromSeq *int64 `json:"fromSeq"`
	}
	if json.Unmarshal([]byte(metaText), &m) != nil || m.FromSeq == nil || *m.FromSeq < 1 {
		return 0, false
	}
	return *m.FromSeq, true
}

// SegmentCheckOf is what verification says of a segment: unkeyed, keyed and its key given (haveKey), or not.
func SegmentCheckOf(fingerprint *string, haveKey bool) SegmentCheck {
	switch {
	case fingerprint == nil:
		return SegmentNoHash
	case haveKey:
		return SegmentVerified
	default:
		return SegmentKeyNotGiven
	}
}

// SegmentHolding is the index of the segment seq belongs to (segs ordered by FromSeq): the last one
// starting at or before seq; -1 when none does.
func SegmentHolding(segs []Segment, seq int64) int {
	at := -1
	for i, s := range segs {
		if s.FromSeq > seq {
			break
		}
		at = i
	}
	return at
}

// SegmentsAround are the segments whose key may have keyed a pruning recorded at t (segs ordered
// by FromSeq, so by creation): the one in force at t (the last created at or before t) and the
// next, since the sealer opens a new key's segment only at its next pass, which may come after a
// retention run that already used the new key. Before the first segment, the first alone.
func SegmentsAround(segs []Segment, t time.Time) []int {
	if len(segs) == 0 {
		return nil
	}
	in := -1
	for i, s := range segs {
		if s.CreatedAt.After(t) {
			break
		}
		in = i
	}
	if in < 0 {
		return []int{0}
	}
	if in+1 < len(segs) {
		return []int{in, in + 1}
	}
	return []int{in}
}

// PruningJudge is one segment that may have keyed a pruning: Keyed when it was sealed with a key,
// MAC that key when it was given (nil when not).
type PruningJudge struct {
	Keyed bool
	MAC   MAC
}

// JudgePruning is the judge that accepts a recorded pruning, -1 when none does: never one whose
// cutoff is after its run; else a keyed judge whose key verifies its MAC (preferred), else one
// whose key was not given (unverified: the caller lists that segment as not verified), else, only
// while no segment anywhere was sealed with a key (anyKeyed false), an unkeyed one when it carries
// no MAC. With no judge (no segment) nothing is accepted: a forged pruning excuses nothing.
func JudgePruning(p PruningRecord, mac []byte, judges []PruningJudge, anyKeyed bool) int {
	if p.Cutoff.After(p.RunAt) {
		return -1
	}
	fallback := -1
	for i, j := range judges {
		switch {
		case !j.Keyed:
			if !anyKeyed && mac == nil && fallback < 0 {
				fallback = i
			}
		case j.MAC == nil:
			if fallback < 0 {
				fallback = i
			}
		case mac != nil && bytes.Equal(PruningMAC(j.MAC, p), mac):
			return i
		}
	}
	return fallback
}

// HashMatches says whether stored is the seal of r after prev.
func HashMatches(m MAC, prev []byte, r Record, stored []byte) bool {
	return stored != nil && bytes.Equal(NextHash(m, prev, r), stored)
}

// RunsOf groups recorded prunings into their runs (by RunAt), in the order first seen.
func RunsOf(prs []PruningRecord) []PruningRun {
	var runs []PruningRun
	index := map[int64]int{}
	for _, p := range prs {
		key := p.RunAt.UnixNano()
		i, ok := index[key]
		if !ok {
			runs = append(runs, PruningRun{At: p.RunAt, BeforeID: p.BeforeID})
			i = len(runs) - 1
			index[key] = i
		}
		runs[i].Items = append(runs[i].Items, Pruning{Prefix: p.Prefix, Cutoff: p.Cutoff})
	}
	return runs
}
