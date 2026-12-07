package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// LocalAdminSub is the sub of the administrator created for a server that has no OIDC provider.
const LocalAdminSub = "local-admin"

// localAdminName is the display name of that administrator.
const localAdminName = "Admin"

// IssueLoginLinkInput is the input of IssueLoginLink.
type IssueLoginLinkInput struct{ Sub string }

// IssuedLink is a freshly issued login link: the code is shown once and never stored.
type IssuedLink struct {
	Code      kernel.Secret
	ExpiresAt time.Time
}

// IssueLoginLink issues a one-time sign-in link for an existing, enabled person; a service account
// is refused (service_account). Only the code's
// hash is kept. At most one link per person stays live: an earlier one stops working.
func IssueLoginLink(ctx context.Context, deps Deps, in IssueLoginLinkInput) (IssuedLink, error) {
	if deps.LinksDisabled {
		return IssuedLink{}, errLinksDisabled()
	}
	user, err := deps.Users.FindBySub(ctx, in.Sub)
	if err != nil {
		return IssuedLink{}, err
	}
	if user == nil {
		return IssuedLink{}, domain.Err(domain.CodeNotFound, `no user with sub "`+in.Sub+`"`)
	}
	if domain.IsServiceAccount(user) {
		return IssuedLink{}, domain.Err(domain.CodeServiceAccount, errServiceSignIn)
	}
	if user.Disabled {
		return IssuedLink{}, domain.Err(domain.CodeDisabled, "account is disabled")
	}
	now := deps.Clock.Now()
	random, err := deps.Random.Base64URL(32)
	if err != nil {
		return IssuedLink{}, err
	}
	code := domain.NewLoginCode(random)
	expiresAt := domain.LoginLinkExpiry(now)
	if err := deps.LoginLinks.Issue(ctx, LoginLinkRecord{
		CodeHash:  deps.Hasher.Hex(code),
		UserID:    user.ID,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}, []kernel.AuditEntry{{Action: "auth.link_issued", Target: ptr(user.ID)}}); err != nil {
		return IssuedLink{}, err
	}
	return IssuedLink{Code: kernel.NewSecret(code), ExpiresAt: expiresAt}, nil
}

// CompleteLinkLoginInput is the input of CompleteLinkLogin; IP is the client address the limiter counts.
type CompleteLinkLoginInput struct {
	Code kernel.Secret
	IP   string
}

// CompleteLinkLogin redeems a link once and returns the new session id. Unknown, expired and
// already used codes are all invalid_link. Order of effects (pinned by the compatibility suite):
// shape check without the store; the link is consumed (burned even when refused afterwards); the
// person is looked up; a refusal of a consumed link is audited first and only then counted by the
// limiter, and a locked limiter turns any refusal into rate_limited. A directory-managed person
// whose access the directory suspended is refused (forbidden, audit reason suspended): only the
// directory lifts it. Success never touches the
// limiter, so a valid code works from a locked-out address.
func CompleteLinkLogin(ctx context.Context, deps Deps, in CompleteLinkLoginInput) (string, error) {
	if deps.LinksDisabled {
		return "", errLinksDisabled() // before the limiter, the store and the audit: nothing is spent
	}
	if !domain.LooksLikeLoginCode(in.Code.Reveal()) {
		return "", rejectLink(ctx, deps, in.IP, domain.CodeInvalidLink, nil)
	}
	now := deps.Clock.Now()
	link, err := deps.LoginLinks.Consume(ctx, deps.Hasher.Hex(in.Code.Reveal()))
	if err != nil {
		return "", err
	}
	if link == nil {
		return "", rejectLink(ctx, deps, in.IP, domain.CodeInvalidLink, nil)
	}
	user, err := deps.Users.FindByID(ctx, link.UserID)
	if err != nil {
		return "", err
	}
	// The audit record names the person whose link was refused; nobody only when they are gone.
	consumed := &consumedLink{}
	if user != nil {
		consumed.actorID = &user.ID
	}
	switch {
	case domain.IsLoginLinkExpired(link.ExpiresAt, now):
		return "", rejectLink(ctx, deps, in.IP, domain.CodeInvalidLink, consumed)
	case user == nil:
		return "", rejectLink(ctx, deps, in.IP, domain.CodeInvalidLink, &consumedLink{})
	case user.Disabled:
		return "", rejectLink(ctx, deps, in.IP, domain.CodeDisabled, consumed)
	case deps.ownsGroups(user) && user.AccessSuspendedAt != nil:
		// Only the directory lifts its suspensions: refused before any write.
		return "", rejectLink(ctx, deps, in.IP, reasonSuspended, consumed)
	}

	sessionID, err := deps.Random.Base64URL(32)
	if err != nil {
		return "", err
	}
	if err := deps.Sessions.Insert(ctx, SessionRecord{
		IDHash:     deps.Hasher.Hex(sessionID),
		UserID:     user.ID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  deps.sessionPolicy().Expiry(now),
	}, []kernel.AuditEntry{{ActorID: ptr(user.ID), Action: "auth.login", Meta: map[string]any{"via": "link"}}}); err != nil {
		return "", err
	}
	// A link is the operator's emergency access: it lifts a suspension like an OIDC sign-in (not a
	// suspension of a person the identity provider owns, refused above).
	if err := deps.Users.TouchLastLogin(ctx, user.ID, now, deps.DirectoryMode.On(), withRestored(nil, liftable(deps, user), "link")); err != nil {
		return "", err
	}
	return sessionID, nil
}

// reasonSuspended is the audit reason of a link refused because the directory suspended the person;
// the caller gets forbidden.
const reasonSuspended = "suspended"

func errLinksDisabled() error { return domain.Err(domain.CodeNotFound, "login links are disabled") }

// consumedLink says a link was actually consumed; actorID is the person it belonged to, nil when
// they no longer exist.
type consumedLink struct{ actorID *string }

// rejectLink builds the refusal of a link sign-in. Only a consumed link is audited, so an
// unauthenticated caller cannot grow the audit log with unknown or malformed codes.
func rejectLink(ctx context.Context, deps Deps, ip, reason string, consumed *consumedLink) error {
	if consumed != nil {
		if err := deps.Audit.Record(ctx, kernel.AuditEntry{
			ActorID: consumed.actorID,
			Action:  "auth.login_failed",
			Meta:    map[string]any{"reason": reason},
		}); err != nil {
			return err
		}
	}
	allowed, retryAfterSec, _, err := deps.LinkLimiter.Hit(ctx, ip)
	if err != nil {
		return err
	}
	if !allowed {
		kernel.MetricsOr(deps.Metrics).LimiterHit(kernel.LimiterLinkLogin)
		return domain.ErrRetryAfter(domain.CodeRateLimited, "too many failed attempts", retryAfterSec)
	}
	switch reason {
	case domain.CodeDisabled:
		return domain.Err(domain.CodeDisabled, "account is disabled")
	case reasonSuspended:
		return domain.Err(domain.CodeForbidden, "access is suspended by the identity provider")
	}
	return domain.Err(domain.CodeInvalidLink, "the link is invalid or has expired")
}

// LocalAdminEnabled reports whether local-admin exists and is not disabled.
func LocalAdminEnabled(ctx context.Context, deps Deps) (bool, error) {
	u, err := deps.Users.FindBySub(ctx, LocalAdminSub)
	if err != nil {
		return false, err
	}
	if u == nil {
		return false, nil
	}
	return domain.LocalAdminStillEnabled(&domain.Person{Sub: u.OIDCSub, Disabled: u.Disabled}, LocalAdminSub), nil
}

// BootstrapLocalAdmin is for a server without OIDC: it issues a link for local-admin, creating
// that admin when there are no people at all (domain.NeedsBootstrapLink decides; service accounts
// are not people). It also issues a
// new link while local-admin is the only person and has never signed in, so a failed first start
// cannot lock the install out. It returns the code, or issued=false when nothing is due or the
// link could not be issued (that refusal is swallowed: the start continues). A failure of
// provisioning or of the store is returned. Two replicas starting on an empty database both
// provision; the first replica's logged link may be dead, recovery is `login-link local-admin`.
func BootstrapLocalAdmin(ctx context.Context, deps Deps) (code string, issued bool, err error) {
	if deps.LinksDisabled {
		return "", false, nil
	}
	users, err := deps.Users.List(ctx)
	if err != nil {
		return "", false, err
	}
	switch domain.NeedsBootstrapLink(domain.PeopleOf(users), LocalAdminSub) {
	case domain.BootstrapNone:
		return "", false, nil
	case domain.BootstrapCreate:
		if _, err := ProvisionUser(ctx, deps, ProvisionInput{Sub: LocalAdminSub, Name: localAdminName, Role: RoleAdmin}); err != nil {
			return "", false, err
		}
	case domain.BootstrapReissue:
	}
	link, err := IssueLoginLink(ctx, deps, IssueLoginLinkInput{Sub: LocalAdminSub})
	if err != nil {
		if _, refusal := domain.AsError(err); refusal {
			return "", false, nil
		}
		return "", false, err
	}
	return link.Code.Reveal(), true, nil
}
