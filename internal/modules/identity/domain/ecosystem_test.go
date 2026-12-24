package domain_test

import (
	"fmt"
	"slices"
	"strings"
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

func TestCallTokenSections(t *testing.T) {
	got := domain.CallTokenSections("mcp:jira  mcp:git other:git mcp: mcp:git call mcp:Git", "mcp")
	if want := []string{"git", "jira"}; !slices.Equal(got, want) {
		t.Fatalf("CallTokenSections = %v, want %v", got, want)
	}
	if got := domain.CallTokenSections("", "mcp"); got == nil || len(got) != 0 {
		t.Fatalf("empty scope: %#v", got)
	}
}

func TestCallTokenSectionsShape(t *testing.T) {
	longest := "a" + strings.Repeat("-", 62)
	got := domain.CallTokenSections("mcp:0._- mcp:"+longest+" mcp:"+longest+"b mcp:-a mcp:.a mcp:_a mcp:a:b mcp:a/b mcp:é mcpx:c", "mcp")
	if want := []string{"0._-", longest}; !slices.Equal(got, want) {
		t.Fatalf("CallTokenSections = %v, want %v", got, want)
	}
}

func TestCallTokenEcosystemGroups(t *testing.T) {
	got := domain.CallTokenEcosystemGroups([]string{"ops", "", "dev", "ops", "a\x00b", strings.Repeat("x", 198)})
	if want := []string{"ar:dev", "ar:ops"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	many := make([]string, 150)
	for i := range many {
		many[i] = fmt.Sprintf("g%03d", i)
	}
	if got := domain.CallTokenEcosystemGroups(many); len(got) != domain.CallTokenGroupsMax || got[0] != "ar:g000" {
		t.Fatalf("cap: %d %v", len(got), got[:1])
	}
}

func TestCallTokenEcosystemGroupsTrimsAndBounds(t *testing.T) {
	longest := strings.Repeat("x", 197)
	got := domain.CallTokenEcosystemGroups([]string{" ops ", "ops", "  ", longest})
	if want := []string{"ar:ops", "ar:" + longest}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := domain.CallTokenEcosystemGroups(nil); got == nil || len(got) != 0 {
		t.Fatalf("no groups: %#v", got)
	}
}
