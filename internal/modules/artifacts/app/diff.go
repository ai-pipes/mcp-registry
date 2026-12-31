package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// Bounds of a diff (parity with the TypeScript service): a file is diffed only when each side is
// at most maxDiffFileBytes, judged on the manifest size before any blob is read; one request reads
// at most maxDiffRequestChars of text (counted as manifest bytes, read or not, which is stricter
// than decoded characters; the owner accepted that); one file needs at most maxDiffEdits changed lines.
const (
	maxDiffFileBytes    = 200000
	maxDiffRequestChars = 1000000
	maxDiffEdits        = 10000
)

// Statuses of a FileDiff.
const (
	DiffAdded     = "added"
	DiffRemoved   = "removed"
	DiffModified  = "modified"
	DiffUnchanged = "unchanged"
)

// FileDiff is what happened to one file between two versions. Patch is the unified diff of a
// text file that changed; it is nil for an unchanged or binary file, and for one that was too
// large to compare (TooLarge).
type FileDiff struct {
	Path     string
	Status   string
	Patch    *string
	TooLarge bool
}

// DiffQuery asks for the difference between version From (0 = the empty one) and either published
// version To, with ToPending the pending version or, with RejectedID, the principal's own rejected
// version (LastRejected) when it still has that id.
type DiffQuery struct {
	Principal
	Kind      domain.Kind
	Slug      string
	From, To  int
	ToPending bool
	// RejectedID names the version, so that a caller never gets the text of another one than it shows.
	RejectedID string
}

// DiffVersions compares the files of two versions of an artifact the principal may see, ordered
// by path. A hidden artifact, an unknown or unpublished number, and a pending or rejected version
// the principal may not see (or that does not exist) are all not_found.
func DiffVersions(ctx context.Context, deps Deps, q DiffQuery) ([]FileDiff, error) {
	a, f, err := visibleArtifact(ctx, deps, q.Principal, q.Kind, q.Slug, false)
	if err != nil {
		return nil, err
	}
	var from, to domain.Manifest
	if q.From != 0 {
		v, err := publishedVersion(ctx, deps, a, q.From)
		if err != nil {
			return nil, err
		}
		from = v.Manifest
	}
	switch {
	case q.ToPending:
		pending := visiblePending(a, f, q.Principal)
		if pending == nil {
			return nil, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q has no pending version", q.Kind, q.Slug))
		}
		to = pending.Manifest
	case q.RejectedID != "":
		v, err := rejectedVersion(ctx, deps, a, q.Principal, q.RejectedID)
		if err != nil {
			return nil, err
		}
		to = v.Manifest
	default:
		v, err := publishedVersion(ctx, deps, a, q.To)
		if err != nil {
			return nil, err
		}
		to = v.Manifest
	}
	return diffManifests(ctx, deps, from, to)
}

// publishedVersion is a published version of the artifact; any other number is not_found.
func publishedVersion(ctx context.Context, deps Deps, a *domain.Artifact, number int) (*domain.Version, error) {
	var v *domain.Version
	if number > 0 {
		var err error
		if v, err = deps.Artifacts.FindVersion(ctx, a.ID(), number); err != nil {
			return nil, err
		}
	}
	if v == nil || v.State != domain.StatePublished {
		return nil, notFound(fmt.Sprintf("%s %q version", a.Kind(), a.Slug()), fmt.Sprint(number))
	}
	return v, nil
}

// diffManifests compares two manifests path by path, reading the blobs of one pair at a time.
func diffManifests(ctx context.Context, deps Deps, from, to domain.Manifest) ([]FileDiff, error) {
	oldEntries, newEntries := map[string]domain.ManifestEntry{}, map[string]domain.ManifestEntry{}
	var paths []string
	for _, e := range from.Entries() {
		oldEntries[e.Path] = e
		paths = append(paths, e.Path)
	}
	for _, e := range to.Entries() {
		newEntries[e.Path] = e
		if _, both := oldEntries[e.Path]; !both {
			paths = append(paths, e.Path)
		}
	}
	slices.Sort(paths)
	out := make([]FileDiff, 0, len(paths))
	read := int64(0) // text read so far
	for _, path := range paths {
		oldEntry, hadOld := oldEntries[path]
		newEntry, hasNew := newEntries[path]
		d := FileDiff{Path: path}
		switch {
		case !hadOld:
			d.Status = DiffAdded
		case !hasNew:
			d.Status = DiffRemoved
		case oldEntry.SHA256 == newEntry.SHA256:
			d.Status = DiffUnchanged
		default:
			d.Status = DiffModified
		}
		if d.Status == DiffUnchanged || oldEntry.Binary || newEntry.Binary {
			out = append(out, d)
			continue
		}
		if oldEntry.Size > maxDiffFileBytes || newEntry.Size > maxDiffFileBytes || read+oldEntry.Size+newEntry.Size > maxDiffRequestChars {
			d.TooLarge = true
			out = append(out, d)
			continue
		}
		read += oldEntry.Size + newEntry.Size
		oldText, err := blobText(ctx, deps, oldEntry, hadOld)
		if err != nil {
			return nil, err
		}
		newText, err := blobText(ctx, deps, newEntry, hasNew)
		if err != nil {
			return nil, err
		}
		if patch, ok := domain.UnifiedPatch(path, oldText, newText, maxDiffEdits); ok {
			d.Patch = &patch
		} else {
			d.TooLarge = true
		}
		out = append(out, d)
	}
	return out, nil
}

// blobText is the text of a file of a manifest, "" for a side without the file. A blob the store
// does not have (or of another size) is an unexpected failure, not an empty file.
func blobText(ctx context.Context, deps Deps, e domain.ManifestEntry, present bool) (string, error) {
	if !present {
		return "", nil
	}
	b, err := deps.Blobs.Get(ctx, e.SHA256)
	if err != nil {
		return "", err
	}
	if int64(len(b)) != e.Size {
		return "", fmt.Errorf("blob %s of file %q is missing", e.SHA256, e.Path)
	}
	return string(b), nil
}
