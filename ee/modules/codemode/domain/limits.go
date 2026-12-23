// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strconv"
	"time"
)

// Limits are the limits of design section 9 that administrators set at run time. A run takes one
// snapshot of them at its start and keeps it for its whole life.
type Limits struct {
	// ScriptBytes bounds a script (1 to ScriptBytes bytes).
	ScriptBytes int
	// RunTimeoutMs bounds a whole run, tool calls included.
	RunTimeoutMs int
	// CPUMs bounds the script's execution time on the runner.
	CPUMs int
	// MemoryBytes bounds the script's memory on the runner.
	MemoryBytes int
	// MaxCalls bounds the tool calls of one run; every page counts.
	MaxCalls int
	// ResultBytes bounds the JSON of a run's result.
	ResultBytes int
	// AnswerBytes bounds one upstream answer; it may only be lowered from AnswerBytesCeiling.
	AnswerBytes int
	// RunsPerPerson bounds the runs of one person in progress at a time, across all gateway
	// replicas; nil is off: nothing is counted or refused.
	RunsPerPerson *int
}

// AnswerBytesCeiling is the most AnswerBytes may be: the runner's resume body limit is sized for it.
const AnswerBytesCeiling = 2 << 20

// The runner's idle time: not a setting, the whole run plus idleMargin, at most idleCeilingMs (the
// runner's ceiling).
const (
	idleMarginMs  = 10_000
	idleCeilingMs = 600_000
)

// slotMargin is how much longer than a whole run a run slot counts: an older one is a dead replica's.
const slotMargin = 10 * time.Second

// DefaultLimits are the limits with no setting stored.
func DefaultLimits() Limits {
	return Limits{
		ScriptBytes: 64 << 10, RunTimeoutMs: 120_000, CPUMs: 10_000, MemoryBytes: 64 << 20,
		MaxCalls: 1000, ResultBytes: 24_000, AnswerBytes: AnswerBytesCeiling, RunsPerPerson: nil,
	}
}

// Bound is the range a limit may take, both ends included.
type Bound struct{ Min, Max int }

// LimitIssue is a limit outside its bounds: the field (its JSON name) and why.
type LimitIssue struct{ Field, Reason string }

// The limits' names, in the order the settings show them and Check reports them.
const (
	FieldScriptBytes   = "scriptBytes"
	FieldRunTimeoutMs  = "runTimeoutMs"
	FieldCPUMs         = "cpuMs"
	FieldMemoryBytes   = "memoryBytes"
	FieldMaxCalls      = "maxCalls"
	FieldResultBytes   = "resultBytes"
	FieldAnswerBytes   = "answerBytes"
	FieldRunsPerPerson = "runsPerPerson"
)

// LimitFields are the limits' names in order.
var LimitFields = []string{
	FieldScriptBytes, FieldRunTimeoutMs, FieldCPUMs, FieldMemoryBytes, FieldMaxCalls, FieldResultBytes,
	FieldAnswerBytes, FieldRunsPerPerson,
}

// limitBounds are the bounds of each limit. The maximums of cpuMs, memoryBytes and resultBytes are
// the runner's hard ceilings (it refuses a start past them), as is the runner idle time the longest
// run gives.
var limitBounds = map[string]Bound{
	FieldScriptBytes:   {1 << 10, 256 << 10},
	FieldRunTimeoutMs:  {10_000, 600_000},
	FieldCPUMs:         {1_000, 60_000},
	FieldMemoryBytes:   {16 << 20, 256 << 20},
	FieldMaxCalls:      {1, 10_000},
	FieldResultBytes:   {1_000, 100_000},
	FieldAnswerBytes:   {64 << 10, AnswerBytesCeiling},
	FieldRunsPerPerson: {1, 100},
}

// Bounds are the bounds of each limit, by name.
func Bounds() map[string]Bound {
	out := make(map[string]Bound, len(limitBounds))
	for k, v := range limitBounds {
		out[k] = v
	}
	return out
}

// Check is every limit outside its bounds, in LimitFields order; none when l may be stored.
// RunsPerPerson nil (off) is valid.
func (l Limits) Check() []LimitIssue {
	var issues []LimitIssue
	for _, f := range LimitFields {
		v, on := l.value(f)
		if !on {
			continue
		}
		b := limitBounds[f]
		if v >= b.Min && v <= b.Max {
			continue
		}
		reason := "expected an integer from " + strconv.Itoa(b.Min) + " to " + strconv.Itoa(b.Max)
		if f == FieldAnswerBytes && v > b.Max {
			reason += ": it may only be lowered (the runner's resume body limit is sized for 2 MiB)"
		}
		issues = append(issues, LimitIssue{Field: f, Reason: reason})
	}
	return issues
}

// value is the limit named f; on false for runsPerPerson when it is off.
func (l Limits) value(f string) (int, bool) {
	switch f {
	case FieldScriptBytes:
		return l.ScriptBytes, true
	case FieldRunTimeoutMs:
		return l.RunTimeoutMs, true
	case FieldCPUMs:
		return l.CPUMs, true
	case FieldMemoryBytes:
		return l.MemoryBytes, true
	case FieldMaxCalls:
		return l.MaxCalls, true
	case FieldResultBytes:
		return l.ResultBytes, true
	case FieldAnswerBytes:
		return l.AnswerBytes, true
	case FieldRunsPerPerson:
		if l.RunsPerPerson == nil {
			return 0, false
		}
		return *l.RunsPerPerson, true
	}
	return 0, false
}

// RunTimeout is the whole run's limit as a duration.
func (l Limits) RunTimeout() time.Duration { return time.Duration(l.RunTimeoutMs) * time.Millisecond }

// SlotWindow is how long a run slot counts: the whole run and a margin. An older slot is a dead
// replica's.
func (l Limits) SlotWindow() time.Duration { return l.RunTimeout() + slotMargin }

// IdleMs is the runner's idle limit of a run: the whole run plus a margin, at most the runner's
// ceiling. It is derived, never set.
func (l Limits) IdleMs() int { return min(l.RunTimeoutMs+idleMarginMs, idleCeilingMs) }

// RunCap is the cap of runs per person in progress; 0 when it is off.
func (l Limits) RunCap() int {
	if l.RunsPerPerson == nil {
		return 0
	}
	return *l.RunsPerPerson
}

// The limits of design section 9 as they were before they became settings. They go once every
// reader takes a Limits snapshot instead.
const (
	MaxScriptBytes    = 64 << 10
	RunTimeout        = 120 * time.Second
	MaxCalls          = 200
	MaxResultBytes    = 24_000
	MaxAnswerBytes    = 2 << 20
	MaxRunsInProgress = 2
	RunSlotWindow     = RunTimeout + 10*time.Second
	CPUMs             = 10_000
	MemoryBytes       = 64 << 20
	IdleMs            = 130_000
)

const (
	// MaxMessage bounds the message of a ScriptError, in code points.
	MaxMessage = 2000
	// MaxDescribeTools bounds the tools of one describe call.
	MaxDescribeTools = 20
	// ViolationsToBlock contract violations within ViolationWindow of each other, from at least
	// ViolationPeople people, block a tool.
	ViolationsToBlock = 3
	// ViolationPeople is how many distinct people the blocking violations must come from: one person
	// alone never blocks a tool for everyone.
	ViolationPeople = 2
	// ViolationWindow is how close together the blocking violations must be, first to last. A
	// blocked tool stays blocked: the window does not expire it.
	ViolationWindow = 24 * time.Hour
)
