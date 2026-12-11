// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

// f is one length-prefixed field in hex, written out independently of appendField.
func f(s string) string { return fmt.Sprintf("%016x", len(s)) + hex.EncodeToString([]byte(s)) }

const null = "ffffffffffffffff"

func TestCanonicalMetadataFixtures(t *testing.T) {
	at := time.Date(2026, 12, 8, 10, 0, 0, 1000, time.FixedZone("x", 3600))
	h := []byte{0, 1, 0xfe}
	for _, c := range []struct {
		name string
		got  []byte
		want string
	}{
		{
			"row", CanonicalRow(7, 42, at, "auth.login", h, at.Add(time.Second)),
			f("audit.chainrow.v1") + f("7") + f("42") + f("2026-12-08T09:00:00.000001Z") + f("auth.login") + "0000000000000003" + "0001fe" +
				f("2026-12-08T09:00:01.000001Z"),
		},
		{
			"row without a hash", CanonicalRow(1, 2, time.Unix(0, 0), "", nil, time.Unix(0, 0)),
			f("audit.chainrow.v1") + f("1") + f("2") + f("1970-01-01T00:00:00.000000Z") + f("") + null + f("1970-01-01T00:00:00.000000Z"),
		},
		{"segment", CanonicalSegment(3, 100, sp("abcd"), at), f("audit.segment.v1") + f("3") + f("100") + f("abcd") + f("2026-12-08T09:00:00.000001Z")},
		{"unkeyed segment", CanonicalSegment(1, 1, nil, time.Unix(0, 0)), f("audit.segment.v1") + f("1") + f("1") + null + f("1970-01-01T00:00:00.000000Z")},
		{"anchor", CanonicalAnchor(9, h), f("audit.anchor.v1") + f("9") + "0000000000000003" + "0001fe"},
		{"anchor without a hash", CanonicalAnchor(9, nil), f("audit.anchor.v1") + f("9") + null},
		{"head", CanonicalHead(12, h), f("audit.head.v1") + f("12") + "0000000000000003" + "0001fe"},
	} {
		if got := hex.EncodeToString(c.got); got != c.want {
			t.Errorf("%s v1 changed:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestKeyedMAC(t *testing.T) {
	data := []byte("d")
	if KeyedMAC(nil, data) != nil {
		t.Fatal("no key, no MAC")
	}
	m := KeyedMAC(fakeMAC{}, data)
	if string(m) != "mac:d" || !MACMatches(fakeMAC{}, data, m) || MACMatches(fakeMAC{}, data, nil) || MACMatches(fakeMAC{}, []byte("e"), m) {
		t.Fatalf("%q", m)
	}
}

func TestSealAuthenticatesEachRowsMetadata(t *testing.T) {
	at := time.Unix(500, 0)
	got := Seal(fakeMAC{}, ZeroHash, 7, recs(30), at)
	want := KeyedMAC(fakeMAC{}, CanonicalRow(7, 30, got[0].Record.At, "x", got[0].Hash, at))
	if string(got[0].RowMAC) != string(want) || !got[0].SealedAt.Equal(at) {
		t.Fatal("row MAC")
	}
	if Seal(nil, nil, 1, recs(1), at)[0].RowMAC != nil {
		t.Fatal("no key, no row MAC")
	}
}
