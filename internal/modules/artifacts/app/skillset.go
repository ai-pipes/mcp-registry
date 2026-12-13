package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// SetBaselineCommand puts a skill into the skill set of everyone Access allows.
type SetBaselineCommand struct {
	Principal
	Slug   string
	Access kernel.Access
	Mode   domain.BaselineMode
}

// BaselineCommand names the skill of a baseline.
type BaselineCommand struct {
	Principal
	Slug string
}

// SubscriptionCommand names exactly one of a skill or a folder.
type SubscriptionCommand struct {
	Principal
	SkillSlug, FolderSlug string
}

// HideCommand hides or shows a default baseline skill for the user.
type HideCommand struct {
	Principal
	Slug   string
	Hidden bool
}

// SkillSetEntry is one skill of a user's set.
type SkillSetEntry struct {
	Artifact   *domain.Artifact
	FolderSlug string
	Required   bool
}

func notFound(what, slug string) error {
	return kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q not found", what, slug))
}

// findSkill reads a skill by slug; an unknown one is not_found.
func findSkill(ctx context.Context, deps Deps, slug string) (*domain.Artifact, error) {
	a, err := deps.Artifacts.FindBySlug(ctx, domain.KindSkill, slug)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, notFound("skill", slug)
	}
	return a, nil
}

// visibleSkill reads a skill the principal may see (its folder is visible to them); anything else
// is not_found, so a hidden skill cannot be told from a missing one. With active set, a skill in
// an archived folder is refused with archived.
func visibleSkill(ctx context.Context, deps Deps, p Principal, slug string, active bool) (*domain.Artifact, error) {
	a, err := findSkill(ctx, deps, slug)
	if err != nil {
		return nil, err
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil {
		return nil, err
	}
	if f == nil || !f.Policy().CanSee(actorOf(p)) {
		return nil, notFound("skill", slug)
	}
	if active && f.Status() == domain.FolderArchived {
		return nil, kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
	}
	return a, nil
}

// SetBaseline makes a skill part of the skill set of everyone the access allows (admin only).
func SetBaseline(ctx context.Context, deps Deps, cmd SetBaselineCommand) error {
	if err := requireAdmin(cmd.Principal); err != nil {
		return err
	}
	a, err := findSkill(ctx, deps, cmd.Slug)
	if err != nil {
		return err
	}
	b, err := domain.ParseBaseline(domain.Baseline{ArtifactID: a.ID(), Access: cmd.Access, Mode: cmd.Mode})
	if err != nil {
		return err
	}
	return deps.SkillSets.PutBaseline(ctx, b, []kernel.AuditEntry{auditOf(cmd.Principal, "skillset.baseline_set", a.Slug(), nil)})
}

// RemoveBaseline takes a skill out of the baselines (admin only).
func RemoveBaseline(ctx context.Context, deps Deps, cmd BaselineCommand) error {
	if err := requireAdmin(cmd.Principal); err != nil {
		return err
	}
	a, err := findSkill(ctx, deps, cmd.Slug)
	if err != nil {
		return err
	}
	return deps.SkillSets.RemoveBaseline(ctx, a.ID(), []kernel.AuditEntry{auditOf(cmd.Principal, "skillset.baseline_remove", a.Slug(), nil)})
}

// resolveSubscription turns the command into a Subscription of ids. The target must be visible to
// the user (else not_found, the same as a missing one); a new subscription also needs an active
// folder, while removing one stays possible after the folder was archived.
func resolveSubscription(ctx context.Context, deps Deps, cmd SubscriptionCommand, adding bool) (domain.Subscription, error) {
	if (cmd.SkillSlug == "") == (cmd.FolderSlug == "") {
		return domain.Subscription{}, kernel.NewDomainError(domain.CodeInvalidSlug, "exactly one of a skill or a folder is required")
	}
	if cmd.SkillSlug != "" {
		a, err := visibleSkill(ctx, deps, cmd.Principal, cmd.SkillSlug, adding)
		if err != nil {
			return domain.Subscription{}, err
		}
		return domain.Subscription{ArtifactID: a.ID()}, nil
	}
	f, err := deps.Folders.FindBySlug(ctx, cmd.FolderSlug)
	if err != nil {
		return domain.Subscription{}, err
	}
	if f == nil || !f.Policy().CanSee(actorOf(cmd.Principal)) {
		return domain.Subscription{}, notFound("folder", cmd.FolderSlug)
	}
	if adding && f.Status() == domain.FolderArchived {
		return domain.Subscription{}, kernel.NewDomainError(domain.CodeArchived, fmt.Sprintf("folder %q is archived", f.Slug()))
	}
	return domain.Subscription{FolderID: f.ID()}, nil
}

// Subscribe adds a skill or a folder to the user's own skill set.
func Subscribe(ctx context.Context, deps Deps, cmd SubscriptionCommand) error {
	s, err := resolveSubscription(ctx, deps, cmd, true)
	if err != nil {
		return err
	}
	return deps.SkillSets.Subscribe(ctx, cmd.UserID, s)
}

// Unsubscribe removes a skill or a folder from the user's own skill set.
func Unsubscribe(ctx context.Context, deps Deps, cmd SubscriptionCommand) error {
	s, err := resolveSubscription(ctx, deps, cmd, false)
	if err != nil {
		return err
	}
	return deps.SkillSets.Unsubscribe(ctx, cmd.UserID, s)
}

// SetHidden hides or shows a skill for the user; it matters for default baselines only.
func SetHidden(ctx context.Context, deps Deps, cmd HideCommand) error {
	a, err := visibleSkill(ctx, deps, cmd.Principal, cmd.Slug, false)
	if err != nil {
		return err
	}
	return deps.SkillSets.SetHidden(ctx, cmd.UserID, a.ID(), cmd.Hidden)
}

// SkillSetFor is the user's skill set: active skills with a published version, from folders the
// user sees, chosen by baselines, subscriptions and hidden defaults.
func SkillSetFor(ctx context.Context, deps Deps, p Principal) ([]SkillSetEntry, error) {
	actor := actorOf(p)
	skills, err := deps.Artifacts.ListByKind(ctx, domain.KindSkill)
	if err != nil {
		return nil, err
	}
	folders, err := deps.Folders.List(ctx)
	if err != nil {
		return nil, err
	}
	folderByID := make(map[string]*domain.Folder, len(folders))
	for _, f := range folders {
		folderByID[f.ID()] = f
	}
	var candidates []domain.Candidate
	byID := map[string]*domain.Artifact{}
	for _, a := range skills {
		if a.Status() != domain.StatusActive || a.Current() == nil {
			continue
		}
		f := folderByID[a.FolderID()]
		visible := f != nil && f.Status() == domain.FolderActive && f.Policy().CanSee(actor)
		candidates = append(candidates, domain.Candidate{ArtifactID: a.ID(), FolderID: a.FolderID(), Visible: visible})
		byID[a.ID()] = a
	}
	baselines, err := deps.SkillSets.Baselines(ctx)
	if err != nil {
		return nil, err
	}
	subs, err := deps.SkillSets.Subscriptions(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	hidden, err := deps.SkillSets.Hidden(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	items := domain.ResolveSkillSet(actor, candidates, baselines, subs, hidden)
	out := make([]SkillSetEntry, 0, len(items))
	for _, it := range items {
		a := byID[it.ArtifactID]
		out = append(out, SkillSetEntry{Artifact: a, FolderSlug: folderByID[a.FolderID()].Slug(), Required: it.Required})
	}
	return out, nil
}
