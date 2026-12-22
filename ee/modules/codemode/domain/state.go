// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import "time"

// ToolStatus is where a tool stands for code mode (design 5.3). Only an enabled tool can be called.
type ToolStatus string

// The states of a tool.
const (
	StatusNoContract ToolStatus = "no_contract"
	StatusReady      ToolStatus = "ready"
	StatusEnabled    ToolStatus = "enabled"
	StatusStale      ToolStatus = "stale"
	StatusViolated   ToolStatus = "violated"
)

// Source is where a tool's contract comes from.
type Source string

// The sources of a contract: a pinned contract file, the upstream output schema, or none.
const (
	SourcePinned   Source = "pinned"
	SourceUpstream Source = "upstream"
	SourceNone     Source = ""
)

// Enablement is the stored decision to enable a tool: the contract and the input schema it was
// enabled against, the recent contract violations, and whether the administrator confirmed that the
// tool only reads (asked when the server did not claim readOnlyHint true).
type Enablement struct {
	ContractSHA256, InputSHA256 string
	Violations                  []time.Time
	ConfirmedReadsOnly          bool
}

// StateInput is everything StatusOf needs.
type StateInput struct {
	Source               Source
	ContractSHA256       string // of the current contract ("" without one)
	ContractInputSHA256  string // the input schema hash the contract was written for (pinned); = installed for upstream
	InstalledInputSHA256 string
	Enabled              *Enablement // nil: no row
	// ClaimsReadOnly is true while the server's readOnlyHint is true. The hint is the server's
	// claim, not a fact (design D7): an enablement made without confirmation lasts only while the
	// claim does.
	ClaimsReadOnly bool
	Now            time.Time
}

const (
	reasonSchemaChanged = "the input schema changed"
	reasonUnconfirmed   = "the server no longer claims the tool only reads"
)

// StatusOf is the state of a tool and, for no_contract, stale and violated, the reason.
func StatusOf(in StateInput) (ToolStatus, string) {
	if in.Source == SourceNone || in.ContractSHA256 == "" {
		return StatusNoContract, "the tool has no contract"
	}
	e := in.Enabled
	if e == nil || e.ContractSHA256 != in.ContractSHA256 {
		// Never enabled, or enabled against another contract: it has to be enabled again.
		if in.ContractInputSHA256 != in.InstalledInputSHA256 {
			return StatusStale, reasonSchemaChanged
		}
		return StatusReady, ""
	}
	switch {
	case Violated(e.Violations):
		return StatusViolated, "3 violations in 24 hours"
	case e.InputSHA256 != in.InstalledInputSHA256:
		return StatusStale, reasonSchemaChanged
	case !in.ClaimsReadOnly && !e.ConfirmedReadsOnly:
		// Enabled on the server's word, which it has taken back: enable it again, confirming.
		return StatusStale, reasonUnconfirmed
	}
	return StatusEnabled, ""
}

// AddViolation appends a violation and keeps the last ViolationsToBlock, oldest first. It does not
// change v.
func AddViolation(v []time.Time, at time.Time) []time.Time {
	out := append(append(make([]time.Time, 0, len(v)+1), v...), at)
	if len(out) > ViolationsToBlock {
		out = out[len(out)-ViolationsToBlock:]
	}
	return out
}

// Violated is true when the last ViolationsToBlock violations lie within ViolationWindow of each
// other, measured from the first of them to the last (exactly ViolationWindow apart still counts).
// It does not depend on the current time: a violated tool stays violated until an admin enables it
// again or a new contract is imported (design 5.3).
func Violated(v []time.Time) bool {
	if len(v) < ViolationsToBlock {
		return false
	}
	last := v[len(v)-ViolationsToBlock:]
	return last[len(last)-1].Sub(last[0]) <= ViolationWindow
}
