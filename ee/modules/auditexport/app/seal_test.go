// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

func ids(chain []domain.Sealed) []int64 {
	var out []int64
	for _, s := range chain {
		out = append(out, s.Record.ID)
	}
	return out
}

func TestSealPassSealsInTheOrderSeenAndStartsTheChain(t *testing.T) {
	f := &fakeLog{}
	f.add(3, 1, 2)
	d := depsOver(f, true, "fp1")
	n, err := SealPass(context.Background(), d)
	if err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	if got := ids(f.chain); len(got) != 3 || got[0] != 1 || got[2] != 3 || f.chain[0].Seq != 1 || f.chain[2].Seq != 3 {
		t.Fatalf("chain %+v", f.chain)
	}
	if !bytes.Equal(f.chain[0].Hash, domain.NextHash(testMAC{}, domain.ZeroHash, f.chain[0].Record)) ||
		!bytes.Equal(f.chain[1].Hash, domain.NextHash(testMAC{}, f.chain[0].Hash, f.chain[1].Record)) {
		t.Fatal("hashes chain from ZeroHash")
	}
	if len(f.segments) != 1 || f.segments[0].fromSeq != 1 || *f.segments[0].fingerprint != "fp1" {
		t.Fatalf("segments %+v", f.segments)
	}
	if len(f.audit) != 1 || f.audit[0].Action != "audit.chain_started" || f.audit[0].Meta["fromId"] != int64(1) {
		t.Fatalf("audit %+v", f.audit)
	}
	if f.lastScan.window != SealWindow || f.lastScan.margin != SealMargin || f.lastScan.limit != SealBatch {
		t.Fatalf("scan %+v", f.lastScan)
	}
	// Nothing new: nothing written.
	if n, err := SealPass(context.Background(), d); err != nil || n != 0 || len(f.audit) != 1 {
		t.Fatalf("%d %v %d", n, err, len(f.audit))
	}
}

func TestALaterPassSealsALowerIDAfterHigherOnes(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2, 4)
	d := depsOver(f, true, "fp1")
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	f.add(3) // committed late
	if n, err := SealPass(context.Background(), d); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if got := ids(f.chain); got[3] != 3 || f.chain[3].Seq != 4 {
		t.Fatalf("chain %v", got)
	}
	if !bytes.Equal(f.chain[3].Hash, domain.NextHash(testMAC{}, f.chain[2].Hash, f.chain[3].Record)) {
		t.Fatal("the late record chains after the last sealed one")
	}
	if len(f.audit) != 1 {
		t.Fatalf("only the start is audited: %+v", f.audit)
	}
}

func TestANewKeyOpensASegment(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2)
	if _, err := SealPass(context.Background(), depsOver(f, true, "fp1")); err != nil {
		t.Fatal(err)
	}
	f.add(3)
	// The new key alone cannot verify the head the old one sealed: nothing is sealed.
	d := depsOver(f, true, "fp2")
	if n, err := SealPass(context.Background(), d); !errors.Is(err, ErrHeadKeyNotHeld) || n != 0 || len(f.segments) != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if b, err := HoldBound(context.Background(), d); err != nil || b != 1 {
		t.Fatalf("hold %d %v", b, err)
	}
	// With the old key as the previous one the head verifies and the new segment opens.
	d.Previous, d.PreviousFingerprint = testMAC{}, "fp1"
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if len(f.segments) != 2 || f.segments[1].fromSeq != 3 || *f.segments[1].fingerprint != "fp2" {
		t.Fatalf("segments %+v", f.segments)
	}
	if !bytes.Equal(f.chain[2].Hash, domain.NextHash(testMAC{}, domain.ZeroHash, f.chain[2].Record)) {
		t.Fatal("a segment chains from ZeroHash")
	}
	last := f.audit[len(f.audit)-1]
	if last.Action != "audit.chain_segment" || last.Meta["fromSeq"] != int64(3) {
		t.Fatalf("audit %+v", f.audit)
	}
	// The same key again: no segment.
	f.add(4)
	if _, err := SealPass(context.Background(), depsOver(f, true, "fp2")); err != nil || len(f.segments) != 2 {
		t.Fatalf("%v %+v", err, f.segments)
	}
}

func TestWithoutAKeyRowsHaveNoHash(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2)
	if _, err := SealPass(context.Background(), depsOver(f, false, "")); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.chain {
		if s.Hash != nil {
			t.Fatalf("%+v", s)
		}
	}
	if len(f.segments) != 1 || f.segments[0].fingerprint != nil {
		t.Fatalf("an unkeyed segment: %+v", f.segments)
	}
	// The key set later starts a keyed segment.
	f.add(3)
	if _, err := SealPass(context.Background(), depsOver(f, true, "fp1")); err != nil {
		t.Fatal(err)
	}
	if len(f.segments) != 2 || f.chain[2].Hash == nil {
		t.Fatalf("%+v", f.segments)
	}
}

func TestSealPassErrors(t *testing.T) {
	f := &fakeLog{err: errStore}
	if _, err := SealPass(context.Background(), depsOver(f, true, "fp")); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

func TestCatchUpSealsWhatTheWindowMisses(t *testing.T) {
	f := &fakeLog{}
	for i := int64(1); i <= 25; i++ {
		f.add(i)
	}
	d := depsOver(f, true, "fp")
	// Seal 10..25 first, as if 1..9 had committed late below the window.
	f.mu.Lock()
	keep := f.records
	f.records = keep[9:]
	f.mu.Unlock()
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.records = keep
	f.mu.Unlock()
	n, err := catchUp(context.Background(), d, 4, 2)
	if err != nil || n != 9 || len(f.chain) != 25 {
		t.Fatalf("%d %v %d", n, err, len(f.chain))
	}
	if f.chain[16].Record.ID != 1 || f.chain[16].Seq != 17 {
		t.Fatalf("%+v", f.chain[16])
	}
	if n, err := CatchUp(context.Background(), d); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	f.err = errStore
	if _, err := CatchUp(context.Background(), d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

func TestCatchUpStopsWhenCancelled(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2, 3)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CatchUp(ctx, depsOver(f, true, "fp")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// Every keyed write authenticates what verification reads besides the hashes: each row's
// metadata, the segment's row (with its id) and the head.
func TestSealPassAuthenticatesTheMetadata(t *testing.T) {
	f := &fakeLog{}
	f.add(1, 2)
	if _, err := SealPass(context.Background(), depsOver(f, true, "fp1")); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.chain {
		if !domain.MACMatches(testMAC{}, domain.CanonicalRow(s.Seq, s.Record.ID, s.Record.At, s.Record.Action, s.Hash, s.SealedAt), s.RowMAC) || !s.SealedAt.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("row %d", s.Seq)
		}
	}
	seg := f.segments[0]
	if seg.id != 1 || !domain.MACMatches(testMAC{}, domain.CanonicalSegment(1, 1, seg.fingerprint, seg.createdAt), seg.mac) || !seg.createdAt.Equal(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("segment %+v", seg)
	}
	if !domain.MACMatches(testMAC{}, domain.CanonicalHead(2, f.chain[1].Hash), f.headMAC) {
		t.Fatal("head")
	}
	// Without a key: none.
	f = &fakeLog{}
	f.add(1)
	if _, err := SealPass(context.Background(), depsOver(f, false, "")); err != nil {
		t.Fatal(err)
	}
	if f.chain[0].RowMAC != nil || f.segments[0].mac != nil || f.headMAC != nil {
		t.Fatalf("%+v %+v", f.chain[0], f.segments[0])
	}
}

// The sealer appends only after a head it can trust: chain rows cut with the state reset to match,
// or the state pointed at another segment, seal nothing (and open no segment).
func TestSealRefusesAHeadItCannotTrust(t *testing.T) {
	for name, attack := range map[string]func(*fakeLog){
		"rows cut, state reset": func(f *fakeLog) {
			f.chain = f.chain[:1]
			f.head.Seq, f.head.Hash = 1, f.chain[0].Hash
		},
		"state pointed at another segment": func(f *fakeLog) {
			f.stateSeg = 9
		},
		"state reset to empty": func(f *fakeLog) {
			f.chain, f.head, f.stateSeg = nil, Head{}, 0
		},
	} {
		f := &fakeLog{}
		f.add(1, 2, 3)
		d := depsOver(f, true, "fp")
		if _, err := SealPass(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		attack(f)
		f.records[1].Action = "edited"
		f.add(4)
		chain, segments := len(f.chain), len(f.segments)
		if n, err := SealPass(context.Background(), d); !errors.Is(err, ErrHeadUnverified) || n != 0 || len(f.chain) != chain || len(f.segments) != segments {
			t.Errorf("%s: %d %v", name, n, err)
		}
		if _, err := CatchUp(context.Background(), d); !errors.Is(err, ErrHeadUnverified) {
			t.Errorf("%s: catch-up %v", name, err)
		}
	}
}
