// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"encoding/hex"
	"math"
	"testing"
	"time"
)

func TestCanonicalPruningFixtures(t *testing.T) {
	cases := []struct {
		name string
		p    PruningRecord
		hex  string
	}{
		{
			"a prefix",
			PruningRecord{
				RunAt:  time.Date(2026, 12, 8, 10, 0, 0, 1000, time.UTC),
				Prefix: "auth.", Cutoff: time.Date(2026, 9, 9, 10, 0, 0, 1000, time.FixedZone("x", 3600)),
				BeforeID: 1234, Deleted: 56,
			},
			"000000000000001061756469742e7072756e696e672e7631" +
				"000000000000001b323032362d31322d30385431303a30303a30302e3030303030315a" +
				"0000000000000005617574682e" +
				"000000000000001b323032362d30392d30395430393a30303a30302e3030303030315a" +
				"0000000000000004313233340000000000000002" + "3536",
		},
		{
			"the rest, nothing held",
			PruningRecord{RunAt: time.Unix(0, 0), Prefix: "", Cutoff: time.Unix(0, 0), BeforeID: math.MaxInt64, Deleted: 0},
			"000000000000001061756469742e7072756e696e672e7631" +
				"000000000000001b313937302d30312d30315430303a30303a30302e3030303030305a" +
				"0000000000000000" +
				"000000000000001b313937302d30312d30315430303a30303a30302e3030303030305a" +
				"0000000000000013393232333337323033363835343737353830370000000000000001" + "30",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := hex.EncodeToString(CanonicalPruning(c.p)); got != c.hex {
				t.Fatalf("canonical pruning v1 changed:\n got %s\nwant %s", got, c.hex)
			}
		})
	}
}

// A pruning's encoding never reads as a record's: it starts with its own tag.
func TestCanonicalPruningIsTagged(t *testing.T) {
	p := CanonicalPruning(PruningRecord{RunAt: time.Unix(0, 0), Cutoff: time.Unix(0, 0)})
	if !contains(string(p[:24]), "audit.pruning.v1") {
		t.Fatalf("no tag: %q", p[:24])
	}
}

func TestPruningMAC(t *testing.T) {
	p := PruningRecord{RunAt: time.Unix(5, 0), Prefix: "a", Cutoff: time.Unix(1, 0), BeforeID: 9, Deleted: 2}
	if PruningMAC(nil, p) != nil {
		t.Fatal("no key, no mac")
	}
	got := PruningMAC(fakeMAC{}, p)
	if string(got) != "mac:"+string(CanonicalPruning(p)) {
		t.Fatalf("mac over the canonical bytes with no predecessor: %q", got)
	}
}

func TestChainRowPrunable(t *testing.T) {
	cutoff := mustTime(t, "2026-01-01T00:00:00Z")
	old := cutoff.Add(-time.Second)
	if !ChainRowPrunable(old, true, cutoff) {
		t.Fatal("gone and old: prunable")
	}
	if ChainRowPrunable(old, false, cutoff) {
		t.Fatal("its record is still there")
	}
	if ChainRowPrunable(cutoff, true, cutoff) {
		t.Fatal("not older than the cutoff")
	}
}

func TestChainPruneCutoff(t *testing.T) {
	now := mustTime(t, "2026-12-08T00:00:00Z")
	if _, ok := ChainPruneCutoff(now, nil, 0); ok {
		t.Fatal("without retention no chain row is pruned")
	}
	c, ok := ChainPruneCutoff(now, []Rule{{"a", 10}}, 5)
	if !ok || !c.Equal(now.AddDate(0, 0, -40)) {
		t.Fatalf("longest + 30 days: %v", c)
	}
}
