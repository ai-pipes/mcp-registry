// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

func TestStateOf(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	v3 := []time.Time{now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), now.Add(-time.Hour)}
	row := func(contract, input string, v ...time.Time) *Enablement {
		return &Enablement{ContractSHA256: contract, InputSHA256: input, Violations: v}
	}
	cases := []struct {
		name   string
		in     StateInput
		state  State
		reason string
	}{
		{"no contract", StateInput{Source: SourceNone, InstalledInputSHA256: "i"}, StateNoContract, "the tool has no contract"},
		{"no contract ignores a row", StateInput{Enabled: row("c", "i"), InstalledInputSHA256: "i"}, StateNoContract, "the tool has no contract"},
		{"pinned, no row", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i"}, StateReady, ""},
		{"pinned, schema moved", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "old", InstalledInputSHA256: "i"}, StateStale, "the input schema changed"},
		{"upstream, no row", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i"}, StateReady, ""},
		{"another contract imported, same schema", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("old", "i")}, StateReady, ""},
		{"another contract imported, schema moved", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "x", InstalledInputSHA256: "i", Enabled: row("old", "i")}, StateStale, "the input schema changed"},
		{"enabled", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StateEnabled, ""},
		{"enabled, pin moved but stored schema equals installed", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "old", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StateEnabled, ""},
		{"enabled, installed schema changed", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "j", Enabled: row("c", "i")}, StateStale, "the input schema changed"},
		{"violated", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", v3...)}, StateViolated, "3 violations in 24 hours"},
		{"violated stays violated 48 hours later", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", v3...), Now: now.Add(48 * time.Hour)}, StateViolated, "3 violations in 24 hours"},
		{"violations spread over more than 24 hours", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", now.Add(-30*time.Hour), now.Add(-29*time.Hour), now.Add(-time.Hour))}, StateEnabled, ""},
	}
	for _, c := range cases {
		if c.in.Now.IsZero() {
			c.in.Now = now
		}
		if s, r := StateOf(c.in); s != c.state || r != c.reason {
			t.Errorf("%s: got %s %q, want %s %q", c.name, s, r, c.state, c.reason)
		}
	}
}

func TestAddViolationKeepsTheLastThree(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var v []time.Time
	for i := 0; i < 5; i++ {
		v = AddViolation(v, base.Add(time.Duration(i)*time.Minute))
	}
	if len(v) != 3 || !v[0].Equal(base.Add(2*time.Minute)) || !v[2].Equal(base.Add(4*time.Minute)) {
		t.Fatalf("%v", v)
	}
	in := []time.Time{base}
	AddViolation(in, base.Add(time.Hour))
	if len(in) != 1 {
		t.Fatal("the input slice was changed")
	}
}

func TestViolatedIsMeasuredFirstToThird(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	three := func(span time.Duration) []time.Time {
		return []time.Time{base, base.Add(span / 2), base.Add(span)}
	}
	if !Violated(three(ViolationWindow - time.Second)) {
		t.Fatal("just inside the window")
	}
	if !Violated(three(ViolationWindow)) {
		t.Fatal("exactly 24 hours from the first to the third counts")
	}
	if Violated(three(ViolationWindow + time.Second)) {
		t.Fatal("just outside the window")
	}
	if Violated(three(time.Hour)[:2]) || Violated(nil) {
		t.Fatal("fewer than three")
	}
	// Only the last three count: an old fourth one does not widen the span.
	if !Violated(append([]time.Time{base.Add(-100 * time.Hour)}, three(time.Hour)...)) {
		t.Fatal("the last three are within the window")
	}
}
