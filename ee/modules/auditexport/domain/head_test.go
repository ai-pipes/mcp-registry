// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

// trustedHead is a head the sealer under fakeMAC ("fp") wrote: seq 7 in segment 2.
func trustedHead() HeadView {
	hash := []byte("h7")
	at := time.Unix(70, 0)
	seg := int64(2)
	last := &LastRow{Seq: 7, AuditID: 30, At: time.Unix(7, 0), Action: "x", Hash: hash, SealedAt: at, SegmentID: 2}
	last.RowMAC = KeyedMAC(fakeMAC{}, CanonicalRow(7, 30, last.At, "x", hash, at))
	return HeadView{
		Seq: 7, Hash: hash, MAC: KeyedMAC(fakeMAC{}, CanonicalHead(7, hash)),
		SegmentID: &seg, Fingerprint: sp("fp"), Last: last, AnyKeyed: true,
	}
}

func TestHeadTrusted(t *testing.T) {
	fp := sp("fp")
	if !(HeadView{}).Trusted(fakeMAC{}, fp) || !(HeadView{}).Trusted(nil, nil) {
		t.Fatal("the very first seal")
	}
	if !trustedHead().Trusted(fakeMAC{}, fp) {
		t.Fatal("the sealer's own head")
	}
	for name, change := range map[string]func(*HeadView){
		"empty state over chain rows":      func(h *HeadView) { h.Seq, h.Hash, h.MAC, h.SegmentID, h.Fingerprint = 0, nil, nil, nil, nil },
		"empty state over an anchor":       func(h *HeadView) { *h = HeadView{AnchorSeq: 3} },
		"empty state with a keyed segment": func(h *HeadView) { *h = HeadView{AnyKeyed: true} },
		"rows cut after the state":         func(h *HeadView) { h.Last = nil },
		"state behind the last row":        func(h *HeadView) { h.Seq = 6 },
		"another hash":                     func(h *HeadView) { h.Hash = []byte("x") },
		"another segment":                  func(h *HeadView) { s := int64(1); h.SegmentID = &s },
		"no segment":                       func(h *HeadView) { h.SegmentID = nil },
		"a head MAC it did not write":      func(h *HeadView) { h.MAC = []byte("x") },
		"the last row's MAC":               func(h *HeadView) { h.Last.RowMAC = nil },
		"an unkeyed head after a keyed":    func(h *HeadView) { h.Fingerprint = nil },
	} {
		h := trustedHead()
		change(&h)
		if h.Trusted(fakeMAC{}, fp) {
			t.Errorf("%s: trusted", name)
		}
	}
	// A head of another key (the key was rotated) cannot be checked by its MAC: its shape alone.
	h := trustedHead()
	if !h.Trusted(fakeMAC{}, sp("new")) {
		t.Fatal("after a rotation")
	}
	// Without a key nothing is appended after a keyed segment.
	if h.Trusted(nil, nil) {
		t.Fatal("the key removed")
	}
	// An unkeyed chain, nothing keyed anywhere.
	h = trustedHead()
	h.Fingerprint, h.MAC, h.AnyKeyed, h.Last.RowMAC = nil, nil, false, nil
	if !h.Trusted(nil, nil) {
		t.Fatal("unkeyed")
	}
	// Every row pruned: the state must be the anchor.
	h = trustedHead()
	h.Last, h.AnchorSeq, h.AnchorHash = nil, 7, []byte("h7")
	if !h.Trusted(fakeMAC{}, fp) {
		t.Fatal("at the anchor")
	}
	h.AnchorHash = []byte("other")
	if h.Trusted(fakeMAC{}, fp) {
		t.Fatal("another anchor")
	}
}
