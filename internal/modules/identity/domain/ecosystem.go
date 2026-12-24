package domain

import (
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// EcosystemGroupPrefix starts the name of a group of the agents registry: such a group comes only
// from a call token. The prefix is reserved like LocalGroupPrefix, so such a name from anywhere else
// (the provider's claim, the directory, a service account's stored groups) gives no access.
const EcosystemGroupPrefix = "ar:"

// IsEcosystemGroup reports whether name uses the reserved prefix, as IsLocalGroup judges its own.
func IsEcosystemGroup(name string) bool {
	return strings.HasPrefix(strings.ToLower(kernel.JSTrim(name)), EcosystemGroupPrefix)
}

// IsReservedGroup reports whether name uses a prefix nothing from outside may claim.
func IsReservedGroup(name string) bool { return IsLocalGroup(name) || IsEcosystemGroup(name) }
