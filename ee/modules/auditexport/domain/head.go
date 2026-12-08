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

// HeadView is what the sealer reads before it appends: the state row (Seq, Hash, MAC = head_mac,
// SegmentID and its segment's Fingerprint), the last chain row (nil when there is none), the
// anchor, and whether any segment was sealed with a key.
type HeadView struct {
	Seq         int64
	Hash        []byte
	MAC         []byte
	SegmentID   *int64
	Fingerprint *string
	Last        *LastRow
	AnchorSeq   int64
	AnchorHash  []byte
	AnyKeyed    bool
}

// Trusted says whether the sealer may append after this head (m and fp: its key and fingerprint,
// nil without one), so it never authenticates a head someone else wrote:
//
//   - an empty state only over an empty chain (no row, no anchor, no keyed segment);
//   - else the state must be the last chain row (seq, hash, segment), or, every row pruned, the
//     anchor (seq, hash);
//   - without a key nothing is appended once any segment is keyed (that would only open a stretch
//     verify-audit fails);
//   - a head in the sealer's own key's segment needs its head_mac and the last row's row_mac to
//     verify; an unkeyed head is taken only while no segment anywhere is keyed; a head of another
//     key (a rotated one, which the sealer no longer holds) is judged by the above alone.
func (h HeadView) Trusted(m MAC, fp *string) bool {
	if h.Seq == 0 {
		return h.Last == nil && h.AnchorSeq == 0 && h.SegmentID == nil && !h.AnyKeyed
	}
	if m == nil && h.AnyKeyed {
		return false
	}
	if h.Last == nil {
		if h.AnchorSeq != h.Seq || !bytes.Equal(h.AnchorHash, h.Hash) {
			return false
		}
	} else if h.Last.Seq != h.Seq || !bytes.Equal(h.Last.Hash, h.Hash) || h.SegmentID == nil || *h.SegmentID != h.Last.SegmentID {
		return false
	}
	switch {
	case h.Fingerprint == nil:
		return !h.AnyKeyed
	case m == nil || fp == nil || *fp != *h.Fingerprint:
		return true
	case !MACMatches(m, CanonicalHead(h.Seq, h.Hash), h.MAC):
		return false
	default:
		l := h.Last
		return l == nil || MACMatches(m, CanonicalRow(l.Seq, l.AuditID, l.At, l.Action, l.Hash, l.SealedAt), l.RowMAC)
	}
}
