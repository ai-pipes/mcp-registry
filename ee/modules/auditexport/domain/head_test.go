// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

var held = map[string]MAC{"fp": fakeMAC{}}

// trustedHead is a head the sealer under fakeMAC ("fp") wrote: seq 7 in segment 2 (from seq 5).
func trustedHead() HeadView {
	hash := []byte("h7")
	at := time.Unix(70, 0)
	seg := &Segment{ID: 2, FromSeq: 5, Fingerprint: sp("fp"), CreatedAt: time.Unix(50, 0)}
	seg.MAC = KeyedMAC(fakeMAC{}, CanonicalSegment(2, 5, seg.Fingerprint, seg.CreatedAt))
	last := &LastRow{Seq: 7, AuditID: 30, At: time.Unix(7, 0), Action: "x", Hash: hash, SealedAt: at, SegmentID: 2}
	last.RowMAC = KeyedMAC(fakeMAC{}, CanonicalRow(7, 30, last.At, "x", hash, at))
	return HeadView{
		Seq: 7, Hash: hash, MAC: KeyedMAC(fakeMAC{}, CanonicalHead(7, hash)),
		Segment: seg, Last: last, AnySegment: true, AnyKeyed: true,
	}
}

func TestHeadJudge(t *testing.T) {
	if (HeadView{}).Judge(held) != HeadTrusted || (HeadView{}).Judge(nil) != HeadTrusted {
		t.Fatal("the very first seal")
	}
	if got := trustedHead().Judge(held); got != HeadTrusted {
		t.Fatalf("the sealer's own head: %v", got)
	}
	for name, change := range map[string]func(*HeadView){
		"empty state over chain rows":   func(h *HeadView) { h.Seq, h.Hash, h.MAC, h.Segment = 0, nil, nil, nil },
		"empty state over an anchor":    func(h *HeadView) { *h = HeadView{AnchorSeq: 3} },
		"empty state over a segment":    func(h *HeadView) { *h = HeadView{AnySegment: true} },
		"no segment":                    func(h *HeadView) { h.Segment = nil },
		"rows cut after the state":      func(h *HeadView) { h.Last = nil },
		"state behind the last row":     func(h *HeadView) { h.Seq = 6 },
		"another hash":                  func(h *HeadView) { h.Hash = []byte("x") },
		"the last row in another":       func(h *HeadView) { h.Last.SegmentID = 1 },
		"a segment after the last row":  func(h *HeadView) { h.Segment.FromSeq = 8 },
		"a head MAC it did not write":   func(h *HeadView) { h.MAC = []byte("x") },
		"the last row's MAC":            func(h *HeadView) { h.Last.RowMAC = nil },
		"the segment's MAC":             func(h *HeadView) { h.Segment.MAC = []byte("x") },
		"the segment's creation moved":  func(h *HeadView) { h.Segment.CreatedAt = time.Unix(1, 0) },
		"an unkeyed head after a keyed": func(h *HeadView) { h.Segment.Fingerprint = nil },
	} {
		h := trustedHead()
		change(&h)
		if got := h.Judge(held); got != HeadUnverified {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A segment whose key the sealer does not hold (a foreign fingerprint, or no key at all) is
	// never trusted, whatever its shape.
	h := trustedHead()
	h.Segment.Fingerprint = sp("x")
	if h.Judge(held) != HeadKeyNotHeld {
		t.Fatal("a foreign fingerprint")
	}
	if trustedHead().Judge(nil) != HeadKeyNotHeld {
		t.Fatal("no key")
	}
	// The previous key verifies a head it sealed.
	if trustedHead().Judge(map[string]MAC{"new": otherMAC{}, "fp": fakeMAC{}}) != HeadTrusted {
		t.Fatal("after a rotation")
	}
	// An unkeyed chain, nothing keyed anywhere.
	h = trustedHead()
	h.Segment.Fingerprint, h.Segment.MAC, h.MAC, h.AnyKeyed, h.Last.RowMAC = nil, nil, nil, false, nil
	if h.Judge(nil) != HeadTrusted || h.Judge(held) != HeadTrusted {
		t.Fatal("unkeyed")
	}
	// Every row pruned: the state must be the anchor, whose MAC a held key verifies.
	h = trustedHead()
	h.Last, h.AnchorSeq, h.AnchorHash = nil, 7, []byte("h7")
	h.AnchorMAC = KeyedMAC(otherMAC{}, CanonicalAnchor(7, h.AnchorHash))
	if h.Judge(map[string]MAC{"fp": fakeMAC{}, "o": otherMAC{}}) != HeadTrusted {
		t.Fatal("at the anchor")
	}
	if h.Judge(held) != HeadUnverified {
		t.Fatal("an anchor no held key verifies")
	}
	h.AnchorHash = []byte("other")
	if h.Judge(map[string]MAC{"fp": fakeMAC{}, "o": otherMAC{}}) != HeadUnverified {
		t.Fatal("another anchor")
	}
}

func TestHeadChained(t *testing.T) {
	if (HeadView{}).Chained() {
		t.Fatal("an empty head is no chain")
	}
	for name, h := range map[string]HeadView{
		"a segment": {AnySegment: true},
		"a state":   {Seq: 3},
		"a row":     {Last: &LastRow{Seq: 1}},
		"an anchor": {AnchorSeq: 4},
		"sealed":    trustedHead(),
	} {
		if !h.Chained() {
			t.Errorf("%s: not chained", name)
		}
	}
}
