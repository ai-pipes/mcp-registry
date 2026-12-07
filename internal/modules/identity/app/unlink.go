package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// UnlinkDirectoryPerson takes the person userID back from the identity provider: the directory's
// mark is dropped and its state folds into the ordinary flag (not blocked, directory_active true,
// disabled as it is), in one write with user.directory_unlinked {sub} (DirectoryRepository.Unlink).
// actor is the admin who asks (forbidden for anyone else); nil is the operator's command (no actor,
// meta via cli). An unknown person is not_found "user not found", one the directory does not keep
// not_found domain.NotLinkedMessage. It works whatever the directory mode; a later provisioning of
// the same subject links the person again.
func UnlinkDirectoryPerson(ctx context.Context, deps Deps, actor *domain.Principal, userID string) error {
	if actor != nil && !domain.IsAdmin(*actor) {
		return domain.Err(domain.CodeForbidden, "admin only")
	}
	u, err := deps.Users.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	return unlink(ctx, deps, actor, u)
}

// UnlinkDirectoryPersonBySub is UnlinkDirectoryPerson for the operator's command, by sub.
func UnlinkDirectoryPersonBySub(ctx context.Context, deps Deps, sub string) error {
	u, err := deps.Users.FindBySub(ctx, kernel.JSTrim(sub))
	if err != nil {
		return err
	}
	return unlink(ctx, deps, nil, u)
}

func unlink(ctx context.Context, deps Deps, actor *domain.Principal, u *domain.User) error {
	if u == nil {
		return errUserNotFound()
	}
	if !u.DirectoryManaged {
		return domain.Err(domain.CodeNotFound, domain.NotLinkedMessage)
	}
	fact := domain.DirectoryUnlinked(u.OIDCSub)
	entry := kernel.AuditEntry{Action: fact.Action, Target: ptr(u.ID), Meta: fact.Meta}
	if actor != nil {
		entry.ActorID = ptr(actor.UserID)
	} else {
		entry.Meta["via"] = viaCLI
	}
	found, err := deps.Directory.Unlink(ctx, u.ID, []kernel.AuditEntry{entry})
	if err != nil {
		return err
	}
	if !found {
		// Unlinked (or removed) between the read and the write.
		return domain.Err(domain.CodeNotFound, domain.NotLinkedMessage)
	}
	return nil
}
