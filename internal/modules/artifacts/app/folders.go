package app

import (
	"context"
	"fmt"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

// FolderView is a folder as the interfaces show it. Policy is the effective one; OwnPolicy says
// whether the folder has a policy of its own.
type FolderView struct {
	Slug, Name, Description string
	Status                  domain.FolderStatus
	Policy                  domain.Policy
	OwnPolicy               bool
	// Revision grows with every change of the folder itself, not of what is in it.
	Revision int
}

func toFolderView(f *domain.Folder) FolderView {
	return FolderView{
		Slug: f.Slug(), Name: f.Name(), Description: f.Description(),
		Status: f.Status(), Policy: f.Policy(), OwnPolicy: f.HasOwnPolicy(), Revision: f.LoadedRevision(),
	}
}

// CreateFolderCommand creates a folder.
type CreateFolderCommand struct {
	Principal
	Slug, Name, Description string
}

// EditFolderCommand changes a folder's name and description.
type EditFolderCommand struct {
	Principal
	Slug, Name, Description string
}

// SetFolderPolicyCommand sets a folder's own policy; a nil Policy clears it. SeenRevision, unless
// 0, is the revision the principal decided on: a folder changed since is refused.
type SetFolderPolicyCommand struct {
	Principal
	Slug         string
	Policy       *domain.Policy
	SeenRevision int
}

// FolderCommand names a folder.
type FolderCommand struct {
	Principal
	Slug string
}

// CreateFolder creates a folder (admin only); the slug must be free. Like every folder change,
// it answers with the folder's listing (counts and the principal's permissions included).
func CreateFolder(ctx context.Context, deps Deps, cmd CreateFolderCommand) (FolderListing, error) {
	if err := requireAdmin(cmd.Principal); err != nil {
		return FolderListing{}, err
	}
	f, err := domain.NewFolder(domain.NewFolderParams{
		ID: deps.IDs.New(), Slug: cmd.Slug, Name: cmd.Name, Description: cmd.Description, Now: deps.Clock.Now(),
	})
	if err != nil {
		return FolderListing{}, err
	}
	existing, err := deps.Folders.FindBySlug(ctx, f.Slug())
	if err != nil {
		return FolderListing{}, err
	}
	if existing != nil {
		return FolderListing{}, kernel.NewDomainError(domain.CodeExists, fmt.Sprintf("folder %q already exists", f.Slug()))
	}
	eff := kernel.Effects{Events: f.PullEvents(), Audit: []kernel.AuditEntry{auditOf(cmd.Principal, "folder.create", f.Slug(), nil)}}
	if err := deps.Folders.Create(ctx, f, eff); err != nil {
		return FolderListing{}, err
	}
	return written(toListing(f, emptyCounts(), cmd.Principal), nil)
}

// EditFolder changes a folder's name and description (admin only); nothing is written when they
// are unchanged.
func EditFolder(ctx context.Context, deps Deps, cmd EditFolderCommand) (FolderListing, error) {
	return changeFolder(ctx, deps, cmd.Principal, cmd.Slug, "folder.edit", func(f *domain.Folder, now time.Time) (bool, error) {
		return f.Edit(cmd.Name, cmd.Description, now)
	})
}

// SetFolderPolicy sets the folder's own policy, or clears it when the policy is nil (admin only).
// The folder is written by compare-and-set, so a seen revision that is the one read is still the one
// there when it is written.
func SetFolderPolicy(ctx context.Context, deps Deps, cmd SetFolderPolicyCommand) (FolderListing, error) {
	action := "folder.policy_set"
	if cmd.Policy == nil {
		action = "folder.policy_clear"
	}
	return changeFolder(ctx, deps, cmd.Principal, cmd.Slug, action, func(f *domain.Folder, now time.Time) (bool, error) {
		if err := f.CheckSeen(cmd.SeenRevision); err != nil {
			return false, err
		}
		if cmd.Policy == nil {
			return f.ClearPolicy(now), nil
		}
		var stored []kernel.Access
		if f.HasOwnPolicy() {
			stored = policyAccesses(f.Policy())
		}
		changed, err := f.SetPolicy(*cmd.Policy, now)
		if err != nil || !changed {
			return changed, err
		}
		return true, checkPeople(ctx, deps, stored, policyAccesses(f.Policy()))
	})
}

// policyAccesses is the three accesses of a policy, in the order the policy lists them.
func policyAccesses(p domain.Policy) []kernel.Access {
	return []kernel.Access{p.Visibility, p.Publishers, p.Reviewers}
}

// UnarchiveFolder makes a folder active again (admin only); its artifacts stay archived.
func UnarchiveFolder(ctx context.Context, deps Deps, cmd FolderCommand) (FolderListing, error) {
	return changeFolder(ctx, deps, cmd.Principal, cmd.Slug, "folder.unarchive", func(f *domain.Folder, now time.Time) (bool, error) {
		return f.Unarchive(now), nil
	})
}

// ArchiveFolder archives a folder and, in the same write, its active artifacts (admin only). The
// default folder cannot be archived: an artifact created without a folder goes there.
func ArchiveFolder(ctx context.Context, deps Deps, cmd FolderCommand) (FolderListing, error) {
	if err := requireAdmin(cmd.Principal); err != nil {
		return FolderListing{}, err
	}
	if cmd.Slug == defaultFolderSlug {
		return FolderListing{}, kernel.NewDomainError(domain.CodeInvalidFolder,
			fmt.Sprintf("the default folder %q cannot be archived", defaultFolderSlug))
	}
	f, err := loadFolder(ctx, deps, cmd.Slug)
	if err != nil {
		return FolderListing{}, err
	}
	now := deps.Clock.Now()
	if !f.Archive(now) {
		return listingOf(ctx, deps, cmd.Principal, f)
	}
	inFolder, err := deps.Artifacts.ListInFolder(ctx, f.ID())
	if err != nil {
		return FolderListing{}, err
	}
	eff := kernel.Effects{Events: f.PullEvents(), Audit: []kernel.AuditEntry{auditOf(cmd.Principal, "folder.archive", f.Slug(), nil)}}
	var archived []*domain.Artifact
	for _, a := range inFolder {
		if a.Archive(now) {
			archived = append(archived, a)
			eff.Events = append(eff.Events, a.PullEvents()...)
		}
	}
	if err := deps.Folders.ArchiveWithContents(ctx, f, archived, eff); err != nil {
		return FolderListing{}, err
	}
	return written(listingOf(ctx, deps, cmd.Principal, f))
}

// written is the answer of a folder that was just stored: at the next revision.
func written(l FolderListing, err error) (FolderListing, error) {
	l.Revision++
	return l, err
}

// changeFolder is the shape of the admin edits of one folder: load, change, write with the event
// and audit record when something changed.
func changeFolder(ctx context.Context, deps Deps, p Principal, slug, action string, change func(*domain.Folder, time.Time) (bool, error)) (FolderListing, error) {
	if err := requireAdmin(p); err != nil {
		return FolderListing{}, err
	}
	f, err := loadFolder(ctx, deps, slug)
	if err != nil {
		return FolderListing{}, err
	}
	changed, err := change(f, deps.Clock.Now())
	if err != nil {
		return FolderListing{}, err
	}
	if !changed {
		return listingOf(ctx, deps, p, f)
	}
	eff := kernel.Effects{Events: f.PullEvents(), Audit: []kernel.AuditEntry{auditOf(p, action, f.Slug(), nil)}}
	if err := deps.Folders.Save(ctx, f, eff); err != nil {
		return FolderListing{}, err
	}
	return written(listingOf(ctx, deps, p, f))
}
