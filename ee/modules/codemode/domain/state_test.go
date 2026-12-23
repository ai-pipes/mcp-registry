// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"testing"
	"time"
)

func TestStatusOf(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	// row is an enablement the administrator confirmed as reads-only, so the server's hint does
	// not matter; unconfirmed is one enabled while the server claimed readOnlyHint true.
	row := func(contract, input string) *Enablement {
		return &Enablement{ContractSHA256: contract, InputSHA256: input, ConfirmedReadsOnly: true}
	}
	violated := func(contract, input string) *Enablement {
		e := row(contract, input)
		e.Violated = true
		return e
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
		{"violated", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: violated("c", "i")}, StatusViolated, reasonViolated},
		{"violated stays violated 48 hours later", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: violated("c", "i"), Now: now.Add(48 * time.Hour)}, StatusViolated, reasonViolated},
		{"unconfirmed, the server still claims reads-only", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", ClaimsReadOnly: true, Enabled: unconfirmed("c", "i")}, StatusEnabled, ""},
		{"unconfirmed, the server no longer claims reads-only", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: unconfirmed("c", "i")}, StatusStale, "the server no longer claims the tool only reads"},
		{"confirmed, the server no longer claims reads-only", StateInput{Source: SourceUpstream, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: row("c", "i")}, StatusEnabled, ""},
		{"unconfirmed and violated is violated", StateInput{Source: SourcePinned, ContractSHA256: "c", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: &Enablement{ContractSHA256: "c", InputSHA256: "i", Violated: true}}, StatusViolated, reasonViolated},
		{"unconfirmed, another contract: ready", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: unconfirmed("old", "i")}, StatusReady, ""},
		{"violated, another contract: ready", StateInput{Source: SourcePinned, ContractSHA256: "new", ContractInputSHA256: "i", InstalledInputSHA256: "i", Enabled: violated("old", "i")}, StatusReady, ""},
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

// recordAll adds the violations at (person, offset) pairs one by one, as the store does.
func recordAll(base time.Time, seen ...Violation) ([]Violation, bool) {
	var v []Violation
	violated := false
	for _, x := range seen {
		v, violated = AddViolation(v, violated, Violation{At: base.Add(x.At.Sub(time.Time{})), Person: x.Person})
	}
	return v, violated
}

// vio is a violation of person, offset after the base time.
func vio(person string, offset time.Duration) Violation {
	return Violation{At: time.Time{}.Add(offset), Person: person}
}

func TestOnePersonAloneNeverViolatesATool(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	v, violated := recordAll(base, vio("a", 0), vio("a", time.Minute), vio("a", 2*time.Minute), vio("a", 3*time.Minute), vio("a", 4*time.Minute))
	if violated {
		t.Fatal("5 violations of one person made the tool violated")
	}
	// Bounded: the last two of the person.
	if len(v) != 2 || !v[0].At.Equal(base.Add(3*time.Minute)) || !v[1].At.Equal(base.Add(4*time.Minute)) {
		t.Fatalf("kept %v", v)
	}
}

func TestTwoPeopleThreeViolationsIn24HoursViolateATool(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for name, seen := range map[string][]Violation{
		"a a b":                  {vio("a", 0), vio("a", time.Hour), vio("b", 2*time.Hour)},
		"a b a":                  {vio("a", 0), vio("b", time.Hour), vio("a", 2*time.Hour)},
		"a flooding, then b":     {vio("a", 0), vio("a", 1), vio("a", 2), vio("a", 3), vio("b", time.Hour)},
		"exactly 24 hours apart": {vio("a", 0), vio("b", time.Hour), vio("a", ViolationWindow)},
	} {
		if _, violated := recordAll(base, seen...); !violated {
			t.Errorf("%s: not violated", name)
		}
	}
	for name, seen := range map[string][]Violation{
		"two people, two violations": {vio("a", 0), vio("b", time.Hour)},
		"just over 24 hours":         {vio("a", 0), vio("b", time.Hour), vio("a", ViolationWindow+time.Second)},
		"spread over 30 hours":       {vio("a", 0), vio("b", 15*time.Hour), vio("c", 30*time.Hour)},
	} {
		if _, violated := recordAll(base, seen...); violated {
			t.Errorf("%s: violated", name)
		}
	}
}

func TestViolatedIsSticky(t *testing.T) {
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	v, violated := recordAll(base, vio("a", 0), vio("b", time.Minute), vio("a", 2*time.Minute))
	if !violated {
		t.Fatal("not violated")
	}
	// Later violations of one person, days later, change nothing: the tool stays violated and keeps
	// the violations that made it so.
	got, still := AddViolation(v, true, Violation{At: base.Add(72 * time.Hour), Person: "a"})
	if !still || len(got) != 3 || !got[2].At.Equal(base.Add(2*time.Minute)) {
		t.Fatalf("got %v %v", got, still)
	}
}

func TestAddViolationDoesNotChangeItsInput(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	in := []Violation{{At: base.Add(time.Hour), Person: "a"}}
	AddViolation(in, false, Violation{At: base, Person: "b"})
	if len(in) != 1 || in[0].Person != "a" {
		t.Fatal("the input slice was changed")
	}
}
