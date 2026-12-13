package app

import (
	"context"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// IndexSource is what search indexes of a published artifact: its current version's name,
// description and entry-file body.
type IndexSource struct {
	ID                                      string
	Kind                                    domain.Kind
	Slug, FolderID, Name, Description, Body string
}

// IndexSourceOf reads the current published version of an artifact for indexing. It returns nil
// when the artifact is unknown, archived, has no current version, or its folder is missing or
// archived. A pending or rejected version is never read.
func IndexSourceOf(ctx context.Context, deps Deps, id string) (*IndexSource, error) {
	a, err := deps.Artifacts.FindByID(ctx, id)
	if err != nil || a == nil || a.Status() != domain.StatusActive {
		return nil, err
	}
	cur := a.Current()
	if cur == nil {
		return nil, nil
	}
	f, err := deps.Folders.FindByID(ctx, a.FolderID())
	if err != nil || f == nil || f.Status() != domain.FolderActive {
		return nil, err
	}
	spec, err := domain.SpecFor(a.Kind())
	if err != nil {
		return nil, err
	}
	body, err := entryBody(ctx, deps, cur, spec)
	if err != nil {
		return nil, err
	}
	return &IndexSource{
		ID: a.ID(), Kind: a.Kind(), Slug: a.Slug(), FolderID: a.FolderID(),
		Name: cur.Parsed.Name, Description: cur.Parsed.Description, Body: body,
	}, nil
}

// entryBody is the text of the version's entry file after its frontmatter, trimmed.
func entryBody(ctx context.Context, deps Deps, v *domain.Version, spec domain.KindSpec) (string, error) {
	entry, ok := v.Manifest.Get(spec.EntryFile)
	if !ok {
		return "", nil
	}
	raw, err := deps.Blobs.Get(ctx, entry.SHA256)
	if err != nil {
		return "", err
	}
	_, body, err := domain.SplitFrontmatter(string(raw), spec.EntryFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(body), nil
}

// IndexIDs lists the ids of every artifact of every kind that IndexSourceOf answers for, sorted.
func IndexIDs(ctx context.Context, deps Deps) ([]string, error) {
	var ids []string
	for _, kind := range domain.Kinds() {
		all, err := deps.Artifacts.ListByKind(ctx, kind)
		if err != nil {
			return nil, err
		}
		for _, a := range all {
			src, err := IndexSourceOf(ctx, deps, a.ID())
			if err != nil {
				return nil, err
			}
			if src != nil {
				ids = append(ids, src.ID)
			}
		}
	}
	slices.Sort(ids)
	return ids, nil
}
