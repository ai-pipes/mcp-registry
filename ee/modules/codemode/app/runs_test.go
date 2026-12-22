// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
)

func TestListRunsIsForAdministrators(t *testing.T) {
	x := newExec(t)
	if _, err := ListRuns(context.Background(), x.d, member, ListRunsQuery{Limit: 10}); codeOf(err) != CodeForbidden {
		t.Errorf("member: err = %v, want forbidden", err)
	}
	if len(x.runs.listed) != 0 {
		t.Error("a member reached the store")
	}
	x.runs.rows = []RunRecord{{ID: "r1"}}
	q := ListRunsQuery{Limit: 10}
	got, err := ListRuns(context.Background(), x.d, admin, q)
	if err != nil || len(got) != 1 || got[0].ID != "r1" || !reflect.DeepEqual(x.runs.listed, []ListRunsQuery{q}) {
		t.Errorf("admin: %+v, %v, listed %+v", got, err, x.runs.listed)
	}
}

func TestPruneRunsDeletesOldRunsAndDeadSlots(t *testing.T) {
	x := newExec(t)
	n, err := PruneRuns(context.Background(), x.d, 30)
	if err != nil || n != 7 {
		t.Fatalf("n %d, err %v", n, err)
	}
	want := [2]time.Time{now.Add(-30 * 24 * time.Hour), now.Add(-domain.RunSlotWindow)}
	if len(x.runs.pruned) != 1 || x.runs.pruned[0] != want {
		t.Errorf("pruned %v, want %v", x.runs.pruned, want)
	}
}
