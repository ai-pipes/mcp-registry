package app

import "context"

// Section is one section of this gateway's resource in the agents registry: Name is what a call
// token's scope names (a server's slug), Title is for the registry's administrators.
type Section struct{ Name, Title string }

// PublishSections replaces the resource's sections in the agents registry with exactly these; it
// does nothing while publishing is off (Deps.Sections nil).
func PublishSections(ctx context.Context, d Deps, sections []Section) error {
	if d.Sections == nil {
		return nil
	}
	return d.Sections.PublishSections(ctx, sections)
}
