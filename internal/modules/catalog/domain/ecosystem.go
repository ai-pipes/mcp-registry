package domain

import "slices"

// EcosystemScope is what the call token of an agent of the agents registry names.
type EcosystemScope struct {
	// Sections are the slugs of the servers in the token's scope; none means no server.
	Sections []string
}

// EcosystemAllows reports whether an agent may use a server: an active one, open to the ecosystem,
// named by its token's scope, and without personal credentials. The last is refused when a server
// is stored too, but a replica of an older release can change the auth of an open server and leave
// the flag on.
func EcosystemAllows(slug string, open bool, status ServerStatus, auth AuthKind, scope EcosystemScope) bool {
	personal := AuthMode{Kind: auth}.CredentialSource() == SourcePersonal
	return status == StatusActive && open && !personal && slices.Contains(scope.Sections, slug)
}
