package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// GetArtifact reads an artifact the principal may see; hidden and missing are both not_found.
func GetArtifact(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string) (ArtifactView, error) {
	a, f, err := visibleArtifact(ctx, deps, p, kind, slug, false)
	if err != nil {
		return ArtifactView{}, err
	}
	v := toArtifactView(a, f, p)
	if err := withAuthorNames(ctx, deps, v.Current, v.Pending); err != nil {
		return ArtifactView{}, err
	}
	return v, nil
}

// ListArtifacts lists the artifacts of a kind the principal may see, in one folder or (folderSlug
// "") in all, archived ones included (their Status says so), ordered by slug. One never published
// is listed only for those knowsArtifact admits.
func ListArtifacts(ctx context.Context, deps Deps, p Principal, kind domain.Kind, folderSlug string) ([]ArtifactView, error) {
	if _, err := domain.SpecFor(kind); err != nil {
		return nil, err
	}
	folders, err := visibleFolders(ctx, deps, p)
	if err != nil {
		return nil, err
	}
	var found []*domain.Artifact
	if folderSlug != "" {
		f := findFolder(folders, folderSlug)
		if f == nil {
			return nil, notFound("folder", folderSlug)
		}
		in, err := deps.Artifacts.ListInFolder(ctx, f.ID())
		if err != nil {
			return nil, err
		}
		found = in
	} else if found, err = deps.Artifacts.ListByKind(ctx, kind); err != nil {
		return nil, err
	}
	// knowsArtifact over the whole listing: the never-published artifacts the cheap checks do not
	// settle are asked about in one repository call.
	var shown []*domain.Artifact
	var ids []string
	unsettled := map[string]bool{}
	for _, a := range found {
		f := folders[a.FolderID()]
		if f == nil || a.Kind() != kind {
			continue
		}
		shown = append(shown, a)
		if !knownWithoutLookup(a, f, p) {
			unsettled[a.ID()] = true
			ids = append(ids, a.ID())
		}
	}
	authored, err := authoredAmong(ctx, deps, ids, p)
	if err != nil {
		return nil, err
	}
	out := make([]ArtifactView, 0, len(shown))
	for _, a := range shown {
		if unsettled[a.ID()] && !authored[a.ID()] {
			continue
		}
		out = append(out, toArtifactView(a, folders[a.FolderID()], p))
	}
	slices.SortFunc(out, func(x, y ArtifactView) int { return strings.Compare(x.Slug, y.Slug) })
	return out, nil
}

// visibleFolders is the folders the principal may see, by id.
func visibleFolders(ctx context.Context, deps Deps, p Principal) (map[string]*domain.Folder, error) {
	all, err := deps.Folders.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*domain.Folder, len(all))
	for _, f := range all {
		if f.Policy().CanSee(actorOf(p)) {
			out[f.ID()] = f
		}
	}
	return out, nil
}

func findFolder(folders map[string]*domain.Folder, slug string) *domain.Folder {
	for _, f := range folders {
		if f.Slug() == slug {
			return f
		}
	}
	return nil
}

// History lists the published versions of an artifact, newest first.
func History(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string) ([]VersionView, error) {
	a, _, err := visibleArtifact(ctx, deps, p, kind, slug, false)
	if err != nil {
		return nil, err
	}
	all, err := deps.Artifacts.History(ctx, a.ID())
	if err != nil {
		return nil, err
	}
	out := make([]VersionView, 0, len(all))
	for _, v := range all {
		if v.State == domain.StatePublished {
			out = append(out, toVersionView(v))
		}
	}
	slices.SortFunc(out, func(x, y VersionView) int { return y.Number - x.Number })
	views := make([]*VersionView, len(out))
	for i := range out {
		views[i] = &out[i]
	}
	if err := withAuthorNames(ctx, deps, views...); err != nil {
		return nil, err
	}
	return out, nil
}

// GetVersion reads a published version of an artifact the principal may see; a pending, rejected
// or missing number is not_found, and so is a hidden artifact.
func GetVersion(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string, number int) (VersionView, error) {
	a, _, err := visibleArtifact(ctx, deps, p, kind, slug, false)
	if err != nil {
		return VersionView{}, err
	}
	var v *domain.Version
	if number > 0 {
		if v, err = deps.Artifacts.FindVersion(ctx, a.ID(), number); err != nil {
			return VersionView{}, err
		}
	}
	if v == nil || v.State != domain.StatePublished {
		return VersionView{}, notFound(fmt.Sprintf("%s %q version", kind, slug), fmt.Sprint(number))
	}
	out := toVersionView(*v)
	if err := withAuthorNames(ctx, deps, &out); err != nil {
		return VersionView{}, err
	}
	return out, nil
}

// GetFile reads a file of a published version (version 0 = the current one).
func GetFile(ctx context.Context, deps Deps, p Principal, kind domain.Kind, slug string, version int, path string) ([]byte, domain.ManifestEntry, error) {
	a, _, err := visibleArtifact(ctx, deps, p, kind, slug, false)
	if err != nil {
		return nil, domain.ManifestEntry{}, err
	}
	var v *domain.Version
	if version == 0 {
		v = a.Current()
	} else if v, err = deps.Artifacts.FindVersion(ctx, a.ID(), version); err != nil {
		return nil, domain.ManifestEntry{}, err
	}
	if v == nil && version == 0 {
		return nil, domain.ManifestEntry{}, kernel.NewDomainError(domain.CodeNotFound,
			fmt.Sprintf("%s %q has no published version", kind, slug))
	}
	if v == nil || v.State != domain.StatePublished {
		return nil, domain.ManifestEntry{}, notFound(fmt.Sprintf("%s %q version", kind, slug), fmt.Sprint(version))
	}
	clean, err := domain.ParsePath(path)
	if err != nil {
		return nil, domain.ManifestEntry{}, err
	}
	entry, ok := v.Manifest.Get(clean)
	if !ok {
		return nil, domain.ManifestEntry{}, notFound("file", clean)
	}
	b, err := deps.Blobs.Get(ctx, entry.SHA256)
	if err != nil {
		return nil, domain.ManifestEntry{}, err
	}
	return b, entry, nil
}

// PendingReviews lists the pending versions the principal may review: those of active artifacts
// in folders where they CanReview, except (for a non-admin) the ones they wrote themselves, which
// they cannot approve; ordered by slug.
func PendingReviews(ctx context.Context, deps Deps, p Principal) ([]ReviewItem, error) {
	folders, err := visibleFolders(ctx, deps, p)
	if err != nil {
		return nil, err
	}
	pending, err := deps.Artifacts.ListPending(ctx)
	if err != nil {
		return nil, err
	}
	var out []ReviewItem
	for _, a := range pending {
		f := folders[a.FolderID()]
		if f == nil || a.Status() != domain.StatusActive || !f.Policy().CanReview(actorOf(p)) {
			continue
		}
		view := toArtifactView(a, f, p)
		if view.Pending == nil || (view.Pending.AuthorID == p.UserID && !actorOf(p).Admin) {
			continue
		}
		out = append(out, ReviewItem{Artifact: view, Pending: *view.Pending})
	}
	slices.SortFunc(out, func(x, y ReviewItem) int {
		return strings.Compare(string(x.Artifact.Kind)+"/"+x.Artifact.Slug, string(y.Artifact.Kind)+"/"+y.Artifact.Slug)
	})
	var views []*VersionView
	for i := range out {
		views = append(views, out[i].Artifact.Current, out[i].Artifact.Pending, &out[i].Pending)
	}
	if err := withAuthorNames(ctx, deps, views...); err != nil {
		return nil, err
	}
	return out, nil
}

// CanSee reports whether the principal may see the artifact (its folder is visible to them and
// knowsArtifact admits them), for
// the search candidates and the MCP tools.
func CanSee(ctx context.Context, deps Deps, p Principal, a *domain.Artifact) (bool, error) {
	if a == nil {
		return false, nil
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil || f == nil {
		return false, err
	}
	if !f.Policy().CanSee(actorOf(p)) {
		return false, nil
	}
	return knowsArtifact(ctx, deps, a, f, p)
}
