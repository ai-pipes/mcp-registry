package domain

import (
	"regexp"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EcosystemGroupPrefix starts the name of a group of the agents registry: such a group comes only
// from a call token. The prefix is reserved like LocalGroupPrefix, so such a name from anywhere else
// (the provider's claim, the directory, a service account's stored groups) gives no access.
const EcosystemGroupPrefix = "ar:"

// CallTokenGroupsMax is the most groups taken from one call token.
const CallTokenGroupsMax = 100

var sectionSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// IsEcosystemGroup reports whether name uses the reserved prefix, as IsLocalGroup judges its own.
func IsEcosystemGroup(name string) bool {
	return strings.HasPrefix(strings.ToLower(kernel.JSTrim(name)), EcosystemGroupPrefix)
}

// IsReservedGroup reports whether name uses a prefix nothing from outside may claim.
func IsReservedGroup(name string) bool { return IsLocalGroup(name) || IsEcosystemGroup(name) }

// CallTokenSections returns the sections a call token's scope names for the resource resourceName:
// the slugs of the space-separated "<resourceName>:<slug>" entries, sorted, each once; other
// entries are ignored. Never nil.
func CallTokenSections(scope, resourceName string) []string {
	out := []string{}
	for entry := range strings.SplitSeq(scope, " ") {
		if slug, ok := strings.CutPrefix(entry, resourceName+":"); ok && sectionSlug.MatchString(slug) {
			out = append(out, slug)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// CallTokenEcosystemGroups returns the groups of a call token's groups claim as "ar:<name>":
// trimmed, sorted, each once, at most CallTokenGroupsMax. An empty name, one with a NUL (Postgres
// text cannot hold it) and one too long for a stored group are dropped. Never nil.
func CallTokenEcosystemGroups(groups []string) []string {
	out := []string{}
	for _, g := range groups {
		g = kernel.JSTrim(g)
		if g == "" || strings.ContainsRune(g, 0) || len(EcosystemGroupPrefix)+len(g) > ServiceGroupMaxChars {
			continue
		}
		out = append(out, EcosystemGroupPrefix+g)
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), CallTokenGroupsMax)]
}
