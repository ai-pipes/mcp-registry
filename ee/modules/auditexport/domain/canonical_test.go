// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/hex"
	"testing"
	"time"
)

func TestCanonicalEncodingFixtures(t *testing.T) {
	cases := []struct {
		name string
		rec  Record
		hex  string
	}{
		{
			"every field",
			Record{
				ID: 1, At: time.Date(2026, 12, 8, 10, 11, 12, 123456000, time.UTC),
				ActorID: sp("0b9f6a0e-1111-4222-8333-444455556666"), Action: "token.create", Target: sp("tok-1"),
				MetaText: `{"name": "ci"}`, IP: sp("2001:db8::7"), RequestID: sp("req-1"), Via: sp("session"),
			},
			"000000000000000131000000000000001b323032362d31322d30385431303a31313a31322e3132333435365a000000000000002430623966366130652d313131312d343232322d383333332d343434343535353536363636000000000000000c746f6b656e2e6372656174650000000000000005746f6b2d31000000000000000e7b226e616d65223a20226369227d000000000000000b323030313a6462383a3a3700000000000000057265712d31000000000000000773657373696f6e",
		},
		{
			"optional fields null",
			Record{ID: 42, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Action: "auth.login_failed"},
			"00000000000000023432000000000000001b323032362d30312d30325430333a30343a30352e3030303030305affffffffffffffff0000000000000011617574682e6c6f67696e5f6661696c6564ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		},
		{
			"non-ASCII, offset time converted to UTC",
			Record{
				ID: 7, At: time.Date(2026, 7, 1, 1, 59, 59, 999999000, time.FixedZone("x", 2*3600)),
				ActorID: sp("0b9f6a0e-1111-4222-8333-444455556666"), Action: "сервер.sync", Target: sp("сервер é"),
				MetaText: `{"имя": "é€"}`, IP: sp("2001:db8::1"), RequestID: sp("r"), Via: sp("cli"),
			},
			"000000000000000137000000000000001b323032362d30362d33305432333a35393a35392e3939393939395a000000000000002430623966366130652d313131312d343232322d383333332d3434343435353535363636360000000000000011d181d0b5d180d0b2d0b5d1802e73796e63000000000000000fd181d0b5d180d0b2d0b5d18020c3a900000000000000137b22d0b8d0bcd18f223a2022c3a9e282ac227d000000000000000b323030313a6462383a3a310000000000000001720000000000000003636c69",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := hex.EncodeToString(Canonical(c.rec)); got != c.hex {
				t.Fatalf("canonical v1 changed:\n got %s\nwant %s", got, c.hex)
			}
		})
	}
}

func TestCanonicalEncodingIsStableForJSONBText(t *testing.T) {
	// jsonb prints {"a": 1, "b": [1, 2]}: the text is used as it is, never re-encoded.
	a := Record{ID: 1, At: time.Unix(0, 0), Action: "x", MetaText: `{"a": 1, "b": [1, 2]}`}
	b := a
	b.MetaText = `{"a":1,"b":[1,2]}`
	if string(Canonical(a)) == string(Canonical(b)) {
		t.Fatal("meta text must be taken verbatim")
	}
	if !contains(string(Canonical(a)), `{"a": 1, "b": [1, 2]}`) {
		t.Fatal("meta text missing verbatim")
	}
}

func TestEmptyMetaTextIsNull(t *testing.T) {
	r := Record{ID: 1, At: time.Unix(0, 0), Action: "x"}
	r2 := r
	r2.MetaText = "{}"
	if string(Canonical(r)) == string(Canonical(r2)) {
		t.Fatal("null meta differs from an empty object")
	}
}
