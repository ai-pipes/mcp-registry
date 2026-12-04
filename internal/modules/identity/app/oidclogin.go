package app

import (
	"context"
	"net/url"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// StartOIDCLoginInput is the input of StartOIDCLogin; ReturnTo is untrusted and normalised.
type StartOIDCLoginInput struct{ ReturnTo string }

// StartOIDCLogin begins Authorization Code + PKCE: it returns the provider's authorization URL
// and remembers the attempt. While the provider is unreachable the error is idp_unavailable and
// nothing is remembered. ReturnTo is normalised to a same-origin path before it is stored.
func StartOIDCLogin(ctx context.Context, deps Deps, in StartOIDCLoginInput) (*url.URL, error) {
	state, err := deps.Random.Base64URL(32)
	if err != nil {
		return nil, err
	}
	nonce, err := deps.Random.Base64URL(32)
	if err != nil {
		return nil, err
	}
	codeVerifier, err := deps.Random.Base64URL(32)
	if err != nil {
		return nil, err
	}
	authURL, err := deps.OIDC.AuthorizationURL(ctx, OIDCAuthorizationInput{
		State:         kernel.NewSecret(state),
		Nonce:         kernel.NewSecret(nonce),
		CodeChallenge: deps.Hasher.Base64URL(codeVerifier),
	})
	if err != nil {
		return nil, err
	}
	if err := deps.PendingLogins.Insert(ctx, PendingLogin{
		State:        kernel.NewSecret(state),
		CodeVerifier: kernel.NewSecret(codeVerifier),
		Nonce:        kernel.NewSecret(nonce),
		ReturnTo:     domain.NormalizeReturnTo(in.ReturnTo),
		ExpiresAt:    domain.LoginStateExpiry(deps.Clock.Now()),
	}); err != nil {
		return nil, err
	}
	return authURL, nil
}

// CompleteOIDCLoginInput is the input of CompleteOIDCLogin; Iss is the callback's iss parameter
// when the provider sent one, IP the client address the callback limiter counts. State and code
// are kernel.Secret.
type CompleteOIDCLoginInput struct {
	State kernel.Secret
	Code  kernel.Secret
	Iss   *string
	IP    string
}

// OIDCLoginResult is a finished sign-in: the new session id (a kernel.Secret) and where to send
// the browser.
type OIDCLoginResult struct {
	SessionID kernel.Secret
	ReturnTo  string
}

// CompleteOIDCLogin finishes the login: it checks the state, the provider's answer and the group
// policy. Order of effects (pinned by the compatibility suite): the pending state is consumed
// first and stays consumed when the exchange fails or the provider is down; idp_unavailable is
// returned without audit and without the limiter; any other exchange failure is audited as
// exchange_failed only while the callback limiter allows, and is reported as invalid_state; a
// successful exchange never touches the limiter. A policy refusal or a disabled person is
// audited before the refusal is returned. The sub of a service account is refused right after the
// lookup, before the group policy (auth.login_failed, reason service_account), so it is never
// suspended. The sub is looked up before the group policy: a policy refusal of a known person
// suspends their access (suspendAccess) before the refusal is audited,
// and a successful sign-in lifts it in the upsert itself; auth.access_restored is written only
// when the person read before the upsert was suspended.
func CompleteOIDCLogin(ctx context.Context, deps Deps, in CompleteOIDCLoginInput) (OIDCLoginResult, error) {
	pending, err := deps.PendingLogins.Consume(ctx, in.State.Reveal())
	if err != nil {
		return OIDCLoginResult{}, err
	}
	if pending == nil || domain.IsLoginStateExpired(pending.ExpiresAt, deps.Clock.Now()) {
		return OIDCLoginResult{}, domain.Err(domain.CodeInvalidState, "login attempt is unknown or expired")
	}

	claims, err := deps.OIDC.Exchange(ctx, OIDCExchangeInput{
		Code:         in.Code,
		CodeVerifier: pending.CodeVerifier,
		Nonce:        pending.Nonce,
		Iss:          in.Iss,
	})
	if err != nil {
		if refusal, ok := domain.AsError(err); ok && refusal.Code == domain.CodeIDPUnavailable {
			return OIDCLoginResult{}, err
		}
		// Anyone can start a login and send a bad code: past the limit per IP the refusal is not
		// recorded (it is still a refusal, and a valid code is never held back by the count).
		if allowed, _ := deps.CallbackLimiter.Hit(in.IP); allowed {
			if err := deps.Audit.Record(ctx, kernel.AuditEntry{
				Action: "auth.login_failed",
				Meta:   map[string]any{"reason": "exchange_failed"},
			}); err != nil {
				return OIDCLoginResult{}, err
			}
		}
		return OIDCLoginResult{}, domain.Err(domain.CodeInvalidState, "the identity provider rejected the login")
	}

	existing, err := deps.Users.FindBySub(ctx, claims.Sub)
	if err != nil {
		return OIDCLoginResult{}, err
	}
	// A service account never signs in, whatever groups the provider sends for its sub: refused
	// before the group check, so a refusal never suspends it either.
	if domain.IsServiceAccount(existing) {
		if err := deps.Audit.Record(ctx, kernel.AuditEntry{
			Action: "auth.login_failed",
			Target: ptr(existing.ID),
			Meta:   map[string]any{"reason": "service_account"},
		}); err != nil {
			return OIDCLoginResult{}, err
		}
		return OIDCLoginResult{}, domain.Err(domain.CodeNotAllowed, errServiceSignIn)
	}
	role, ok := domain.AccessFor(claims.Groups, deps.Policy)
	if !ok {
		if existing != nil {
			if err := suspendAccess(ctx, deps, existing.ID); err != nil {
				return OIDCLoginResult{}, err
			}
		}
		if err := deps.Audit.Record(ctx, kernel.AuditEntry{
			Action: "auth.login_failed",
			Meta:   map[string]any{"reason": "not_allowed", "sub": claims.Sub},
		}); err != nil {
			return OIDCLoginResult{}, err
		}
		return OIDCLoginResult{}, domain.Err(domain.CodeNotAllowed, "your account is not in an allowed group")
	}
	if existing != nil && existing.Disabled {
		if err := deps.Audit.Record(ctx, kernel.AuditEntry{
			ActorID: ptr(existing.ID),
			Action:  "auth.login_failed",
			Meta:    map[string]any{"reason": "disabled"},
		}); err != nil {
			return OIDCLoginResult{}, err
		}
		return OIDCLoginResult{}, domain.Err(domain.CodeDisabled, "account is disabled")
	}

	now := deps.Clock.Now()
	user, err := deps.Users.UpsertFromLogin(ctx, UpsertLogin{Claims: claims, Role: role, At: now})
	if refusal, ok := domain.AsError(err); ok && refusal.Code == domain.CodeServiceAccount {
		// A service account of this sub was created after FindBySub: refused as above, without
		// its id (the read did not see it), with the sub instead.
		if err := deps.Audit.Record(ctx, kernel.AuditEntry{
			Action: "auth.login_failed",
			Meta:   map[string]any{"reason": "service_account", "sub": claims.Sub},
		}); err != nil {
			return OIDCLoginResult{}, err
		}
		return OIDCLoginResult{}, domain.Err(domain.CodeNotAllowed, errServiceSignIn)
	}
	if err != nil {
		return OIDCLoginResult{}, err
	}
	sessionID, err := deps.Random.Base64URL(32)
	if err != nil {
		return OIDCLoginResult{}, err
	}
	if err := deps.Sessions.Insert(ctx, SessionRecord{
		IDHash:     deps.Hasher.Hex(sessionID),
		UserID:     user.ID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  deps.sessionPolicy().Expiry(now),
	}); err != nil {
		return OIDCLoginResult{}, err
	}
	if err := deps.Audit.Record(ctx, kernel.AuditEntry{
		ActorID: ptr(user.ID),
		Action:  "auth.login",
		Meta:    map[string]any{"via": "oidc"},
	}); err != nil {
		return OIDCLoginResult{}, err
	}
	if err := auditRestored(ctx, deps, existing, "oidc"); err != nil {
		return OIDCLoginResult{}, err
	}
	return OIDCLoginResult{SessionID: kernel.NewSecret(sessionID), ReturnTo: pending.ReturnTo}, nil
}

// suspendAccess suspends a person whose sign-in the identity provider refused: their tokens and
// sessions are refused until the next successful sign-in. Only the first refusal is audited; a
// repeat keeps the earlier time and writes nothing.
func suspendAccess(ctx context.Context, deps Deps, userID string) error {
	changed, err := deps.Users.SuspendAccess(ctx, userID, deps.Clock.Now())
	if err != nil || !changed {
		return err
	}
	return deps.Audit.Record(ctx, kernel.AuditEntry{
		Action: "auth.access_suspended",
		Target: ptr(userID),
		Meta:   map[string]any{"reason": "not_allowed"},
	})
}

// auditRestored records that a sign-in (or create-user, via "cli") lifted a suspension; before is
// the person as read before the write cleared it (nil for a new person: nothing to restore). A
// sign-in is the person's own act (actor the person); create-user is the operator's, who has no
// id: no actor, the person as the target.
func auditRestored(ctx context.Context, deps Deps, before *domain.User, via string) error {
	if !domain.IsAccessSuspended(before) {
		return nil
	}
	entry := kernel.AuditEntry{
		ActorID: ptr(before.ID),
		Action:  "auth.access_restored",
		Meta:    map[string]any{"via": via},
	}
	if via == viaCLI {
		entry.ActorID, entry.Target = nil, ptr(before.ID)
	}
	return deps.Audit.Record(ctx, entry)
}

// viaCLI is the via of what an operator's command did (create-user).
const viaCLI = "cli"
