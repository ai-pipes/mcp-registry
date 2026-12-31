package domain_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	agentA = "11111111-1111-4111-8111-111111111111"
	agentB = "22222222-2222-4222-8222-222222222222"
)

func TestNormalizeNeeds(t *testing.T) {
	in := []domain.BridgeNeed{
		{Server: "zeta", ServerName: "Zeta", AgentID: agentB, Skills: []string{"b", "a", "b"}},
		{Server: "beta", ServerName: "Beta", AgentID: agentA, Skills: []string{"x"}},
		{Server: "alpha", ServerName: "Alpha", AgentID: agentB, Skills: []string{"c"}},
	}
	got, err := domain.NormalizeNeeds(in)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, n := range got {
		order = append(order, n.Server+"="+strings.Join(n.Skills, ","))
	}
	if want := []string{"beta=x", "alpha=c", "zeta=a,b"}; !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	if got[2].ServerName != "Zeta" || got[2].AgentID != agentB {
		t.Fatalf("fields lost: %+v", got[2])
	}
	if !slices.Equal(in[0].Skills, []string{"b", "a", "b"}) || in[0].Server != "zeta" {
		t.Fatalf("the input was changed: %+v", in)
	}
	// The card's `requires` is always an array, so nothing needed is an empty list, not nil.
	if empty, err := domain.NormalizeNeeds(nil); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("no needs: %#v %v", empty, err)
	}
}

func TestNormalizeNeedsLimits(t *testing.T) {
	skills := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("s%03d", i)
		}
		return out
	}
	needs := func(entries, perEntry int) []domain.BridgeNeed {
		out := make([]domain.BridgeNeed, entries)
		for i := range out {
			out[i] = domain.BridgeNeed{Server: fmt.Sprintf("s%02d", i), AgentID: agentA, Skills: skills(perEntry)}
		}
		return out
	}
	one := func(agent, skill string) []domain.BridgeNeed {
		return []domain.BridgeNeed{{Server: "s", AgentID: agent, Skills: []string{skill}}}
	}
	for _, c := range []struct {
		name string
		in   []domain.BridgeNeed
		ok   bool
	}{
		{"64 entries", needs(64, 4), true},
		{"65 entries", needs(65, 1), false},
		{"256 pairs", needs(1, 256), true},
		{"257 pairs", needs(1, 257), false},
		{"pairs over several entries", append(needs(1, 256), one(agentB, "x")...), false},
		{"a pair counts once over two entries", needs(2, 256), true},
		{"128 byte skill", one(agentA, strings.Repeat("x", 128)), true},
		{"129 byte skill", one(agentA, strings.Repeat("x", 129)), false},
		{"not a uuid", one("extractor", "x"), false},
		{"no agent", one("", "x"), false},
		// The registry drops the whole manifest for any of these.
		{"no skills", []domain.BridgeNeed{{Server: "s", AgentID: agentA}}, false},
		{"empty list of skills", []domain.BridgeNeed{{Server: "s", AgentID: agentA, Skills: []string{}}}, false},
		{"empty skill", one(agentA, ""), false},
		{"space in a skill", one(agentA, "extract content"), false},
		{"padded skill", one(agentA, " x"), false},
		{"non-ASCII skill", one(agentA, "\u00e9"), false},
		{"quote in a skill", one(agentA, `a"b`), false},
		{"backslash in a skill", one(agentA, `a\b`), false},
		{"control byte in a skill", one(agentA, "a\x7f"), false},
		{"the ends of the printable range", one(agentA, "!~"), true},
		// Two entries of one server would have no order of their own.
		{"a server twice", append(one(agentA, "x"), one(agentA, "y")...), false},
	} {
		got, err := domain.NormalizeNeeds(c.in)
		if c.ok {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err == nil || err.Code != domain.CodeInvalidInput || got != nil {
			t.Errorf("%s: got %d needs, error %v, want invalid_input", c.name, len(got), err)
		}
	}
}

func TestFreshSignIn(t *testing.T) {
	start := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name     string
		authTime time.Time
		want     bool
	}{
		{"no auth_time", time.Time{}, false},
		{"after the start", start.Add(10 * time.Second), true},
		{"59 s before", start.Add(-59 * time.Second), true},
		{"60 s before", start.Add(-time.Minute), true},
		{"61 s before", start.Add(-61 * time.Second), false},
	} {
		if got := domain.FreshSignIn(c.authTime, start); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSameOrigin(t *testing.T) {
	const issuer = "https://reg.example"
	for candidate, want := range map[string]bool{
		"https://reg.example/consent/x":      true,
		"HTTPS://REG.example/consent/x":      true,
		"https://other.example/consent/x":    false,
		"https://reg.example.evil/consent/x": false,
		"https://reg.example:8443/consent/x": false,
		// Decided: the default port is not normalised away.
		"https://reg.example:443/consent/x":  false,
		"http://reg.example/consent/x":       false,
		"https://user:" + "pw@reg.example/x": false,
		"/consent/x":                         false,
		"//reg.example/consent/x":            false,
		"javascript:alert(1)":                false,
		"https:///consent/x":                 false,
		"https://reg.example/%zz":            false,
		"":                                   false,
	} {
		if got := domain.SameOrigin(candidate, issuer); got != want {
			t.Errorf("SameOrigin(%q) = %v, want %v", candidate, got, want)
		}
	}
	if !domain.SameOrigin("https://reg.example/x", "https://REG.example") {
		t.Error("the case of the issuer's host matters")
	}
	if domain.SameOrigin("ftp://reg.example/x", "ftp://reg.example") {
		t.Error("an origin that is not http(s) is accepted")
	}
}

func TestIsDelegationState(t *testing.T) {
	for state, want := range map[string]bool{"dlg.abc": true, "abc": false, "dlgabc": false, "x.dlg.abc": false, "": false} {
		if got := domain.IsDelegationState(state); got != want {
			t.Errorf("IsDelegationState(%q) = %v, want %v", state, got, want)
		}
	}
	if domain.DelegationStatePrefix != "dlg." {
		t.Fatalf("prefix %q", domain.DelegationStatePrefix)
	}
}

func TestIsAgentID(t *testing.T) {
	if !domain.IsAgentID("0d6e3f9a-1b2c-4d3e-8f4a-5b6c7d8e9f01") || domain.IsAgentID("0D6E3F9A-1B2C-4D3E-8F4A-5B6C7D8E9F01") || domain.IsAgentID("x") {
		t.Fatal("IsAgentID")
	}
}
