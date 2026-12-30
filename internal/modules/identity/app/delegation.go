package app

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// A person's delegation to the bridge: the fresh sign-in of /delegate, the consent they give in the
// agents registry, and the token of each call. An ID token is exchanged once and dropped; only the
// delegation's id, which is no secret, is kept.

// DelegationOutcome is what the callback of a delegation sign-in does next.
type DelegationOutcome struct {
	// RedirectTo is the consent page of the registry; "" when there is nothing to go to.
	RedirectTo string
	ServerName string
	// Text is what the page says when the delegation is not done and there is nothing to go to.
	Text string
	// Done is that the delegation already covers the server.
	Done bool
}

// AgentTokenRequest asks for the token of one call of the server Server, the agent AgentID.
type AgentTokenRequest struct{ UserID, Server, AgentID, Skill, Txn, Traceparent string }

// AgentTokenResult is the token of a call, or why there is none.
type AgentTokenResult struct {
	Token             kernel.Secret
	JTI, DelegationID string
	ExpiresAt         time.Time
	// Refusal is "" on success.
	Refusal domain.BridgeRefusalKind
	// ConfirmationURI goes with RefusalNeedsConfirmation; it is on the registry's origin.
	ConfirmationURI string
}

const (
	auditBridgeDelegated = "ecosystem.bridge_delegated"
	auditBridgeForgotten = "ecosystem.bridge_delegation_forgotten" //nolint:gosec // G101: an audit action
)

const (
	// consentBatch is how many consents one run of the job polls.
	consentBatch = 20
	// minConsentInterval is the shortest pause between polls, and slowDownStep what slow_down adds.
	minConsentInterval = 5 * time.Second
	slowDownStep       = 5 * time.Second
)

var (
	errDelegationPerson = domain.Err(domain.CodeNotAllowed, "only a person can allow this")
	errDelegationServer = domain.Err(domain.CodeNotFound, "server not found")
	errDelegationBridge = domain.Err(domain.CodeBridgeNotReady, "the bridge is not ready; ask your administrator")
	errDelegationState  = domain.Err(domain.CodeInvalidState, "this sign-in is unknown or expired; open the page again")
	errDelegationIDP    = domain.Err(domain.CodeInvalidState, "the identity provider rejected the sign-in")
	errDelegationOther  = domain.Err(domain.CodeNotAllowed, "you signed in as another person")
	errDelegationGroup  = domain.Err(domain.CodeNotAllowed, "your account is not in an allowed group")
	errDelegationStale  = domain.Err(domain.CodeNotAllowed, "the identity provider did not ask you to sign in again")
)

// delegatingPerson is the user of userID when they may delegate: a person, neither disabled nor
// suspended. nil otherwise.
func delegatingPerson(u *domain.User) *domain.User {
	if u == nil || u.Disabled || domain.IsServiceAccount(u) || domain.IsAccessSuspended(u) {
		return nil
	}
	return u
}

// signedInPerson is user as this sign-in leaves them, judged by the group policy exactly as
// CompleteOIDCLogin judges one: the claim's groups decide, unless the directory owns the person's
// groups. A person who no longer qualifies is refused, and suspended as by a refused login. Nothing
// else is stored: this is no sign-in to the gateway.
func signedInPerson(ctx context.Context, d Deps, user domain.User, claims domain.OIDCClaims) (domain.User, error) {
	claims = domain.ClaimGroups(claims)
	role, ok := domain.SignInAccess(&user, claims.Groups, d.Policy, d.DirectoryMode.On())
	if !ok {
		if !d.ownsGroups(&user) {
			if err := suspendAccess(ctx, d, user.ID); err != nil {
				return domain.User{}, err
			}
		}
		if err := d.Audit.Record(ctx, kernel.AuditEntry{
			Action: "auth.login_failed",
			Meta:   map[string]any{"reason": "not_allowed", "sub": claims.Sub},
		}); err != nil {
			return domain.User{}, err
		}
		return domain.User{}, errDelegationGroup
	}
	user.Role = role
	if !d.ownsGroups(&user) {
		user.Groups = claims.Groups
	}
	return user, nil
}

// StartDelegation begins a fresh sign-in of the person who wants the bridge to call the server's
// agent for them. It returns the provider's authorization URL and the state of the attempt, which
// the browser is bound to.
func StartDelegation(ctx context.Context, d Deps, p domain.Principal, server string) (*url.URL, kernel.Secret, error) {
	var none kernel.Secret
	switch {
	case p.OnBehalf != nil,
		p.Via != domain.ViaSession && p.Via != domain.ViaToken && p.Via != domain.ViaOAuth:
		return nil, none, errDelegationPerson
	}
	user, err := d.Users.FindByID(ctx, p.UserID)
	if err != nil {
		return nil, none, err
	}
	if delegatingPerson(user) == nil {
		return nil, none, errDelegationPerson
	}
	if _, ok, err := d.BridgeTargets.TargetFor(ctx, p, server); err != nil {
		return nil, none, err
	} else if !ok {
		return nil, none, errDelegationServer
	}
	if _, _, err := bridgeCredentials(ctx, d); errors.Is(err, ErrBridgeNotReady) {
		return nil, none, errDelegationBridge
	} else if err != nil {
		return nil, none, err
	}
	var random [3]string
	for i := range random {
		if random[i], err = d.Random.Base64URL(32); err != nil {
			return nil, none, err
		}
	}
	state := kernel.NewSecret(domain.DelegationStatePrefix + random[0])
	nonce, verifier := kernel.NewSecret(random[1]), random[2]
	authURL, err := d.OIDC.AuthorizationURL(ctx, OIDCAuthorizationInput{
		State: state, Nonce: nonce, CodeChallenge: d.Hasher.Base64URL(verifier), FreshLogin: true,
	})
	if err != nil {
		return nil, none, err
	}
	now := d.Clock.Now()
	if err := d.BridgeLogins.Insert(ctx, BridgeLogin{
		State: state, CodeVerifier: kernel.NewSecret(verifier), Nonce: nonce, UserID: p.UserID, Server: server,
		StartedAt: now, ExpiresAt: domain.LoginStateExpiry(now),
	}); err != nil {
		return nil, none, err
	}
	return authURL, state, nil
}

// CompleteDelegation finishes the sign-in of /delegate. It needs no session: the pending attempt,
// which the caller has checked the browser is bound to, names the person, and the ID token must be
// theirs. It never signs anybody in.
func CompleteDelegation(ctx context.Context, d Deps, state, code kernel.Secret, iss *string) (DelegationOutcome, error) {
	var none DelegationOutcome
	login, err := d.BridgeLogins.Consume(ctx, state.Reveal())
	if err != nil {
		return none, err
	}
	if login == nil || domain.IsLoginStateExpired(login.ExpiresAt, d.Clock.Now()) {
		return none, errDelegationState
	}
	identity, err := d.OIDC.ExchangeIdentity(ctx, OIDCExchangeInput{Code: code, CodeVerifier: login.CodeVerifier, Nonce: login.Nonce, Iss: iss})
	if err != nil {
		if refusal, ok := domain.AsError(err); ok && refusal.Code == domain.CodeIDPUnavailable {
			return none, err
		}
		warnBridge(d, "exchange_failed")
		return none, errDelegationIDP
	}
	user, err := d.Users.FindBySub(ctx, identity.Claims.Sub)
	if err != nil {
		return none, err
	}
	if delegatingPerson(user) == nil || user.ID != login.UserID {
		return none, errDelegationOther
	}
	// Only auth_time proves that the person signed in for this flow. A token without it proves
	// nothing, unless the operator lets its iat stand in.
	signedInAt := identity.AuthTime
	switch {
	case identity.AuthTimeUnreadable:
		warnBridge(d, "auth_time_unreadable")
	case signedInAt.IsZero():
		if d.BridgePresenceFromIAT {
			signedInAt = identity.IssuedAt
			warnBridge(d, "presence_from_iat")
		} else {
			warnBridge(d, "auth_time_missing")
		}
	}
	if !domain.FreshSignIn(signedInAt, login.StartedAt) {
		return none, errDelegationStale
	}
	person, err := signedInPerson(ctx, d, *user, identity.Claims)
	if err != nil {
		return none, err
	}
	// Access may have changed since the start.
	target, ok, err := d.BridgeTargets.TargetFor(ctx, d.principalOf(person, domain.ViaSession, ""), login.Server)
	if err != nil {
		return none, err
	}
	if !ok {
		return none, errDelegationServer
	}
	c, _, err := bridgeCredentials(ctx, d)
	if errors.Is(err, ErrBridgeNotReady) {
		return none, errDelegationBridge
	}
	if err != nil {
		return none, err
	}
	out := DelegationOutcome{ServerName: target.ServerName}
	answer, err := d.BridgeRegistry.ExchangeIDToken(ctx, c, identity.IDToken, target.AgentID, target.Skills)
	switch {
	case errors.Is(err, ErrRegistryUnreachable):
		warnBridge(d, registryReason(err))
		out.Text = delegationText(domain.RefusalTemporary, target.ServerName)
		return out, nil
	case err != nil:
		return none, err
	}
	r := answer.Refusal
	switch {
	case r == nil && answer.DelegationID != "":
		if err := putDelegation(ctx, d, user.ID, login.Server, answer.DelegationID); err != nil {
			return none, err
		}
		out.Done = true
	case r == nil:
		warnBridge(d, "no_delegation_id")
		out.Text = delegationText(domain.RefusalAgentUnavailable, target.ServerName)
	case r.Code == codeConsentRequired && r.ConsentURI != "" && r.ConsentRequestID != "":
		if !domain.SameOrigin(r.ConsentURI, c.Issuer) {
			warnBridge(d, "consent_uri_foreign")
			out.Text = "the agents registry answered with an unexpected address"
			return out, nil
		}
		now := d.Clock.Now()
		interval := max(time.Duration(r.Interval)*time.Second, minConsentInterval)
		if err := d.BridgeConsents.Put(ctx, BridgeConsent{
			UserID: user.ID, ConsentRequestID: r.ConsentRequestID, Server: login.Server,
			AgentID: target.AgentID, Scope: strings.Join(target.Skills, " "),
			Interval: interval, NextPollAt: now.Add(interval), ExpiresAt: now.Add(time.Duration(r.ExpiresIn) * time.Second),
		}); err != nil {
			return none, err
		}
		out.RedirectTo = r.ConsentURI
	default:
		logRefusal(d, r)
		out.Text = delegationText(domain.RefusalOf(r.Code, r.Reason), target.ServerName)
	}
	return out, nil
}

// The codes and reasons of the token service this file reads itself.
const (
	codeConsentRequired  = "consent_required"
	codeAuthPending      = "authorization_pending"
	codeSlowDown         = "slow_down"
	reasonPresence       = "presence_required"
	reasonConsentDenied  = "consent_denied"
	reasonMalformedInput = "malformed_request"
)

// delegationText is what the delegation page says about a refusal: the gateway's words of a call.
func delegationText(kind domain.BridgeRefusalKind, name string) string {
	switch kind {
	case domain.RefusalCardPending:
		return name + " is waiting for the agents registry to approve mcp-registry's agent card."
	case domain.RefusalNoRegistryAccess:
		return "You have no access to the agents registry, which " + name + " needs. Ask your administrator."
	case domain.RefusalTemporary:
		return name + " is temporarily unavailable. Try again later."
	case domain.RefusalConsentDenied:
		return "You refused to let mcp-registry use " + name + " on your behalf."
	case domain.RefusalNeedsDelegation, domain.RefusalForgetDelegation, domain.RefusalNeedsConfirmation:
		return "The agents registry did not let you allow " + name + ". Open this page again."
	default:
		return name + " is unavailable."
	}
}

// logRefusal logs the reason label of a refusal, never anything else of the answer.
func logRefusal(d Deps, r *STSRefusal) {
	if d.Logger == nil {
		return
	}
	message := "agents registry refused a token"
	if r.Reason == reasonMalformedInput {
		message = "the agents registry refused the bridge's request as malformed: a bug of the gateway"
	}
	d.Logger.Warn(message, "reason", label(r.Reason))
}

// label is s when it looks like a reason label, else "other": the registry's words are not trusted
// into the log.
func label(s string) string {
	if s == "" || len(s) > 64 || strings.Trim(s, "abcdefghijklmnopqrstuvwxyz_") != "" {
		return "other"
	}
	return s
}

func putDelegation(ctx context.Context, d Deps, userID, server, delegationID string) error {
	// The registry has made the delegation: a caller who gave up must not lose its id.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
	defer cancel()
	return d.BridgeDelegations.Put(wctx, userID, delegationID, delegationAudit(auditBridgeDelegated, userID, server, delegationID))
}

func delegationAudit(action, userID, server, delegationID string) []kernel.AuditEntry {
	return []kernel.AuditEntry{{Action: action, ActorID: &userID, Meta: map[string]any{"server": server, "delegationId": delegationID}}}
}

// pollConsent asks about a waited-for consent once and keeps what the answer says. stored is the id
// of the delegation it brought, "" when none; transient that the registry could not tell.
func pollConsent(ctx context.Context, d Deps, c BridgeCredentials, w BridgeConsent, txn, traceparent string) (
	answer ExchangeAnswer, stored string, transient bool, err error,
) {
	answer, perr := d.BridgeRegistry.PollConsent(ctx, c, w.ConsentRequestID, w.AgentID, w.Scope, txn, traceparent)
	now := d.Clock.Now()
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ecosystemWriteTimeout)
	defer cancel()
	later := func(interval time.Duration) error {
		return d.BridgeConsents.Reschedule(wctx, w.UserID, w.ConsentRequestID, now.Add(interval), interval)
	}
	if perr != nil {
		warnBridge(d, registryReason(perr))
		return ExchangeAnswer{}, "", true, later(w.Interval)
	}
	r := answer.Refusal
	switch {
	case r == nil && answer.DelegationID != "",
		r != nil && r.Code == codeConsentRequired && r.Reason == reasonPresence && r.DelegationID != "":
		id := answer.DelegationID
		if r != nil {
			id = r.DelegationID
		}
		// Put deletes the consent.
		if err := putDelegation(ctx, d, w.UserID, w.Server, id); err != nil {
			return answer, "", false, err
		}
		return answer, id, false, nil
	case r == nil:
		warnBridge(d, "no_delegation_id")
	case r.Code == codeAuthPending:
		return answer, "", false, later(w.Interval)
	case r.Code == codeSlowDown:
		return answer, "", false, later(max(w.Interval+slowDownStep, r.RetryAfter))
	case domain.RefusalOf(r.Code, r.Reason) == domain.RefusalTemporary:
		logRefusal(d, r)
		return answer, "", true, later(max(w.Interval, r.RetryAfter))
	case r.Reason == reasonConsentDenied:
		return answer, "", false, d.BridgeConsents.Deny(wctx, w.UserID, w.ConsentRequestID)
	default:
		logRefusal(d, r)
	}
	return answer, "", false, d.BridgeConsents.Delete(wctx, w.UserID, w.ConsentRequestID)
}

// PollBridgeConsents is the job that asks about the consents people were sent to give.
func PollBridgeConsents(ctx context.Context, d Deps) error {
	c, _, err := bridgeCredentials(ctx, d)
	if errors.Is(err, ErrBridgeNotReady) {
		return nil
	}
	if err != nil {
		return err
	}
	due, err := d.BridgeConsents.Due(ctx, d.Clock.Now(), consentBatch)
	if err != nil {
		return err
	}
	var failed []error
	for _, w := range due {
		if ctx.Err() != nil {
			break
		}
		// The token the answer may carry is dropped: only the delegation is kept.
		if _, _, _, err := pollConsent(ctx, d, c, w, "", ""); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// AgentToken is the token of one call: for the person, to the agent, with the one skill.
func AgentToken(ctx context.Context, d Deps, r AgentTokenRequest) (AgentTokenResult, error) {
	var none AgentTokenResult
	c, _, err := bridgeCredentials(ctx, d)
	if errors.Is(err, ErrBridgeNotReady) {
		return AgentTokenResult{Refusal: domain.RefusalAgentUnavailable}, nil
	}
	if err != nil {
		return none, err
	}
	id, found, err := d.BridgeDelegations.Get(ctx, r.UserID)
	if err != nil {
		return none, err
	}
	if found {
		res, err := delegatedToken(ctx, d, c, r, id)
		if err != nil || res.Refusal != domain.RefusalNeedsDelegation {
			return res, err
		}
	}
	// The person may have just consented, before the job asked.
	return consentedToken(ctx, d, c, r)
}

// delegatedToken asks for the token under the delegation id.
func delegatedToken(ctx context.Context, d Deps, c BridgeCredentials, r AgentTokenRequest, id string) (AgentTokenResult, error) {
	var none AgentTokenResult
	answer, err := d.BridgeRegistry.ExchangeDelegation(ctx, c, id, r.AgentID, r.Skill, r.Txn, r.Traceparent)
	switch {
	case errors.Is(err, ErrRegistryUnreachable):
		warnBridge(d, registryReason(err))
		return AgentTokenResult{Refusal: domain.RefusalTemporary}, nil
	case err != nil:
		return none, err
	}
	refusal := answer.Refusal
	if refusal == nil {
		return tokenResult(answer, id), nil
	}
	logRefusal(d, refusal)
	res := AgentTokenResult{Refusal: domain.RefusalOf(refusal.Code, refusal.Reason)}
	switch res.Refusal {
	case domain.RefusalForgetDelegation:
		if err := d.BridgeDelegations.Forget(ctx, r.UserID, id, delegationAudit(auditBridgeForgotten, r.UserID, r.Server, id)); err != nil {
			return none, err
		}
		res.Refusal = domain.RefusalNeedsDelegation
	case domain.RefusalNeedsConfirmation:
		if !domain.SameOrigin(refusal.ConfirmationURI, c.Issuer) {
			warnBridge(d, "confirmation_uri_foreign")
			res.Refusal = domain.RefusalAgentUnavailable
			break
		}
		res.ConfirmationURI = refusal.ConfirmationURI
	}
	return res, nil
}

// consentedToken is the token of a call of a person without a usable delegation: their waited-for
// consent, if it is due, is asked about once.
func consentedToken(ctx context.Context, d Deps, c BridgeCredentials, r AgentTokenRequest) (AgentTokenResult, error) {
	var none AgentTokenResult
	needs := AgentTokenResult{Refusal: domain.RefusalNeedsDelegation}
	w, err := d.BridgeConsents.Get(ctx, r.UserID)
	if err != nil || w == nil {
		return needs, err
	}
	now := d.Clock.Now()
	switch {
	case !now.Before(w.ExpiresAt):
		return needs, nil
	case w.Denied:
		if w.AgentID == r.AgentID {
			return AgentTokenResult{Refusal: domain.RefusalConsentDenied}, nil
		}
		return needs, nil
	case now.Before(w.NextPollAt):
		return needs, nil
	}
	answer, id, transient, err := pollConsent(ctx, d, c, *w, r.Txn, r.Traceparent)
	switch {
	case err != nil:
		return none, err
	case transient:
		return AgentTokenResult{Refusal: domain.RefusalTemporary}, nil
	case id == "" || answer.Refusal != nil:
		return needs, nil
	case w.AgentID == r.AgentID && w.Scope == r.Skill:
		return tokenResult(answer, id), nil
	}
	// The consent's token has other skills or another agent than this call: a call's token has one.
	return delegatedToken(ctx, d, c, r, id)
}

func tokenResult(a ExchangeAnswer, delegationID string) AgentTokenResult {
	return AgentTokenResult{Token: a.Token, JTI: a.JTI, ExpiresAt: a.ExpiresAt, DelegationID: delegationID}
}
