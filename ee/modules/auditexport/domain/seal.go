// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "time"

// Sealed is one chain entry: the record it seals, its number, its hash, when it was sealed and the
// MAC of its metadata (CanonicalRow; hash and MAC nil in an unkeyed segment).
type Sealed struct {
	Seq      int64
	Record   Record
	Hash     []byte
	SealedAt time.Time
	RowMAC   []byte
}

// Seal numbers recs from seq in the order given (the order the sealer saw them, not their ids) and
// hashes each after its predecessor, starting from prev, all sealed at at; without a key (m nil)
// the hashes are nil.
func Seal(m MAC, prev []byte, seq int64, recs []Record, at time.Time) []Sealed {
	if len(recs) == 0 {
		return nil
	}
	out := make([]Sealed, len(recs))
	for i, r := range recs {
		var h []byte
		if m != nil {
			h = NextHash(m, prev, r)
			prev = h
		}
		n := seq + int64(i)
		out[i] = Sealed{Seq: n, Record: r, Hash: h, SealedAt: at, RowMAC: KeyedMAC(m, CanonicalRow(n, r.ID, r.At, r.Action, h, at))}
	}
	return out
}

// NeedsSegment says whether the next seal opens a segment: on the first seal ever (no segment yet)
// and whenever the configured key's fingerprint (nil = no key) differs from the head segment's.
func NeedsSegment(hasSegment bool, head, current *string) bool {
	if !hasSegment {
		return true
	}
	if head == nil || current == nil {
		return head != current
	}
	return *head != *current
}

// SegmentStart is the predecessor of a segment's first record: every keyed segment chains from
// ZeroHash, so it verifies with its own key alone; an unkeyed one has none.
func SegmentStart(m MAC) []byte {
	if m == nil {
		return nil
	}
	return ZeroHash
}

// HoldBound is the id from which retention must keep every record: the lowest record not sealed
// yet, else one above the newest record (newest 0: an empty log).
func HoldBound(lowestUnsealed *int64, newest int64) int64 {
	if lowestUnsealed != nil {
		return *lowestUnsealed
	}
	return newest + 1
}
