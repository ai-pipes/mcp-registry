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

// checkStored runs the checks over a stored version, reading one file at a time.
func checkStored(ctx context.Context, deps Deps, kind domain.Kind, v *domain.Version) (domain.CheckReport, error) {
	return checkFiles(kind, v.Parsed, v.Manifest, func(e domain.ManifestEntry) (string, error) {
		return blobText(ctx, deps, e, true)
	})
}

// checkSubmitted runs the checks over a submission that is not stored yet.
func checkSubmitted(kind domain.Kind, c domain.Content, blobs map[string][]byte) (domain.CheckReport, error) {
	return checkFiles(kind, c.Parsed, c.Manifest, func(e domain.ManifestEntry) (string, error) {
		return string(blobs[e.SHA256]), nil
	})
}

func checkFiles(kind domain.Kind, parsed domain.Parsed, m domain.Manifest, read func(domain.ManifestEntry) (string, error)) (domain.CheckReport, error) {
	spec, err := domain.SpecFor(kind)
	if err != nil {
		return domain.CheckReport{}, err
	}
	c := domain.NewContentChecker()
	for _, e := range m.Entries() {
		if e.Binary {
			c.BinaryFile(e.Path)
			continue
		}
		text, err := read(e)
		if err != nil {
			return domain.CheckReport{}, err
		}
		c.File(e.Path, text)
		if e.Path == spec.EntryFile {
			c.Frontmatter(e.Path, text, parsed)
		}
	}
	return c.Report(), nil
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
