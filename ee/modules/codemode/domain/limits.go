// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "time"

// The limits of design section 9. They are constants: no setting changes them.
const (
	// MaxScriptBytes bounds a script (1 to MaxScriptBytes bytes).
	MaxScriptBytes = 64 << 10
	// RunTimeout bounds a whole run, tool calls included.
	RunTimeout = 120 * time.Second
	// MaxCalls bounds the tool calls of one run; every page counts.
	MaxCalls = 200
	// MaxResultBytes bounds the JSON of a run's result.
	MaxResultBytes = 24_000
	// MaxAnswerBytes bounds one upstream answer.
	MaxAnswerBytes = 2 << 20
	// MaxRunsInProgress bounds the runs of one person at a time, across all gateway replicas.
	MaxRunsInProgress = 2
	// RunSlotWindow is how long a run slot counts: an older one is a dead replica's.
	RunSlotWindow = RunTimeout + 10*time.Second
)

// The limits the runner enforces on a script.
const (
	CPUMs       = 10_000
	MemoryBytes = 64 << 20
	IdleMs      = 130_000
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
