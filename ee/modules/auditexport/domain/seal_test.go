// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"bytes"
	"testing"
	"time"
)

func recs(ids ...int64) []Record {
	var out []Record
	for _, id := range ids {
		out = append(out, Record{ID: id, At: time.Unix(id, 0), Action: "x"})
	}
	return out
}

func TestSealNumbersInTheOrderGiven(t *testing.T) {
	got := Seal(fakeMAC{}, ZeroHash, 7, recs(30, 10, 20), time.Unix(0, 0))
	if len(got) != 3 {
		t.Fatalf("%d", len(got))
	}
	for i, want := range []struct{ seq, id int64 }{{7, 30}, {8, 10}, {9, 20}} {
		if got[i].Seq != want.seq || got[i].Record.ID != want.id {
			t.Errorf("%d: %+v", i, got[i])
		}
	}
	if !bytes.Equal(got[0].Hash, NextHash(fakeMAC{}, ZeroHash, got[0].Record)) ||
		!bytes.Equal(got[2].Hash, NextHash(fakeMAC{}, got[1].Hash, got[2].Record)) {
		t.Fatal("each hash follows its predecessor")
	}
}

func TestSealWithoutAKeyHasNoHash(t *testing.T) {
	for _, s := range Seal(nil, nil, 1, recs(1, 2), time.Unix(0, 0)) {
		if s.Hash != nil {
			t.Fatalf("%+v", s)
		}
	}
	if Seal(fakeMAC{}, ZeroHash, 1, nil, time.Unix(0, 0)) != nil {
		t.Fatal("nothing to seal")
	}
}

func TestNeedsSegment(t *testing.T) {
	fp := sp("aa")
	cases := []struct {
		name    string
		has     bool
		head    *string
		current *string
		want    bool
	}{
		{"first ever", false, nil, fp, true},
		{"first ever, no key", false, nil, nil, true},
		{"same key", true, sp("aa"), fp, false},
		{"still no key", true, nil, nil, false},
		{"key changed", true, sp("bb"), fp, true},
		{"key set later", true, nil, fp, true},
		{"key removed", true, sp("aa"), nil, true},
	}
	for _, c := range cases {
		if got := NeedsSegment(c.has, c.head, c.current); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestSegmentStartsFromZero(t *testing.T) {
	if !bytes.Equal(SegmentStart(fakeMAC{}), ZeroHash) || SegmentStart(nil) != nil {
		t.Fatal("a keyed segment starts from ZeroHash, an unkeyed one from nothing")
	}
}

func TestHoldBound(t *testing.T) {
	low := int64(17)
	if HoldBound(&low, 100) != 17 {
		t.Fatal("the lowest unsealed id holds")
	}
	if HoldBound(nil, 100) != 101 {
		t.Fatal("all sealed: above the newest")
	}
	if HoldBound(nil, 0) != 1 {
		t.Fatal("empty log")
	}
}
