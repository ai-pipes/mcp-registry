package domain_test

import (
	"slices"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

func TestIsEcosystemGroup(t *testing.T) {
	for name, want := range map[string]bool{"ar:ops": true, " AR:ops": true, "ar:": true, "arops": false, "local:ops": false, "ops": false} {
		if got := domain.IsEcosystemGroup(name); got != want {
			t.Errorf("IsEcosystemGroup(%q) = %v, want %v", name, got, want)
		}
	}
	if domain.EcosystemGroupPrefix != "ar:" {
		t.Fatalf("prefix %q", domain.EcosystemGroupPrefix)
	}
}

func TestIsReservedGroupCoversEcosystemAndLocal(t *testing.T) {
	for name, want := range map[string]bool{"ar:ops": true, "local:ops": true, " LOCAL:x": true, "ops": false} {
		if got := domain.IsReservedGroup(name); got != want {
			t.Errorf("IsReservedGroup(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestEcosystemNamesNeverComeFromOutside(t *testing.T) {
	// OIDC claim and a service account's stored groups (written before the rule)
	if got := domain.EffectiveGroups([]string{"ops", "ar:ops", "AR:x"}, nil); !slices.Equal(got, []string{"ops"}) {
		t.Fatalf("EffectiveGroups = %v", got)
	}
	if got := domain.ClaimGroups(domain.OIDCClaims{Groups: []string{"ar:ops", "dev"}}).Groups; !slices.Equal(got, []string{"dev"}) {
		t.Fatalf("ClaimGroups = %v", got)
	}
	if got, _ := domain.ServiceGroups([]string{"ar:ops", "ci"}); !slices.Equal(got, []string{"ci"}) {
		t.Fatalf("ServiceGroups = %v", got)
	}
}

// A stored ar: group of the directory must not fail the change it travels with.
func TestDirectoryDropsEcosystemGroups(t *testing.T) {
	got, err := domain.DirectoryGroupNames([]string{"ar:ops", "dev", " AR:x", "ci"})
	if err != nil || !slices.Equal(got, []string{"dev", "ci"}) {
		t.Fatalf("%v %v", got, err)
	}
}
