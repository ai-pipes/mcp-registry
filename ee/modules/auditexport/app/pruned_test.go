// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

func TestRecordPrunedWritesTheRowsAndTheRecords(t *testing.T) {
	f := &fakeLog{}
	d := depsOver(f, true, "fp")
	runAt := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	run := PrunedRun{RunAt: runAt, BeforeID: 900, Items: []PrunedItem{
		{Prefix: "auth.", Cutoff: runAt.AddDate(0, 0, -90), Deleted: 12},
		{Prefix: "token.", Cutoff: runAt.AddDate(0, 0, -365), Deleted: 0},
		{Prefix: "", Cutoff: runAt.AddDate(0, 0, -400), Deleted: 3},
	}}
	if err := RecordPruned(context.Background(), d, run); err != nil {
		t.Fatal(err)
	}
	if len(f.prunings) != 3 || len(f.macs) != 3 {
		t.Fatalf("one row per item: %+v", f.prunings)
	}
	want := domain.PruningRecord{RunAt: runAt, Prefix: "token.", Cutoff: runAt.AddDate(0, 0, -365), BeforeID: 900}
	if f.prunings[1] != want || !bytes.Equal(f.macs[1], domain.PruningMAC(testMAC{}, want)) {
		t.Fatalf("%+v", f.prunings[1])
	}
	if len(f.audit) != 2 || f.audit[0].Action != "audit.pruned" || f.audit[1].Meta["prefix"] != "" {
		t.Fatalf("a record per item that deleted: %+v", f.audit)
	}
	m := f.audit[0].Meta
	if m["prefix"] != "auth." || m["deleted"] != int64(12) || m["beforeId"] != int64(900) || m["cutoff"] != "2026-09-09T03:00:00Z" {
		t.Fatalf("meta %+v", m)
	}
}

func TestRecordPrunedWithoutAKeyOrAHold(t *testing.T) {
	f := &fakeLog{}
	run := PrunedRun{RunAt: time.Unix(0, 0), BeforeID: math.MaxInt64, Items: []PrunedItem{{Prefix: "a", Deleted: 1}}}
	if err := RecordPruned(context.Background(), depsOver(f, false, ""), run); err != nil {
		t.Fatal(err)
	}
	if f.macs[0] != nil || f.audit[0].Meta["beforeId"] != int64(math.MaxInt64) {
		t.Fatalf("%+v %+v", f.macs, f.audit)
	}
	f.err = errStore
	if err := RecordPruned(context.Background(), depsOver(f, false, ""), run); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

func TestChainPrune(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	f.add(1, 2, 3, 4, 5)
	d := depsOver(f, true, "fp")
	if _, err := SealPass(ctx, d); err != nil {
		t.Fatal(err)
	}
	// Without retention nothing is pruned, even a gone record's row.
	f.remove(1, 2)
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 || len(f.chain) != 5 {
		t.Fatalf("%d %v", n, err)
	}
	// Records at Unix 1..5 are far older than any cutoff: the gone prefix 1, 2 goes; 4 is gone
	// too but 3 is still there.
	d.Rules = []domain.Rule{{Prefix: "x", Days: 1}}
	f.remove(4)
	n, err := chainPrune(ctx, d, 2)
	if err != nil || n != 2 || len(f.chain) != 3 || f.anchor == nil || f.anchor.Seq != 2 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	// The anchor is authenticated with the key in force.
	if !domain.MACMatches(testMAC{}, domain.CanonicalAnchor(2, f.anchor.Hash), f.anchorMAC) {
		t.Fatal("anchor MAC")
	}
	if n, err := ChainPrune(ctx, d); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	// Rows newer than the cutoff stay.
	f.remove(3)
	d.Clock = fixedAt(time.Unix(4, 0).AddDate(0, 0, 31))
	if n, err := ChainPrune(ctx, d); err != nil || n != 1 || f.anchor.Seq != 3 {
		t.Fatalf("%d %v %+v", n, err, f.anchor)
	}
	f.err = errStore
	if _, err := ChainPrune(ctx, d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

type dropFails struct{ *fakeLog }

func (dropFails) DropThrough(context.Context, int64, []byte, []byte) error { return errStore }

func TestChainPruneDropFails(t *testing.T) {
	f := &fakeLog{}
	f.add(1)
	d := depsOver(f, true, "fp")
	if _, err := SealPass(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	f.remove(1)
	d.Chain = dropFails{f}
	d.RestDays = 1
	if _, err := ChainPrune(context.Background(), d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}
