// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package infra_test

import (
	"reflect"
	"sort"
	"testing"
)

// fieldGap is what the answers never showed about a field of a contract.
type fieldGap string

const (
	neverPresent fieldGap = "never present"
	neverAbsent  fieldGap = "never absent" // for an optional field
)

// fieldException waives one gap of one field, with the reason the seed cannot close it.
type fieldException struct {
	gap    fieldGap
	reason string
}

// fieldCoverage compares the fields of a contract (name -> required) with what the answers showed.
// Each gap not waived by an exception of that very gap is a failure, as is an exception no gap
// needed; waived lists the gaps the exceptions covered. Both are sorted.
func fieldCoverage(fields, present, absent map[string]bool, exceptions map[string]fieldException) (failures, waived []string) {
	used := map[string]bool{}
	for name, required := range fields {
		var gaps []fieldGap
		if !present[name] {
			gaps = append(gaps, neverPresent)
		}
		if !required && !absent[name] {
			gaps = append(gaps, neverAbsent)
		}
		for _, g := range gaps {
			if ex, ok := exceptions[name]; ok && ex.gap == g {
				used[name] = true
				waived = append(waived, name+": "+string(g)+" ("+ex.reason+")")
				continue
			}
			failures = append(failures, name+": "+string(g))
		}
	}
	for name, ex := range exceptions {
		if !used[name] {
			failures = append(failures, "exception "+name+" ("+string(ex.gap)+") is not needed (or names no field of the contract)")
		}
	}
	sort.Strings(failures)
	sort.Strings(waived)
	return failures, waived
}

func TestFieldCoverageExceptionWaivesOnlyItsGap(t *testing.T) {
	fields := map[string]bool{"t /gone": false, "t /always": false, "t /req": true, "t /ok": false}
	present := map[string]bool{"t /always": true, "t /req": true, "t /ok": true}
	absent := map[string]bool{"t /gone": true, "t /ok": true}
	exceptions := map[string]fieldException{
		// A field that disappeared entirely: its never-absent exception must not hide it.
		"t /gone":   {neverAbsent, "r"},
		"t /always": {neverAbsent, "r"},
		"t /unused": {neverPresent, "r"},
	}
	failures, waived := fieldCoverage(fields, present, absent, exceptions)
	wantFailures := []string{
		"exception t /gone (never absent) is not needed (or names no field of the contract)",
		"exception t /unused (never present) is not needed (or names no field of the contract)",
		"t /gone: never present",
	}
	if !reflect.DeepEqual(failures, wantFailures) {
		t.Errorf("failures = %q, want %q", failures, wantFailures)
	}
	if want := []string{"t /always: never absent (r)"}; !reflect.DeepEqual(waived, want) {
		t.Errorf("waived = %q, want %q", waived, want)
	}
}

func TestFieldCoverageRequiredFieldNeedsOnlyPresence(t *testing.T) {
	failures, waived := fieldCoverage(map[string]bool{"t /req": true}, map[string]bool{}, map[string]bool{}, nil)
	if want := []string{"t /req: never present"}; !reflect.DeepEqual(failures, want) || waived != nil {
		t.Errorf("failures = %q, waived = %q, want %q and none", failures, waived, want)
	}
}
