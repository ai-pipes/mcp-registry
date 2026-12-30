package app

import "context"

// Section is one section of this gateway's resource in the agents registry: Name is what a call
// token's scope names (a server's slug), Title is for the registry's administrators.
type Section struct{ Name, Title string }

// PublishSections replaces the resource's sections in the agents registry with exactly these; it
// does nothing while publishing is off: no publisher, or no resource key in the trust snapshot.
func PublishSections(ctx context.Context, d Deps, sections []Section) error {
	if d.Sections == nil {
		return nil
	}
	snap, err := currentTrust(ctx, d)
	if err != nil || snap.Resource == nil {
		return err
	}
	return d.Sections.PublishSections(ctx, *snap.Resource, sections)
}

// currentTrust is the trust snapshot; the zero one, nothing configured, without Deps.Trust.
func currentTrust(ctx context.Context, d Deps) (EcosystemSnapshot, error) {
	if d.Trust == nil {
		return EcosystemSnapshot{}, nil
	}
	return d.Trust.Current(ctx)
}
