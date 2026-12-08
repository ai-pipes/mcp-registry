// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"time"
)

// LastRow is the chain row with the largest seq, as the sealer reads it before it appends.
type LastRow struct {
	Seq, AuditID int64
	At           time.Time
	Action       string
	Hash         []byte
	SealedAt     time.Time
	RowMAC       []byte
	SegmentID    int64
}

// HeadView is what the sealer reads before it appends: the state row (Seq, Hash, MAC = head_mac)
// with its segment (nil before the first seal), the last chain row (nil when there is none), the
// anchor, and whether any segment exists and whether any is keyed.
type HeadView struct {
	Seq        int64
	Hash       []byte
	MAC        []byte
	Segment    *Segment
	Last       *LastRow
	AnchorSeq  int64
	AnchorHash []byte
	AnchorMAC  []byte
	AnySegment bool
	AnyKeyed   bool
}

// HeadVerdict is the sealer's judgement of a head.
type HeadVerdict int

// A head the sealer may append after; one that does not verify; one whose segment was sealed with
// a key it does not hold (it cannot tell a rotated-out key from a forged fingerprint).
const (
	HeadTrusted HeadVerdict = iota
	HeadUnverified
	HeadKeyNotHeld
)

// Judge decides whether the sealer, holding keys (by fingerprint), may append after this head; it
// never vouches for what no held key verifies:
//
//   - an empty state only while the chain was never started (no row, segment or anchor);
//   - the state must be the last chain row (seq, hash, segment, the segment starting at or before
//     it), or, every row pruned, the anchor (seq, hash), whose MAC a held key verifies;
//   - a keyed head segment needs its key held (else HeadKeyNotHeld), its seg_mac, the head_mac and
//     the last row's row_mac verified under it;
//   - an unkeyed head segment only while no segment is keyed.
func (h HeadView) Judge(keys map[string]MAC) HeadVerdict {
	if h.Seq == 0 {
		if h.Last == nil && h.AnchorSeq == 0 && h.Segment == nil && !h.AnySegment {
			return HeadTrusted
		}
		return HeadUnverified
	}
	s := h.Segment
	if s == nil || !h.shapeHolds() {
		return HeadUnverified
	}
	if s.Fingerprint == nil {
		if h.AnyKeyed {
			return HeadUnverified
		}
		return HeadTrusted
	}
	m := keys[*s.Fingerprint]
	switch {
	case m == nil:
		return HeadKeyNotHeld
	case !SegmentAuthentic(*s, m), !MACMatches(m, CanonicalHead(h.Seq, h.Hash), h.MAC):
		return HeadUnverified
	case h.Last != nil:
		l := h.Last
		if MACMatches(m, CanonicalRow(l.Seq, l.AuditID, l.At, l.Action, l.Hash, l.SealedAt), l.RowMAC) {
			return HeadTrusted
		}
		return HeadUnverified
	}
	for _, k := range keys {
		if MACMatches(k, CanonicalAnchor(h.AnchorSeq, h.AnchorHash), h.AnchorMAC) {
			return HeadTrusted
		}
	}
	return HeadUnverified
}

// shapeHolds says whether the state is the chain's end: the last row, or with no row the anchor,
// inside the state's segment.
func (h HeadView) shapeHolds() bool {
	if h.Last == nil {
		return h.AnchorSeq == h.Seq && bytes.Equal(h.AnchorHash, h.Hash) && h.Segment.FromSeq <= h.Seq
	}
	l := h.Last
	return l.Seq == h.Seq && bytes.Equal(l.Hash, h.Hash) && l.SegmentID == h.Segment.ID && h.Segment.FromSeq <= l.Seq
}

// Chained says a chain exists: a segment, a sealed state, a chain row or an anchor. Once it does, a
// retention run must be recorded even while the feature is off, or verify-audit would judge its
// deletions as tampering.
func (h HeadView) Chained() bool {
	return h.AnySegment || h.Seq > 0 || h.Last != nil || h.AnchorSeq > 0
}
