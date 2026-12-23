// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConstantsMatchDesign(t *testing.T) {
	if MaxMessage != 2000 || MaxDescribeTools != 20 || ViolationsToBlock != 3 || ViolationPeople != 2 {
		t.Fatal("a constant differs from design section 9")
	}
}

func TestDefaultLimitsMatchDesign(t *testing.T) {
	want := Limits{
		ScriptBytes: 65536, RunTimeoutMs: 120000, CPUMs: 10000, MemoryBytes: 64 << 20, MaxCalls: 1000,
		ResultBytes: 24000, AnswerBytes: 2 << 20, RunsPerPerson: nil,
	}
	if got := DefaultLimits(); !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultLimits() = %+v, want %+v", got, want)
	}
	if issues := DefaultLimits().Check(); len(issues) != 0 {
		t.Fatalf("the defaults are refused: %v", issues)
	}
}

func TestBoundsMatchDesignAndTheRunnerCeilings(t *testing.T) {
	want := map[string]Bound{
		"scriptBytes":   {1024, 262144},
		"runTimeoutMs":  {10000, 600000},
		"cpuMs":         {1000, 60000},
		"memoryBytes":   {16 << 20, 256 << 20},
		"maxCalls":      {1, 10000},
		"resultBytes":   {1000, 100000},
		"answerBytes":   {65536, 2 << 20},
		"runsPerPerson": {1, 100},
	}
	if got := Bounds(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Bounds() = %v, want %v", got, want)
	}
	if strings.Join(LimitFields, ",") != "scriptBytes,runTimeoutMs,cpuMs,memoryBytes,maxCalls,resultBytes,answerBytes,runsPerPerson" {
		t.Fatalf("LimitFields = %v", LimitFields)
	}
}

func intp(n int) *int { return &n }

// set is DefaultLimits with field set to v.
func set(field string, v int) Limits {
	l := DefaultLimits()
	switch field {
	case "scriptBytes":
		l.ScriptBytes = v
	case "runTimeoutMs":
		l.RunTimeoutMs = v
	case "cpuMs":
		l.CPUMs = v
	case "memoryBytes":
		l.MemoryBytes = v
	case "maxCalls":
		l.MaxCalls = v
	case "resultBytes":
		l.ResultBytes = v
	case "answerBytes":
		l.AnswerBytes = v
	case "runsPerPerson":
		l.RunsPerPerson = intp(v)
	}
	return l
}

func TestEachLimitIsRefusedOutsideItsBounds(t *testing.T) {
	for field, b := range Bounds() {
		for _, v := range []int{b.Min - 1, b.Max + 1} {
			issues := set(field, v).Check()
			if len(issues) != 1 || issues[0].Field != field {
				t.Errorf("%s = %d: issues %v, want one for %s", field, v, issues, field)
				continue
			}
			if !strings.Contains(issues[0].Reason, "from ") {
				t.Errorf("%s: reason %q does not name the bounds", field, issues[0].Reason)
			}
		}
		for _, v := range []int{b.Min, b.Max} {
			if issues := set(field, v).Check(); len(issues) != 0 {
				t.Errorf("%s = %d (a bound) refused: %v", field, v, issues)
			}
		}
	}
}

func TestEveryBadLimitIsReportedAtOnce(t *testing.T) {
	l := Limits{RunsPerPerson: intp(0)} // every field 0: all below their minimum
	issues := l.Check()
	var got []string
	for _, is := range issues {
		got = append(got, is.Field)
	}
	if strings.Join(got, ",") != strings.Join(LimitFields, ",") {
		t.Fatalf("issues for %v, want every field in order", got)
	}
	if issues[0].Reason != "expected an integer from 1024 to 262144" {
		t.Fatalf("reason = %q", issues[0].Reason)
	}
}

func TestAnswerBytesMayOnlyBeLowered(t *testing.T) {
	issues := set("answerBytes", 2<<20+1).Check()
	if len(issues) != 1 || issues[0].Field != "answerBytes" || !strings.Contains(issues[0].Reason, "only be lowered") {
		t.Fatalf("issues = %v", issues)
	}
}

func TestRunsPerPersonOffIsValid(t *testing.T) {
	l := DefaultLimits()
	l.RunsPerPerson = nil
	if issues := l.Check(); len(issues) != 0 {
		t.Fatalf("off refused: %v", issues)
	}
	if n, on := l.RunCap(); on || n != 0 {
		t.Fatalf("RunCap() = %d, %v with the cap off, want off", n, on)
	}
	if n, on := set("runsPerPerson", 3).RunCap(); !on || n != 3 {
		t.Fatalf("RunCap() = %d, %v, want 3, on", n, on)
	}
	// A zero cap is a cap (it refuses every run), never "off".
	if n, on := set("runsPerPerson", 0).RunCap(); !on || n != 0 {
		t.Fatalf("RunCap() of a zero cap = %d, %v, want 0, on", n, on)
	}
}

func TestDerivedLimits(t *testing.T) {
	l := DefaultLimits()
	if l.RunTimeout() != 120*time.Second || l.SlotWindow() != 130*time.Second || l.IdleMs() != 130000 {
		t.Fatalf("run timeout %v, slot window %v, idle %d", l.RunTimeout(), l.SlotWindow(), l.IdleMs())
	}
	// The runner's idle time stops at its ceiling.
	l.RunTimeoutMs = 600000
	if l.IdleMs() != 600000 || l.SlotWindow() != 610*time.Second {
		t.Fatalf("idle %d, slot window %v at the longest run", l.IdleMs(), l.SlotWindow())
	}
}
