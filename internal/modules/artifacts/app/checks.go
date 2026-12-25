package app

import (
	"context"
	"fmt"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// The content checks run when somebody looks or writes, never on the MCP paths, and nothing is
// stored: they cost well under a millisecond for an ordinary skill, and a new rule then applies to
// the versions already published too.

// ChecksQuery asks for the content checks of published version Version (0 = the current one) or,
// with Pending, of the pending version.
type ChecksQuery struct {
	Principal
	Kind    domain.Kind
	Slug    string
	Version int
	Pending bool
}

// CheckVersion runs the content checks over a version the principal may see. A hidden artifact, an
// unknown or unpublished number, and a pending version the principal may not see (or that does not
// exist) are all not_found.
func CheckVersion(ctx context.Context, deps Deps, q ChecksQuery) (domain.CheckReport, error) {
	a, f, err := visibleArtifact(ctx, deps, q.Principal, q.Kind, q.Slug, false)
	if err != nil {
		return domain.CheckReport{}, err
	}
	var v *domain.Version
	switch {
	case q.Pending:
		if v = visiblePending(a, f, q.Principal); v == nil {
			return domain.CheckReport{}, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q has no pending version", q.Kind, q.Slug))
		}
	case q.Version == 0:
		if v = a.Current(); v == nil {
			return domain.CheckReport{}, kernel.NewDomainError(domain.CodeNotFound, fmt.Sprintf("%s %q has no published version", q.Kind, q.Slug))
		}
	default:
		if v, err = publishedVersion(ctx, deps, a, q.Version); err != nil {
			return domain.CheckReport{}, err
		}
	}
	return checkStored(ctx, deps, q.Kind, v)
}

// checkStored is the report of a stored version; a run reads one file at a time.
func checkStored(ctx context.Context, deps Deps, kind domain.Kind, v *domain.Version) (domain.CheckReport, error) {
	return checkContent(ctx, deps, kind, v.Parsed, v.Manifest, func(ctx context.Context, e domain.ManifestEntry) (string, error) {
		return blobText(ctx, deps, e, true)
	})
}

// checkSubmitted is the report of a submission that is not stored yet.
func checkSubmitted(ctx context.Context, deps Deps, kind domain.Kind, c domain.Content, blobs map[string][]byte) (domain.CheckReport, error) {
	return checkContent(ctx, deps, kind, c.Parsed, c.Manifest, func(_ context.Context, e domain.ManifestEntry) (string, error) {
		return string(blobs[e.SHA256]), nil
	})
}

// checkContent runs the checks within the instance's bound (CheckRuns): every check of a version,
// on a read or a write, goes through here.
func checkContent(ctx context.Context, deps Deps, kind domain.Kind, parsed domain.Parsed, m domain.Manifest,
	read func(context.Context, domain.ManifestEntry) (string, error),
) (domain.CheckReport, error) {
	spec, err := domain.SpecFor(kind)
	if err != nil {
		return domain.CheckReport{}, err
	}
	entries := m.Entries()
	return deps.Checks.do(ctx, deps.Tracer, contentKey(deps.Hasher, kind, entries), func(ctx context.Context) (domain.CheckReport, error) {
		c := domain.NewContentChecker()
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return domain.CheckReport{}, err
			}
			text, err := read(ctx, e)
			if err != nil {
				return domain.CheckReport{}, err
			}
			check := c.File
			if e.Binary {
				check = c.BinaryFile
			}
			if err := check(ctx, e.Path, text); err != nil {
				return domain.CheckReport{}, err
			}
			if e.Path == spec.EntryFile {
				if err := c.Frontmatter(ctx, e.Path, text, parsed); err != nil {
					return domain.CheckReport{}, err
				}
			}
		}
		return c.Report(), nil
	})
}

// contentKey identifies everything a report depends on: the kind, and the path, the content and
// the type of every file in order. The frontmatter is decoded from the entry file, so it adds
// nothing.
func contentKey(h Hasher, kind domain.Kind, entries []domain.ManifestEntry) string {
	b := fmt.Appendf(nil, "%q\n", string(kind))
	for _, e := range entries {
		b = fmt.Appendf(b, "%q %q %t\n", e.Path, e.SHA256, e.Binary)
	}
	return h.SHA256(b)
}

// refuseStored refuses to publish a stored version with a high finding where the mode is block. In
// the mode warn it reads nothing, so a restore or an approval costs and fails as without checks.
func refuseStored(ctx context.Context, deps Deps, kind domain.Kind, v *domain.Version) error {
	if deps.ContentChecks != domain.ChecksBlock {
		return nil
	}
	report, err := checkStored(ctx, deps, kind, v)
	if err != nil {
		return err
	}
	return report.Refusal(deps.ContentChecks)
}
