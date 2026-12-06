//go:build compat

package harness

import (
	"strings"
	"testing"
)

func TestEditionFollowsTheEnvironment(t *testing.T) {
	for _, c := range []struct {
		value, want string
		ee          bool
	}{{"", EditionCore, false}, {"core", EditionCore, false}, {"ee", EditionEE, true}} {
		t.Setenv(editionVar, c.value)
		if got := Edition(); got != c.want || EE() != c.ee {
			t.Fatalf("%s=%q: edition %q, EE %v; want %q, %v", editionVar, c.value, got, EE(), c.want, c.ee)
		}
	}
	for _, bad := range []string{"EE", "enterprise", " ee", "core,ee"} {
		if _, err := parseEdition(bad); err == nil || !strings.Contains(err.Error(), editionVar) {
			t.Fatalf("%s=%q was not refused: %v", editionVar, bad, err)
		}
	}
	t.Setenv(eeImageVar, "")
	if EEImage() != "mcp-registry-ee:compat" || EECLI() != "mcp-registry" {
		t.Fatalf("enterprise image %q, CLI %q", EEImage(), EECLI())
	}
	t.Setenv(eeImageVar, "ee:custom")
	if EEImage() != "ee:custom" {
		t.Fatalf("enterprise image %q does not follow %s", EEImage(), eeImageVar)
	}
}

func TestTheDeclaredEditionMustBeTheOneTheImageStartsAs(t *testing.T) {
	const (
		core      = `{"time":"t","level":"INFO","msg":"starting","version":"2.5.0","edition":"core"}`
		ee        = `{"time":"t","level":"INFO","msg":"starting","version":"2.5.0","edition":"ee"}`
		reference = `{"time":"t","level":"INFO","msg":"starting","version":"2.4.0"}`
		listening = `{"time":"t","level":"INFO","msg":"listening","edition":"ee"}`
	)
	for _, c := range []struct {
		name, declared, logs string
		refused              string // "" = accepted
	}{
		{"the core declared by default", "", core + "\n" + listening, ""},
		{"the core declared", "core", core, ""},
		{"the reference names no edition: the core", "", "not json\n" + reference, ""},
		{"the enterprise image declared", "ee", "proxy says hi\n" + ee, ""},
		{"the enterprise image run as the core", "", ee, `starts as the "ee" edition, but COMPAT_EDITION declares "core"`},
		{"the core run as the enterprise image", "ee", core, `starts as the "core" edition, but COMPAT_EDITION declares "ee"`},
		{"the reference run as the enterprise image", "ee", reference, `starts as the "core" edition`},
		{"no starting record", "", listening, `no "starting" record`},
		{"an edition that is not a string", "", `{"msg":"starting","edition":1}`, "not a string"},
		{"an invalid declaration", "ent", core, "COMPAT_EDITION"},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := judgeEdition(c.declared, c.logs)
			if c.refused == "" && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)) {
				t.Fatalf("error %v, want one containing %q", err, c.refused)
			}
		})
	}
}

func TestFixedInEnvFollowsTheEnvironment(t *testing.T) {
	t.Setenv(FixedEnv, "")
	if FixedInEnv(t, DevMigrationSets) {
		t.Fatal("COMPAT_FIXED set and empty selects migration-sets")
	}
	t.Setenv(FixedEnv, string(DevMigrationSets))
	if !FixedInEnv(t, DevMigrationSets) || FixedInEnv(t, DevEEDowngradeGuard) {
		t.Fatal("COMPAT_FIXED=migration-sets is not read as that deviation alone")
	}
}
