// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

func TestStatusOf(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	v3 := []time.Time{now.Add(-3 * time.Hour), now.Add(-2 * time.Hour), now.Add(-time.Hour)}
	// row is an enablement the administrator confirmed as reads-only, so the server's hint does
	// not matter; unconfirmed is one enabled while the server claimed readOnlyHint true.
	row := func(contract, input string, v ...time.Time) *Enablement {
		return &Enablement{ContractSHA256: contract, InputSHA256: input, Violations: v, ConfirmedReadsOnly: true}
	}
	unconfirmed := func(contract, input string) *Enablement {
		return &Enablement{ContractSHA256: contract, InputSHA256: input}
	}
	cases := []struct {
		name   string
		in     StateInput
		status ToolStatus
		reason string
	}{
		{"no contract", StateInput{Source: SourceNone, InstalledInputSHA256: "i"}, StatusNoContract, "the tool has no contract"},
		{"no contract ignores a row", StateInput{Enabled: row("c", "i"), InstalledInputSHA256: "i"}, StatusNoContract, "the tool has no contract"},
		{"pinned, no row", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i"}, StatusReady, ""},
		{"pinned, schema moved", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "old", InstalledInputSHA256: "i"}, StatusStale, "the input schema changed"},
		{"upstream, no row", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i"}, StatusReady, ""},
		{"another contract imported, same schema", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("old", "i")}, StatusReady, ""},
		{"another contract imported, schema moved", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "x", InstalledInputSHA256: "i", Enabled: row("old", "i")}, StatusStale, "the input schema changed"},
		{"enabled", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StatusEnabled, ""},
		{"enabled, pin moved but stored schema equals installed", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "old", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StatusEnabled, ""},
		{"enabled, installed schema changed", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "j", Enabled: row("c", "i")}, StatusStale, "the input schema changed"},
		{"violated", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", v3...)}, StatusViolated, "3 violations in 24 hours"},
		{"violated stays violated 48 hours later", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", v3...), Now: now.Add(48 * time.Hour)}, StatusViolated, "3 violations in 24 hours"},
		{"unconfirmed, the server still claims reads-only", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", ClaimsReadOnly: true, Enabled: unconfirmed("c", "i")}, StatusEnabled, ""},
		{"unconfirmed, the server no longer claims reads-only", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: unconfirmed("c", "i")}, StatusStale, "the server no longer claims the tool only reads"},
		{"confirmed, the server no longer claims reads-only", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StatusEnabled, ""},
		{"unconfirmed and violated is violated", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: &Enablement{ContractSHA256: "c", InputSHA256: "i", Violations: v3}}, StatusViolated, "3 violations in 24 hours"},
		{"unconfirmed, another contract: ready", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: unconfirmed("old", "i")}, StatusReady, ""},
		{"violations spread over more than 24 hours", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i", now.Add(-30*time.Hour), now.Add(-29*time.Hour), now.Add(-time.Hour))}, StatusEnabled, ""},
	}
	for _, c := range cases {
		if c.in.Now.IsZero() {
			c.in.Now = now
		}
		if s, r := StatusOf(c.in); s != c.status || r != c.reason {
			t.Errorf("%s: got %s %q, want %s %q", c.name, s, r, c.status, c.reason)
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
