package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// ErrArtifactUnreadable wraps what the artifact source answers for an artifact whose content it
// cannot read (a missing blob, a broken entry file): retrying does not help, so the event
// handlers and ReindexArtifacts remove its document and skip it (MsgArtifactSkipped) instead of
// failing.
var ErrArtifactUnreadable = errors.New("search: the artifact's content cannot be read")

// MsgArtifactSkipped is the warning logged for an artifact skipped because its content cannot be
// read. Its fields are exactly {artifact: <id>, err: <kernel.ErrorLabel>}, never content.
const MsgArtifactSkipped = "search: artifact skipped, its content cannot be read"

// IndexArtifact brings the artifact's document in line with its source: the current published
// version is (re)indexed, and the document of an artifact that is no longer indexable is removed.
// The full-text body is cut to domain.MaxArtifactBodyChars and the embedder reads
// domain.BuildArtifactPassage. When the embedder fails (or answers a wrong length) the text is
// written all the same through UpsertArtifactEmbedFailed and the embedder's error is returned. A
// cancelled context writes nothing. A content the source cannot read is ErrArtifactUnreadable.
func IndexArtifact(ctx context.Context, d Deps, id string) error {
	src, err := d.Artifacts.ArtifactForIndex(ctx, id)
	if err != nil {
		if _, ok := kernel.AsDomainError(err); ok {
			return fmt.Errorf("%w: %w", ErrArtifactUnreadable, err)
		}
		return err
	}
	if src == nil {
		return d.Index.RemoveArtifacts(ctx, []string{id})
	}
	doc := ArtifactDocument{
		ID: src.ID, Kind: string(src.Kind), FolderID: src.FolderID,
		Name: src.Name, Description: src.Description, Body: domain.ArtifactFTSBody(src.Body),
	}
	vec, err := d.Embedder.EmbedPassage(ctx, domain.BuildArtifactPassage(src.Name, src.Description, src.Body))
	if err == nil && len(vec) != Dimensions {
		err = ErrBadDimensions
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if werr := d.Index.UpsertArtifactEmbedFailed(ctx, doc); werr != nil {
			return werr
		}
		return err
	}
	doc.Embedding = vec
	return d.Index.UpsertArtifact(ctx, doc)
}

// skipUnreadable turns ErrArtifactUnreadable into a removal of the artifact's document and a
// logged skip; other errors pass. The safe failure is "not searchable": a row left in place would
// keep its old folder (after a move) and its old text. An error of the removal is returned.
func skipUnreadable(ctx context.Context, d Deps, id string, err error) error {
	if !errors.Is(err, ErrArtifactUnreadable) {
		return err
	}
	if rerr := d.Index.RemoveArtifacts(ctx, []string{id}); rerr != nil {
		return rerr
	}
	if d.Logger != nil {
		d.Logger.WarnContext(ctx, MsgArtifactSkipped, "artifact", id, "err", kernel.ErrorLabel(err))
	}
	return nil
}

// ReindexArtifacts rebuilds the artifact documents: IndexArtifact for every id the source lists
// and every id the index holds (so the documents of artifacts no longer indexable go), up to
// Deps.Parallelism at once, started in that order (each artifact is its own document, so they are
// independent). An artifact whose content cannot be read loses its document and is logged; any other failure
// (the embedder included) does not stop the run either, and the first one is returned at the
// end (the first in the run's order, as a sequential run would report). A cancelled context
// starts no further artifact and returns once those in flight end. It returns the number of
// artifact documents afterwards.
func ReindexArtifacts(ctx context.Context, d Deps) (int, error) {
	ids, err := d.Artifacts.ArtifactIDsForIndex(ctx)
	if err != nil {
		return 0, err
	}
	indexed, err := d.Index.ArtifactIDs(ctx)
	if err != nil {
		return 0, err
	}
	listed := make(map[string]bool, len(ids))
	for _, id := range ids {
		listed[id] = true
	}
	all := slices.Clone(ids)
	for _, id := range indexed {
		if !listed[id] {
			all = append(all, id)
		}
	}
	errs := make([]error, len(all))
	forEach(len(all), d.workers(), func() bool { return ctx.Err() != nil }, func(i int) {
		errs[i] = skipUnreadable(ctx, d, all[i], IndexArtifact(ctx, d, all[i]))
	})
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if first := firstError(errs); first != nil {
		return 0, first
	}
	return d.Index.CountArtifacts(ctx)
}

// SearchArtifacts is SearchTools over the artifact documents of the filter's kinds and folders:
// full text and vector candidates (similarity >= SkillsMinSimilarity, not the tools' floor) fused
// with RRF, text only when the vector half cannot run. A blank query, limit <= 0, no kinds or no
// folders give no hits at once, with no index or embedder call. The filter reaches both candidate
// queries, so other folders never eat the limit. The caller passes the folder ids the person may
// see, as read from the database (UUIDs: any other value makes the index query fail).
func SearchArtifacts(ctx context.Context, d Deps, query string, limit int, f domain.ArtifactFilter) ([]domain.ArtifactHit, error) {
	q, ok := domain.PrepareArtifactQuery(query, limit, f)
	if !ok {
		return []domain.ArtifactHit{}, nil // never nil: callers render it as []
	}
	fts, vector, err := hybrid(ctx, d, q,
		func(ctx context.Context) ([]domain.Candidate, error) {
			return d.Index.ArtifactFTSCandidates(ctx, q, domain.Candidates, f)
		},
		func(ctx context.Context, embedding []float32) ([]domain.Candidate, error) {
			return d.Index.ArtifactVectorCandidates(ctx, embedding, domain.Candidates, d.SkillsMinSimilarity, f)
		})
	if err != nil {
		return nil, err
	}
	return domain.FuseArtifacts(fts, vector, limit), nil
}
