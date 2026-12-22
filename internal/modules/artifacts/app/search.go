package app

import (
	"context"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// searchCandidates is how many hits the index is asked for (search/domain.Candidates): the hits
// the live re-check drops must not leave the result short of the limit.
const searchCandidates = 50

// SearchQuery searches the artifacts of a kind the principal may see. FolderSlugs nil searches
// every visible active folder; otherwise only the named ones (each must be visible and active).
type SearchQuery struct {
	Principal
	Kind        domain.Kind
	Query       string
	Limit       int
	FolderSlugs []string
}

// ArtifactHit is one search result: the artifact as the principal sees it and its score.
type ArtifactHit struct {
	Artifact ArtifactView
	Score    float64
}

// SearchResult is the hits, best first (never nil). UnknownFolder is the first requested folder
// slug that is unknown or hidden (the two cannot be told apart); ArchivedFolder, when no requested
// folder is unknown, the first one that the principal sees but is archived (only active folders
// are searched). The hits are empty when either is set.
type SearchResult struct {
	Hits           []ArtifactHit
	UnknownFolder  string
	ArchivedFolder string
}

// SearchArtifacts searches the published active artifacts of the kind in the folders the principal
// may see. The index is updated asynchronously, so every hit is re-checked on the live artifact:
// it is kept only when its kind matches, it is active, it has a current version and its CURRENT
// folder is one of those searched. The limit is applied after that check, so a hidden artifact
// is never shown nor counted. The folder ids given to the index are only those read from the
// folder repository.
func SearchArtifacts(ctx context.Context, deps Deps, q SearchQuery) (SearchResult, error) {
	empty := SearchResult{Hits: []ArtifactHit{}}
	all, err := deps.Folders.List(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	actor := actorOf(q.Principal)
	var visible, open []*domain.Folder
	for _, f := range all {
		if f.Policy().CanSee(actor) {
			visible = append(visible, f)
			if f.Status() == domain.FolderActive {
				open = append(open, f)
			}
		}
	}
	searched := open
	if q.FolderSlugs != nil {
		searched = nil
		archived := ""
		for _, slug := range q.FolderSlugs {
			i := slices.IndexFunc(visible, func(f *domain.Folder) bool { return f.Slug() == slug })
			switch {
			case i < 0:
				return SearchResult{Hits: []ArtifactHit{}, UnknownFolder: slug}, nil
			case visible[i].Status() != domain.FolderActive:
				if archived == "" {
					archived = slug
				}
			case !slices.Contains(searched, visible[i]):
				searched = append(searched, visible[i])
			}
		}
		if archived != "" {
			return SearchResult{Hits: []ArtifactHit{}, ArchivedFolder: archived}, nil
		}
	}
	query := kernel.JSTrim(q.Query)
	if query == "" || q.Limit <= 0 || len(searched) == 0 {
		return empty, nil
	}
	byID := make(map[string]*domain.Folder, len(searched))
	ids := make([]string, 0, len(searched))
	for _, f := range searched {
		byID[f.ID()] = f
		ids = append(ids, f.ID())
	}
	found, err := deps.Search.Search(ctx, query, searchCandidates, []string{string(q.Kind)}, ids)
	if err != nil {
		return SearchResult{}, err
	}
	out := empty
	for _, hit := range found {
		a, err := deps.Artifacts.FindByID(ctx, hit.ID)
		if err != nil {
			return SearchResult{}, err
		}
		if a == nil || a.Kind() != q.Kind || a.Status() != domain.StatusActive || a.Current() == nil {
			continue
		}
		f := byID[a.FolderID()]
		if f == nil {
			continue
		}
		out.Hits = append(out.Hits, ArtifactHit{Artifact: toArtifactView(a, f, q.Principal), Score: hit.Score})
		if len(out.Hits) == q.Limit {
			break
		}
	}
	return out, nil
}

// offered reports whether an artifact is given to the agents of those who see its folder: active,
// with a published version, in an active folder.
func offered(a *domain.Artifact, f *domain.Folder) bool {
	return a.Status() == domain.StatusActive && a.Current() != nil && f.Status() == domain.FolderActive
}

// ServedSkill is the skill an agent may be served: an active skill with a current version in an
// active folder the principal may see, without its pending version. It is nil (and no error) when
// the slug is not a valid one or the skill is unknown, hidden, archived or unpublished, so callers
// cannot tell those cases apart.
func ServedSkill(ctx context.Context, deps Deps, p Principal, slug string) (*ArtifactView, error) {
	if _, err := domain.ParseSlug(slug); err != nil {
		return nil, nil // an invalid slug names no skill
	}
	a, err := deps.Artifacts.FindBySlug(ctx, domain.KindSkill, slug)
	if err != nil || a == nil {
		return nil, err
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil || f == nil || !offered(a, f) || !f.Policy().CanSee(actorOf(p)) {
		return nil, err
	}
	v := toArtifactView(a, f, p)
	v.Pending = nil
	return &v, nil
}
