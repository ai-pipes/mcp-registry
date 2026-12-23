// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"sort"
	"time"
)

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

// Violation is one contract violation of a tool: when it happened and the person whose run met it
// (a user id, never a name).
type Violation struct {
	At     time.Time
	Person string
}

// Enablement is the stored decision to enable a tool: the contract and the input schema it was
// enabled against, whether the tool became violated, and whether the administrator confirmed that
// the tool only reads (asked when the server did not claim readOnlyHint true).
type Enablement struct {
	ContractSHA256, InputSHA256 string
	// Violated is set once the tool's violations met the rule of AddViolation. It is sticky: only an
	// administrator enabling the tool again clears it.
	Violated           bool
	ConfirmedReadsOnly bool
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
	reasonViolated      = "3 violations in 24 hours from at least 2 people"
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
	case e.Violated:
		return StatusViolated, reasonViolated
	case e.InputSHA256 != in.InstalledInputSHA256:
		return StatusStale, reasonSchemaChanged
	case !in.ClaimsReadOnly && !e.ConfirmedReadsOnly:
		// Enabled on the server's word, which it has taken back: enable it again, confirming.
		return StatusStale, reasonUnconfirmed
	}
	return StatusEnabled, ""
}

// AddViolation records the violation nv of a tool whose recent violations are v (violated: the tool
// is violated already). It returns the violations to keep and whether the tool is now violated: when
// ViolationsToBlock violations within ViolationWindow of each other come from at least
// ViolationPeople distinct people (design 5.3: one odd record, or one person, does not switch a
// tool off for everyone). The kept violations are those within ViolationWindow of the latest, at most
// ViolationsToBlock-1 per person: enough to tell, and bounded. A violated tool keeps the violations
// that made it so, and stays violated. It does not change v.
func AddViolation(v []Violation, violated bool, nv Violation) ([]Violation, bool) {
	if violated {
		return append([]Violation(nil), v...), true
	}
	all := append(append(make([]Violation, 0, len(v)+1), v...), nv)
	sort.SliceStable(all, func(i, j int) bool { return all[i].At.Before(all[j].At) })
	latest := all[len(all)-1].At
	perPerson := map[string]int{}
	kept := make([]Violation, 0, len(all))
	for i := len(all) - 1; i >= 0; i-- {
		x := all[i]
		if latest.Sub(x.At) > ViolationWindow || perPerson[x.Person] >= ViolationsToBlock-1 {
			continue
		}
		perPerson[x.Person]++
		kept = append(kept, x)
	}
	// Oldest first.
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	// Every kept violation lies within ViolationWindow of the latest, so any ViolationsToBlock of
	// them lie within it of each other.
	return kept, len(kept) >= ViolationsToBlock && len(perPerson) >= ViolationPeople
}
