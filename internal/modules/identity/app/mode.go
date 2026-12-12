package app

import (
	"sync/atomic"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// DirectoryMode is whether the identity provider owns the people it linked through SCIM
// (domain.IDPOwns): off by default; the scim extension switches it on while the composition builds
// the modules, before anything serves, and nothing switches it off. Held in an atomic.Bool, so a
// read from any goroutine is safe whenever the switch happens. The nil mode is off.
type DirectoryMode struct{ on atomic.Bool }

// Enable switches the mode on.
func (m *DirectoryMode) Enable() { m.on.Store(true) }

// On is whether the mode is on (false for a nil mode).
func (m *DirectoryMode) On() bool { return m != nil && m.on.Load() }

// idpOwns is domain.IDPOwns under the mode of deps.
func (d Deps) idpOwns(u *domain.User) bool { return domain.IDPOwns(u, d.DirectoryMode.On()) }

// ownsGroups is domain.DirectoryOwnsGroups under the mode of deps: the directory owns u's groups,
// role and access suspension (not before its first group push names an adopted person).
func (d Deps) ownsGroups(u *domain.User) bool {
	return domain.DirectoryOwnsGroups(u, d.DirectoryMode.On())
}

// principalOf is domain.PrincipalUnder under the mode of deps: a person the provider owns gets no
// access from local groups.
func (d Deps) principalOf(u domain.User, via domain.Via, tokenID string) domain.Principal {
	return domain.PrincipalUnder(u, d.DirectoryMode.On(), via, tokenID)
}
