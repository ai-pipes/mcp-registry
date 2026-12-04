package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// Logout ends a session. An unknown session is a no-op and is not audited.
func Logout(ctx context.Context, deps Deps, sessionID string) error {
	idHash := deps.Hasher.Hex(sessionID)
	session, err := deps.Sessions.FindByHash(ctx, idHash)
	if err != nil || session == nil {
		return err
	}
	if err := deps.Sessions.Delete(ctx, idHash); err != nil {
		return err
	}
	return deps.Audit.Record(ctx, kernel.AuditEntry{ActorID: ptr(session.UserID), Action: "auth.logout"})
}

// LogoutAll ends every session of a person, the current one included, cancels their pending
// sign-in links (so a link issued earlier cannot open a new session) and audits it. Tokens and
// connections are untouched.
func LogoutAll(ctx context.Context, deps Deps, p domain.Principal) error {
	if err := deps.LoginLinks.DeleteByUser(ctx, p.UserID); err != nil {
		return err
	}
	if err := deps.Sessions.DeleteByUser(ctx, p.UserID); err != nil {
		return err
	}
	return deps.Audit.Record(ctx, kernel.AuditEntry{ActorID: ptr(p.UserID), Action: "auth.logout_all"})
}

// AuthenticateSession returns the principal of a live session, or nil when the session is unknown,
// dead (its row is then deleted), or its person is gone, disabled or suspended (the row is kept). Every
// success refreshes the session's last-seen time.
func AuthenticateSession(ctx context.Context, deps Deps, sessionID string) (*domain.Principal, error) {
	idHash := deps.Hasher.Hex(sessionID)
	session, err := deps.Sessions.FindByHash(ctx, idHash)
	if err != nil || session == nil {
		return nil, err
	}
	now := deps.Clock.Now()
	if !deps.sessionPolicy().Alive(session.LastSeenAt, session.ExpiresAt, now) {
		return nil, deps.Sessions.Delete(ctx, idHash)
	}
	user, err := deps.Users.FindByID(ctx, session.UserID)
	if err != nil || user == nil || user.Disabled || domain.IsAccessSuspended(user) {
		return nil, err
	}
	if err := deps.Sessions.Touch(ctx, idHash, now); err != nil {
		return nil, err
	}
	p := domain.PrincipalOf(*user, domain.ViaSession, "")
	return &p, nil
}

// PruneExpiredSessions is the daily housekeeping: it deletes expired login links, then dead
// sessions (past the idle or the absolute limit). A dead session or link is refused anyway; this only
// keeps the tables from growing. It returns the number of deleted sessions (links are not counted).
func PruneExpiredSessions(ctx context.Context, deps Deps) (int, error) {
	now := deps.Clock.Now()
	if _, err := deps.LoginLinks.DeleteExpired(ctx, now); err != nil {
		return 0, err
	}
	return deps.Sessions.DeleteDead(ctx, deps.sessionPolicy().DeadCutoffs(now))
}
