package domain

import "slices"

// EcosystemScope is what the call token of an agent of the agents registry says about its reach.
type EcosystemScope struct {
	// Sections are the slugs of the servers in the token's scope; none means no server.
	Sections []string
	// OnBehalf marks an agent that acts for a person: the actor's groups and id are the person's,
	// and the server's access applies to them too.
	OnBehalf bool
}

// EcosystemAllows reports whether an agent may use a server: an active one, open to the ecosystem,
// named by its token's scope, and without personal credentials. The last is refused when a server
// is stored too, but a replica of an older release can change the auth of an open server and leave
// the flag on.
func EcosystemAllows(slug string, open bool, status ServerStatus, auth AuthKind, scope EcosystemScope) bool {
	personal := AuthMode{Kind: auth}.CredentialSource() == SourcePersonal
	return status == StatusActive && open && !personal && slices.Contains(scope.Sections, slug)
}
