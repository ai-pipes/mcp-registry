// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway"
)

// withLimits makes l the stored limits of x's settings.
func (x *execFixture) withLimits(l domain.Limits) *fakeSettingsStore {
	store := &fakeSettingsStore{}
	store.put(l)
	x.d.Settings = NewSettings(store, x.d.Clock, x.d.Logger)
	return store
}

// listCalls are n call steps of git_list_repos and a done step.
func listCalls(t *testing.T, n int) []Step {
	var steps []Step
	for seq := int64(1); seq <= int64(n); seq++ {
		steps = append(steps, callStep(t, seq, "git_list_repos", `{"owner":"o"}`))
	}
	return append(steps, doneStep(`1`))
}

func TestARunStopsAtTheConfiguredCalls(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.MaxCalls = 3 }))
	got := x.exec(t, "git_list_repos", listCalls(t, 5)...)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitCalls, Message: "The script made more than 3 tool calls."})
	if got.Calls != 3 || x.gw.count() != 3 {
		t.Fatalf("calls %d (gateway %d), want 3", got.Calls, x.gw.count())
	}
}

func TestTheDefaultCallsAreAThousand(t *testing.T) {
	x := newExec(t)
	got := x.exec(t, "git_list_repos", listCalls(t, 1001)...)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitCalls, Message: "The script made more than 1000 tool calls."})
	if got.Calls != 1000 {
		t.Fatalf("calls %d, want 1000", got.Calls)
	}
}

func TestARunKeepsTheResultBytesItStartedWith(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.ResultBytes = 1000 }))
	got := x.exec(t, "x", doneStep(`"`+strings.Repeat("x", 999)+`"`)) // 1001 bytes
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitResultSize, Message: "The result is larger than 1000 bytes of JSON."})
	if got := x.exec(t, "x", doneStep(`"`+strings.Repeat("x", 998)+`"`)); !got.OK {
		t.Fatalf("a result of exactly the limit: %+v", got.Error)
	}
}

func TestARunKeepsTheAnswerBytesItStartedWith(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.AnswerBytes = 64 << 10 }))
	big := `{"items":["` + strings.Repeat("a", 64<<10) + `"]}`
	x.gw.answer = func(gateway.CallToolCommand, int) (gateway.CallToolAnswer, error) { return structured(big), nil }
	got := x.exec(t, "git_list_repos", listCalls(t, 1)...)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitAnswerSize, Message: "git.list_repos answered more than 64 KiB."})
}

func TestTheRunnerGetsTheSnapshotsLimits(t *testing.T) {
	x := newExec(t)
	l := limitsWith(func(l *domain.Limits) {
		l.CPUMs, l.MemoryBytes, l.ResultBytes, l.RunTimeoutMs = 2000, 128<<20, 5000, 30_000
	})
	x.withLimits(l)
	x.exec(t, "x", doneStep(`1`))
	if got := x.rn.started[0].Limits; !reflect.DeepEqual(got, l) {
		t.Fatalf("start limits = %+v, want %+v", got, l)
	}
}

func TestASettingChangedMidRunDoesNotChangeThatRun(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.MaxCalls = 3 }))
	x.gw.answer = func(_ gateway.CallToolCommand, n int) (gateway.CallToolAnswer, error) {
		if n == 1 {
			if _, err := UpdateSettings(context.Background(), x.d, admin, domain.DefaultLimits()); err != nil {
				return gateway.CallToolAnswer{}, err
			}
		}
		return structured(`{"items":[]}`), nil
	}
	got := x.exec(t, "git_list_repos", listCalls(t, 5)...)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitCalls, Message: "The script made more than 3 tool calls."})
	// The change is there for the next run.
	if got := x.exec(t, "git_list_repos", listCalls(t, 5)...); !got.OK || got.Calls != 5 {
		t.Fatalf("the next run: %+v", got)
	}
}

func TestWithTheCapOffEveryRunOfAPersonStarts(t *testing.T) {
	x := newExec(t)
	for i := range 50 { // fifty runs of the person in progress
		x.runs.slots[fmt.Sprintf("held-%d", i)] = true
	}
	if got := x.exec(t, "x", doneStep(`1`)); !got.OK {
		t.Fatalf("refused with the cap off: %+v", got.Error)
	}
	if a := x.runs.acquired[0]; a.limit != nil || a.window != 130*time.Second {
		t.Fatalf("acquire = %+v, want no cap and the default window", a)
	}
	if !reflect.DeepEqual(x.runs.refreshed, []string{"run-1"}) {
		t.Fatalf("refreshed %v: the slot still tracks the run", x.runs.refreshed)
	}
}

func TestWithACapRunNPlusOneIsRefusedNamingN(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.RunsPerPerson = intPtr(3); l.RunTimeoutMs = 60_000 }))
	for i := range 3 {
		x.runs.slots[fmt.Sprintf("held-%d", i)] = true
	}
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunsInProgress, Message: "You have 3 runs in progress. Wait for one to end."})
	if a := x.runs.acquired[0]; a.limit == nil || *a.limit != 3 || a.window != 70*time.Second {
		t.Fatalf("acquire = %+v, want the cap 3 and the window of a 60 s run", a)
	}
	x.withLimits(limitsWith(func(l *domain.Limits) { l.RunsPerPerson = intPtr(1) }))
	got = x.exec(t, getRepoScript)
	if got.Error == nil || got.Error.Message != "You have 1 run in progress. Wait for one to end." {
		t.Fatalf("one: %+v", got.Error)
	}
}

func TestASettingsReadFailureStillRuns(t *testing.T) {
	x := newExec(t)
	store := x.withLimits(limitsWith(func(l *domain.Limits) { l.MaxCalls = 3 }))
	clock := &stepClock{t: now}
	x.d.Settings = NewSettings(store, clock, x.d.Logger)
	x.d.Settings.Limits(context.Background())
	store.fail(errStore)
	clock.add(SettingsTTL)
	got := x.exec(t, "git_list_repos", listCalls(t, 5)...)
	if got.Error == nil || got.Error.Message != "The script made more than 3 tool calls." {
		t.Fatalf("the last good limits did not apply: %+v", got)
	}
	// With no good value ever read, the defaults.
	x = newExec(t)
	x.d.Settings = NewSettings(&fakeSettingsStore{errLoad: errStore}, x.d.Clock, x.d.Logger)
	if got := x.exec(t, "git_list_repos", listCalls(t, 5)...); !got.OK {
		t.Fatalf("a failed read failed the run: %+v", got.Error)
	}
	if !strings.Contains(x.logs.String(), "codemode: settings not read") {
		t.Fatal("the failed read was not logged")
	}
}

func TestTheRunTimeMessageNamesTheSnapshot(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.RunTimeoutMs = 15_500 }))
	x.d.RunTimeout = time.Nanosecond // the test's override of the wait itself
	x.rn.startErr = ErrRunnerUnavailable
	got := x.exec(t, getRepoScript)
	wantError(t, got, domain.ScriptError{Kind: domain.ErrLimit, Limit: domain.LimitRunTime, Message: "The run took longer than 15.5 seconds."})
}

func TestPruneUsesTheCurrentSlotWindow(t *testing.T) {
	x := newExec(t)
	x.withLimits(limitsWith(func(l *domain.Limits) { l.RunTimeoutMs = 300_000 }))
	if _, err := PruneRuns(context.Background(), x.d, 30); err != nil {
		t.Fatal(err)
	}
	if x.runs.prunedWindow[0] != 310*time.Second {
		t.Fatalf("prune window = %v", x.runs.prunedWindow)
	}
}

// A Deps without Settings refuses the run: it never runs without limits.
func TestARunWithoutSettingsIsRefused(t *testing.T) {
	x := newExec(t)
	x.d.Settings = nil
	_, err := ExecuteCode(context.Background(), x.d, member, "x")
	if !errors.Is(err, ErrSettingsNotWired) {
		t.Fatalf("err = %v", err)
	}
	if len(x.rn.started) != 0 || len(x.runs.acquired) != 0 {
		t.Fatal("a run started without settings")
	}
}

// A zero cap is a cap: it refuses every run, it is never read as "off".
func TestAZeroCapRefusesRatherThanUnlimits(t *testing.T) {
	x := newExec(t)
	l := domain.DefaultLimits()
	l.RunsPerPerson = intPtr(0)
	x.d.Settings = NewSettings(&fakeSettingsStore{stored: &l}, x.d.Clock, x.d.Logger)
	got := x.exec(t, getRepoScript)
	if got.Error == nil || got.Error.Limit != domain.LimitRunsInProgress || len(x.rn.started) != 0 {
		t.Fatalf("a zero cap let a run start: %+v", got)
	}
}
