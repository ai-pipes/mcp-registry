// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

func TestVerdictForAMissingRecord(t *testing.T) {
	at := mustTime(t, "2026-01-10T00:00:00Z")
	after := at.Add(time.Hour)
	before := at.Add(-time.Hour)
	run := func(beforeID int64, items ...Pruning) PruningRun {
		return PruningRun{At: after, BeforeID: beforeID, Items: items}
	}
	cases := []struct {
		name string
		id   int64
		act  string
		runs []PruningRun
		want Verdict
	}{
		{"no runs", 5, "auth.login", nil, VerdictDeleted},
		{"covered by its prefix", 5, "auth.login", []PruningRun{run(10, Pruning{"auth.", after})}, VerdictPruned},
		{"cutoff not after the record", 5, "auth.login", []PruningRun{run(10, Pruning{"auth.", before})}, VerdictDeleted},
		{"cutoff equal to the record", 5, "auth.login", []PruningRun{run(10, Pruning{"auth.", at})}, VerdictDeleted},
		{"id at or above BeforeID", 10, "auth.login", []PruningRun{run(10, Pruning{"auth.", after})}, VerdictDeleted},
		{"another prefix", 5, "token.create", []PruningRun{run(10, Pruning{"auth.", after})}, VerdictDeleted},
		{
			"longest prefix of the run governs (older cutoff)", 5, "auth.login",
			[]PruningRun{run(10, Pruning{"auth.", after}, Pruning{"auth.login", before})},
			VerdictDeleted,
		},
		{
			"longest prefix of the run governs (newer cutoff)", 5, "auth.login",
			[]PruningRun{run(10, Pruning{"auth.", before}, Pruning{"auth.login", after})},
			VerdictPruned,
		},
		{
			"rest item covers a record no prefix matches", 5, "server.sync",
			[]PruningRun{run(10, Pruning{"auth.", after}, Pruning{"", after})},
			VerdictPruned,
		},
		{
			"rest item does not cover a matched record", 5, "auth.login",
			[]PruningRun{run(10, Pruning{"auth.", before}, Pruning{"", after})},
			VerdictDeleted,
		},
		{"rest item alone", 5, "x", []PruningRun{run(10, Pruning{"", after})}, VerdictPruned},
		{
			"any run may cover it", 5, "auth.login",
			[]PruningRun{run(3, Pruning{"auth.", after}), run(10, Pruning{"auth.", after})},
			VerdictPruned,
		},
		{
			"each run judges by its own prefixes", 5, "auth.login",
			[]PruningRun{run(10, Pruning{"auth.login", before}), run(10, Pruning{"auth.", after})},
			VerdictPruned,
		},
	}
	for _, c := range cases {
		if got := JudgeMissing(c.id, at, c.act, at, c.runs); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
	// A run never removed a record sealed after it; one sealed at the run's time it may have.
	covering := []PruningRun{run(10, Pruning{"auth.", after})}
	if JudgeMissing(5, at, "auth.login", after.Add(time.Microsecond), covering) != VerdictDeleted {
		t.Fatal("sealed after the run")
	}
	if JudgeMissing(5, at, "auth.login", after, covering) != VerdictPruned {
		t.Fatal("sealed at the run's time")
	}
}

func TestVerdictValues(t *testing.T) {
	for v, s := range map[Verdict]string{
		VerdictVerified: "verified", VerdictChanged: "changed", VerdictPruned: "pruned",
		VerdictDeleted: "deleted", VerdictUnsealed: "unsealed", VerdictNotVerified: "not_verified",
	} {
		if string(v) != s {
			t.Errorf("%s != %s", v, s)
		}
	}
}
