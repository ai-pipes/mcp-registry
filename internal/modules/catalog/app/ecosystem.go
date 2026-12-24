package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// EcosystemSection is a server as the agents registry sees it: Name is the slug, Title the
// server's name.
type EcosystemSection struct{ Name, Title string }

// PublishEcosystemSections replaces what the agents registry knows with the servers open to the
// ecosystem, disabled ones included, by slug. A server with personal credentials is left out even
// when its flag is set: the domain refuses the pair, but a replica of an older release, which does
// not know the flag, can switch an open server to them. Without a publisher it does nothing.
func PublishEcosystemSections(ctx context.Context, deps Deps) error {
	if deps.Ecosystem == nil {
		return nil
	}
	listing, err := deps.Servers.List(ctx)
	if err != nil {
		return err
	}
	sections := []EcosystemSection{}
	for _, l := range listing {
		if s := l.Server; s.OpenToEcosystem() && s.Auth().CredentialSource() != domain.SourcePersonal {
			sections = append(sections, EcosystemSection{Name: s.Slug(), Title: s.Name()})
		}
	}
	return deps.Ecosystem.PublishSections(ctx, sections)
}
