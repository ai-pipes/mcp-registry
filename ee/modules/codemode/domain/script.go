// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"regexp"
	"sort"
)

// ErrorKind says what ended a run (design 9 and 10).
type ErrorKind string

// The kinds of error that end a run.
const (
	ErrSyntax      ErrorKind = "syntax"
	ErrType        ErrorKind = "type"
	ErrRuntime     ErrorKind = "runtime"
	ErrTool        ErrorKind = "tool"
	ErrContract    ErrorKind = "contract"
	ErrLimit       ErrorKind = "limit"
	ErrUnavailable ErrorKind = "unavailable"
)

// LimitName names the limit that ended a run with kind limit.
type LimitName string

// The limits that end a run with kind limit.
const (
	LimitRunTime        LimitName = "run_time"
	LimitCPUTime        LimitName = "cpu_time"
	LimitMemory         LimitName = "memory"
	LimitCalls          LimitName = "calls"
	LimitAnswerSize     LimitName = "answer_size"
	LimitResultSize     LimitName = "result_size"
	LimitRunsInProgress LimitName = "runs_in_progress"
)

// ScriptError is why a run did not produce a result.
type ScriptError struct {
	Kind    ErrorKind
	Message string    // clipped to MaxMessage code points
	Line    int       // 0 = none
	Tool    string    // "<server>.<tool>", for tool and contract
	Limit   LimitName // for limit
}

// NewScriptError builds a ScriptError, clipping the message to MaxMessage code points. An empty
// message is a programming error: the agent has nothing to act on.
func NewScriptError(kind ErrorKind, message string) ScriptError {
	if message == "" {
		panic("codemode: a script error needs a message")
	}
	if r := []rune(message); len(r) > MaxMessage {
		message = string(r[:MaxMessage])
	}
	return ScriptError{Kind: kind, Message: message}
}

// Outcome is how a run ended, as it is journalled.
type Outcome string

// The outcomes that are not errors.
const (
	// OutcomeOK: the run produced a result.
	OutcomeOK Outcome = "ok"
	// OutcomeCancelled means the agent left. It is never a ScriptError.
	OutcomeCancelled Outcome = "cancelled"
)

// The seven error kinds are outcomes too.
const (
	OutcomeSyntax      Outcome = "syntax"
	OutcomeType        Outcome = "type"
	OutcomeRuntime     Outcome = "runtime"
	OutcomeTool        Outcome = "tool"
	OutcomeContract    Outcome = "contract"
	OutcomeLimit       Outcome = "limit"
	OutcomeUnavailable Outcome = "unavailable"
)

// OutcomeOf is the outcome of a run that ended with e (nil: it succeeded).
func OutcomeOf(e *ScriptError) Outcome {
	if e == nil {
		return OutcomeOK
	}
	return Outcome(e.Kind)
}

var scriptName = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// ScriptNames is every identifier-like token anywhere in the script, distinct and sorted. It does
// not parse strings or comments: a name too many gives one stub too many, and a name inside an
// f-string is not lost.
func ScriptNames(script string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range scriptName.FindAllString(script, -1) {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
