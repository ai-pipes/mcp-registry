//go:build compat

package harness

import (
	"fmt"
	"sort"
	"strings"
)

// frozenDir holds the frozen schemas of the reference release: copies of compat/schemas from
// 2.2.1 for the contracts the next release changes, which make compat-schemas never rewrites.
const frozenDir = "schemas-2.2.1"

// frozenPrefix marks a contract name that is validated against the frozen schema of the reference
// release (compat/schemas-2.2.1/<name>.json) instead of compat/schemas: "2.2.1:AuditList". The
// harness picks the directory from the prefix; the name itself stays a bare contract name (no path).
const frozenPrefix = "2.2.1:"

// frozenContracts is the one table of response contracts the next release changes, each with every
// deviation that shapes it: one that changes its fields, and one that adds a route serving it (a
// body such a route returns already has the current fields). Response.JSON applies it: when NONE
// of them is selected (the reference) the body must match the frozen 2.2.1 schema, else the
// current one. A selection that picks some but not all of one contract's deviations is refused at
// stack start (frozenSelectionProblem), since neither schema then describes every body.
var frozenContracts = map[string][]Deviation{
	// ip, requestId and via.
	"AuditEntry": {DevAuditContext},
	"AuditList":  {DevAuditContext},
	// access.users, and access.groups may be empty when people are named.
	"ServerView": {DevAccessUsers},
	"ServerList": {DevAccessUsers},
}

// frozenSelectionProblem refuses a selection that picks some but not all of the deviations of one
// contract of table, naming the contract, the selected and the missing ids.
func frozenSelectionProblem(fixed map[Deviation]bool, table map[string][]Deviation) error {
	names := make([]string, 0, len(table))
	for name := range table {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var picked, missing []string
		for _, d := range table[name] {
			if fixed[d] {
				picked = append(picked, string(d))
			} else {
				missing = append(missing, string(d))
			}
		}
		if len(picked) > 0 && len(missing) > 0 {
			return fmt.Errorf("%s: the response contract %s is shaped by %s together; the selection has %s but not %s (select all of them or none)",
				FixedEnv, name, strings.Join(append(append([]string{}, picked...), missing...), ", "), strings.Join(picked, ", "), strings.Join(missing, ", "))
		}
	}
	return nil
}

// ContractFor is name when the stack selects dev, else the frozen 2.2.1 form of name, for a
// scenario that names the deviation itself. Response.JSON already does this for every contract of
// frozenContracts (by the image that answered), so ContractFor states it where a scenario judges
// the deviation; a name that carries the frozen prefix is kept by Response.JSON.
func ContractFor(s *Stack, name string, dev Deviation) string {
	if s.Fixed(dev) {
		return name
	}
	return frozenPrefix + name
}

// contractFor applies frozenContracts for a response received by a stack with the selection fixed
// (nil: not received from a stack, nothing is frozen). A name that already carries the frozen
// prefix is kept.
func contractFor(fixed map[Deviation]bool, name string) string {
	if fixed == nil || strings.HasPrefix(name, frozenPrefix) {
		return name
	}
	base, _ := strings.CutSuffix(name, "[]")
	devs, ok := frozenContracts[base]
	if !ok {
		return name
	}
	for _, dev := range devs {
		if fixed[dev] {
			return name
		}
	}
	return frozenPrefix + name
}
