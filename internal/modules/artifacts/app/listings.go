package app

import (
	"context"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// FolderCounts counts the artifacts of one kind in a folder: Active the active ones with a
// current (published) version, Archived the archived ones.
type FolderCounts struct{ Active, Archived int }

// FolderListing is a folder as a listing shows it to the principal: its view, the artifacts in it
// per kind (a key for every kind) and what the principal may do there.
type FolderListing struct {
	FolderView
	Counts                map[domain.Kind]FolderCounts
	CanPublish, CanReview bool
}

// The folder statuses ListFolders filters by.
const (
	folderFilterActive   = "active"
	folderFilterArchived = "archived"
	folderFilterAll      = "all"
)

// emptyCounts has a zero count for every kind.
func emptyCounts() map[domain.Kind]FolderCounts {
	out := make(map[domain.Kind]FolderCounts, len(domain.Kinds()))
	for _, k := range domain.Kinds() {
		out[k] = FolderCounts{}
	}
	return out
}

// countInto adds an artifact to its kind's count by its status. Only an artifact with a published
// version counts, active or archived: one that was never published (pending or rejected only,
// and possibly archived since, directly or by its folder's archive) is not counted. The counts are
// the same for every viewer of the folder, so its author, its reviewers and admins may list such
// an artifact (knowsArtifact) that the counts leave out; that is intended.
func countInto(counts map[domain.Kind]FolderCounts, a *domain.Artifact) {
	if a.Current() == nil {
		return
	}
	c := counts[a.Kind()]
	if a.Status() == domain.StatusArchived {
		c.Archived++
	} else {
		c.Active++
	}
	counts[a.Kind()] = c
}

func toListing(f *domain.Folder, counts map[domain.Kind]FolderCounts, p Principal) FolderListing {
	actor := actorOf(p)
	return FolderListing{
		FolderView: toFolderView(f), Counts: counts,
		CanPublish: f.Policy().CanPublish(actor), CanReview: f.Policy().CanReview(actor),
	}
}

// listingOf is one folder's listing, counting the artifacts in it.
func listingOf(ctx context.Context, deps Deps, p Principal, f *domain.Folder) (FolderListing, error) {
	inFolder, err := deps.Artifacts.ListInFolder(ctx, f.ID())
	if err != nil {
		return FolderListing{}, err
	}
	counts := emptyCounts()
	for _, a := range inFolder {
		countInto(counts, a)
	}
	return toListing(f, counts, p), nil
}

// ListFolders lists the folders the principal may see with the status (active, archived or all;
// anything else is invalid_input), ordered by slug. The artifacts are counted by the repository in
// one read (CountPublished), not loaded.
func ListFolders(ctx context.Context, deps Deps, p Principal, status string) ([]FolderListing, error) {
	if status != folderFilterActive && status != folderFilterArchived && status != folderFilterAll {
		return nil, kernel.NewDomainError(domain.CodeInvalidInput, `status must be "active", "archived" or "all"`)
	}
	folders, err := visibleFolders(ctx, deps, p)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]map[domain.Kind]FolderCounts, len(folders))
	for id, f := range folders {
		if status == folderFilterAll || string(f.Status()) == status {
			counts[id] = emptyCounts()
		}
	}
	stored, err := deps.Artifacts.CountPublished(ctx)
	if err != nil {
		return nil, err
	}
	for id, byKind := range stored {
		if c := counts[id]; c != nil {
			for kind, n := range byKind {
				if _, known := c[kind]; known {
					c[kind] = n
				}
			}
		}
	}
	out := make([]FolderListing, 0, len(counts))
	for id, c := range counts {
		out = append(out, toListing(folders[id], c, p))
	}
	slices.SortFunc(out, func(x, y FolderListing) int { return strings.Compare(x.Slug, y.Slug) })
	return out, nil
}

// BaselineView is a baseline as the interfaces show it: the skill and its folder, who it is for
// and whether it is required.
type BaselineView struct {
	Slug, FolderSlug, FolderName string
	Access                       kernel.Access
	Mode                         domain.BaselineMode
}

// ListBaselines lists every baseline (admin only), ordered by slug. A baseline whose skill (or
// its folder) is gone is skipped.
func ListBaselines(ctx context.Context, deps Deps, p Principal) ([]BaselineView, error) {
	if err := requireAdmin(p); err != nil {
		return nil, err
	}
	baselines, err := deps.SkillSets.Baselines(ctx)
	if err != nil {
		return nil, err
	}
	folders, err := foldersByID(ctx, deps)
	if err != nil {
		return nil, err
	}
	out := make([]BaselineView, 0, len(baselines))
	for _, b := range baselines {
		a, err := deps.Artifacts.FindByID(ctx, b.ArtifactID)
		if err != nil {
			return nil, err
		}
		if a == nil {
			continue
		}
		f := folders[a.FolderID()]
		if f == nil {
			continue
		}
		out = append(out, BaselineView{Slug: a.Slug(), FolderSlug: f.Slug(), FolderName: f.Name(), Access: b.Access, Mode: b.Mode})
	}
	slices.SortFunc(out, func(x, y BaselineView) int { return strings.Compare(x.Slug, y.Slug) })
	return out, nil
}

// foldersByID is every folder, by id.
func foldersByID(ctx context.Context, deps Deps) (map[string]*domain.Folder, error) {
	all, err := deps.Folders.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*domain.Folder, len(all))
	for _, f := range all {
		out[f.ID()] = f
	}
	return out, nil
}

// Choices is what the user chose for their own skill set: the skills and folders they subscribed
// to and the default skills they hid, as slugs, sorted, never nil.
type Choices struct {
	Skills, Folders, Hidden []string
}

// MyChoices is the user's subscriptions and hidden skills, without the targets they cannot see
// now (a folder narrowed away from them, a skill in such a folder, a skill that is gone, a
// never-published skill they may no longer know: knowsArtifact), so that every entry is one
// Unsubscribe or SetHidden accepts.
func MyChoices(ctx context.Context, deps Deps, p Principal) (Choices, error) {
	folders, err := visibleFolders(ctx, deps, p)
	if err != nil {
		return Choices{}, err
	}
	subs, err := deps.SkillSets.Subscriptions(ctx, p.UserID)
	if err != nil {
		return Choices{}, err
	}
	hidden, err := deps.SkillSets.Hidden(ctx, p.UserID)
	if err != nil {
		return Choices{}, err
	}
	chosen := make(map[string]bool, len(subs)+len(hidden))
	var chosenIDs []string
	choose := func(id string) {
		if !chosen[id] {
			chosen[id] = true
			chosenIDs = append(chosenIDs, id)
		}
	}
	for _, s := range subs {
		if s.ArtifactID != "" {
			choose(s.ArtifactID)
		}
	}
	for id := range hidden {
		choose(id)
	}
	// Only the chosen skills are read, not the catalog.
	var skills []*domain.Artifact
	if len(chosenIDs) > 0 {
		if skills, err = deps.Artifacts.ListByIDs(ctx, chosenIDs); err != nil {
			return Choices{}, err
		}
	}
	visibleSkills := make(map[string]string, len(skills))
	var unsettled []string
	for _, a := range skills {
		f := folders[a.FolderID()]
		if a.Kind() != domain.KindSkill || f == nil || !chosen[a.ID()] {
			continue
		}
		visibleSkills[a.ID()] = a.Slug()
		if !knownWithoutLookup(a, f, p) {
			unsettled = append(unsettled, a.ID())
		}
	}
	authored, err := authoredAmong(ctx, deps, unsettled, p)
	if err != nil {
		return Choices{}, err
	}
	for _, id := range unsettled {
		if !authored[id] {
			delete(visibleSkills, id)
		}
	}
	out := Choices{Skills: []string{}, Folders: []string{}, Hidden: []string{}}
	for _, s := range subs {
		if slug, ok := visibleSkills[s.ArtifactID]; ok && s.ArtifactID != "" {
			out.Skills = append(out.Skills, slug)
		} else if f := folders[s.FolderID]; f != nil && s.FolderID != "" {
			out.Folders = append(out.Folders, f.Slug())
		}
	}
	for id, isHidden := range hidden {
		if slug, ok := visibleSkills[id]; ok && isHidden {
			out.Hidden = append(out.Hidden, slug)
		}
	}
	for _, list := range [][]string{out.Skills, out.Folders, out.Hidden} {
		slices.Sort(list)
	}
	out.Skills, out.Folders, out.Hidden = slices.Compact(out.Skills), slices.Compact(out.Folders), slices.Compact(out.Hidden)
	return out, nil
}
