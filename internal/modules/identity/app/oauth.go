package app

import (
	"context"
	"net/url"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

// The gateway as the OAuth 2.1 authorization server of its own /mcp: dynamic client registration
// (RFC 7591), the authorization code flow with PKCE S256, rotating one-time refresh tokens, token
// revocation (RFC 7009) and the oat_ access tokens /mcp accepts. Token, code and request id values
// are drawn here and handed to the client once; only their SHA-256 reaches the store, and none of
// them an audit record.

const (
	oauthRandomBytes = 32
	// Audit actions of the OAuth flow.
	actionOAuthGrant        = "oauth.grant"
	actionOAuthDeny         = "oauth.deny"
	actionOAuthRefreshReuse = "oauth.refresh_reuse"
	actionOAuthRevoke       = "oauth.revoke"
	// Reasons of oauth.revoke beyond the domain.Holder* ones.
	revokeReasonClient     = "client"
	revokeReasonUser       = "user"
	revokeReasonMaxSession = "max_session"
)

// errOAuthOff is every OAuth use case's answer while OAuth is off (or not wired).
func errOAuthOff() *domain.Error { return domain.Err(domain.CodeNotFound, "OAuth is not enabled") }

// oauthOn reports whether the OAuth use cases run: MCP_OAUTH is on and a store is wired.
func oauthOn(deps Deps) bool { return deps.OAuthEnabled && deps.OAuth != nil }

// limited is the rate_limited refusal of an OAuth limiter, counted as metric under label.
func limited(deps Deps, label string, retryAfterSec int) *domain.Error {
	kernel.MetricsOr(deps.Metrics).LimiterHit(label)
	return domain.ErrRetryAfter(domain.CodeRateLimited, "too many requests", retryAfterSec)
}

// --- registration ---

// RegisterClientInput is the metadata a client sent to the registration endpoint (RFC 7591).
type RegisterClientInput struct {
	Name                    string
	RedirectURIs            []string
	ClientURI               string
	ApplicationType         string
	GrantTypes              []string
	ResponseTypes           []string
	TokenEndpointAuthMethod string
}

// RegisteredClient is a registered client as the registration response describes it.
type RegisteredClient struct {
	ClientID                string
	IssuedAt                time.Time
	Name                    string
	RedirectURIs            []string
	ClientURI               string
	ApplicationType         string
	GrantTypes              []string
	ResponseTypes           []string
	TokenEndpointAuthMethod string
}

// RegisterClient registers a public client (no secret). Every registration counts against the
// caller's address with RegisterLimiter; past its budget the answer is rate_limited with a delay.
// Registration is anonymous and not audited; a client nobody allows is pruned after a day.
func RegisterClient(ctx context.Context, deps Deps, ip string, in RegisterClientInput) (RegisteredClient, error) {
	if !oauthOn(deps) {
		return RegisteredClient{}, errOAuthOff()
	}
	if deps.RegisterLimiter != nil {
		allowed, retryAfter, _, err := deps.RegisterLimiter.Hit(ctx, ip)
		if err != nil {
			return RegisteredClient{}, err
		}
		if !allowed {
			return RegisteredClient{}, limited(deps, kernel.LimiterOAuthRegister, retryAfter)
		}
	}
	if err := domain.ValidateRegistrationMethods(in.GrantTypes, in.ResponseTypes, in.TokenEndpointAuthMethod); err != nil {
		return RegisteredClient{}, err
	}
	reg, derr := domain.NewClientRegistration(in.Name, in.RedirectURIs, in.ClientURI, in.ApplicationType)
	if derr != nil {
		return RegisteredClient{}, derr
	}
	id, err := deps.OAuth.RegisterClient(ctx, reg)
	if err != nil {
		return RegisteredClient{}, err
	}
	grants := in.GrantTypes
	if len(grants) == 0 {
		grants = []string{"authorization_code", "refresh_token"}
	}
	return RegisteredClient{
		ClientID: id, IssuedAt: deps.Clock.Now(), Name: reg.Name, RedirectURIs: reg.RedirectURIs,
		ClientURI: reg.ClientURI, ApplicationType: reg.ApplicationType, GrantTypes: append([]string(nil), grants...),
		ResponseTypes: []string{"code"}, TokenEndpointAuthMethod: "none",
	}, nil
}

// --- authorization ---

// AuthorizeInput is an authorization request (/oauth/authorize). State is the client's own value,
// echoed back (unset: the client sent none).
type AuthorizeInput struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	State               kernel.Secret
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	Resource            string
	// IP is the caller's address: a metadata document's fetch counts against it.
	IP string
}

// AuthorizeError is a refused authorization request. RedirectSafe is false while the client or
// its redirect URI is not established, and for a redirect URI on another site: anyone may register
// a client, so an automatic redirect there would make the gateway an open redirector (RFC 9700
// section 4.11.2). The error must then be shown, never sent anywhere. When it
// is true (a loopback redirect URI) RedirectTo is the client's redirect URI with error, error_description, state and iss.
type AuthorizeError struct {
	Code         string
	Description  string
	RedirectSafe bool
	RedirectTo   string
}

func (e *AuthorizeError) Error() string { return e.Code + ": " + e.Description }

// StartAuthorization checks an authorization request and stores it for the person's decision: the
// client and the redirect URI first (refusals not safe to redirect), then response type, PKCE,
// scope and resource (refusals sent back to a loopback redirect URI, shown otherwise). It returns the request's id (32
// random bytes; only its SHA-256 is stored), valid domain.AuthRequestTTL.
func StartAuthorization(ctx context.Context, deps Deps, in AuthorizeInput) (kernel.Secret, error) {
	if !oauthOn(deps) {
		return kernel.Secret{}, &AuthorizeError{Code: domain.CodeNotFound, Description: "OAuth is not enabled"}
	}
	var client *OAuthClient
	if in.ClientID != "" {
		c, err := authorizeClient(ctx, deps, in.IP, in.ClientID)
		if err != nil {
			return kernel.Secret{}, err
		}
		client = c
	}
	if client == nil {
		return kernel.Secret{}, &AuthorizeError{Code: domain.CodeInvalidClient, Description: "unknown client_id"}
	}
	redirect, ok := domain.PickRedirect(client.RedirectURIs, in.RedirectURI)
	if !ok {
		return kernel.Secret{}, &AuthorizeError{Code: domain.CodeInvalidRedirectURI, Description: "redirect_uri is not registered for this client"}
	}
	state := ""
	if in.State.IsSet() {
		state = in.State.Reveal()
	}
	refuse := func(err error) (kernel.Secret, error) {
		e, _ := domain.AsError(err)
		if !domain.IsLoopbackRedirect(redirect) {
			return kernel.Secret{}, &AuthorizeError{Code: e.Code, Description: e.Message}
		}
		return kernel.Secret{}, &AuthorizeError{
			Code: e.Code, Description: e.Message, RedirectSafe: true,
			RedirectTo: authorizationResponse(deps, redirect, in.State, url.Values{"error": {e.Code}, "error_description": {e.Message}}),
		}
	}
	if err := domain.ValidateAuthorizeParams(in.ResponseType, in.CodeChallenge, in.CodeChallengeMethod, state); err != nil {
		return refuse(err)
	}
	scope, err := domain.ResolveScope(in.Scope)
	if err != nil {
		return refuse(err)
	}
	resource, err := domain.ResolveResource(in.Resource, deps.OAuthResource)
	if err != nil {
		return refuse(err)
	}
	id, rerr := deps.Random.Base64URL(oauthRandomBytes)
	if rerr != nil {
		return kernel.Secret{}, rerr
	}
	now := deps.Clock.Now()
	if err := deps.OAuth.SaveRequest(ctx, deps.Hasher.Hex(id), OAuthRequest{
		ClientID: client.ID, RedirectURI: redirect, State: in.State, CodeChallenge: in.CodeChallenge,
		Scope: scope, Resource: resource, ExpiresAt: now.Add(domain.AuthRequestTTL),
	}, now); err != nil {
		return kernel.Secret{}, err
	}
	return kernel.NewSecret(id), nil
}

// authorizationResponse is the redirect URI with params, the client's state (when it sent one) and
// the issuer (RFC 9207).
func authorizationResponse(deps Deps, redirect string, state kernel.Secret, params url.Values) string {
	if state.IsSet() && state.Reveal() != "" {
		params.Set("state", state.Reveal())
	}
	params.Set("iss", deps.OAuthIssuer)
	return domain.AuthorizationRedirect(redirect, params)
}

// AuthorizationView is what the consent page shows of a pending request.
type AuthorizationView struct {
	ClientName   string
	ClientURI    string
	RedirectHost string
	Scope        string
	// ClientHost is the host (and port) of a metadata-document client's URL; "" for a registered one.
	ClientHost string
	// LoopbackRedirect: a metadata-document client whose sign-in returns to a loopback address, so
	// the code goes to an app on the person's computer, not to ClientHost.
	LoopbackRedirect bool
}

// pendingRequest is a live request with its client, for a person signed in to the web UI.
func pendingRequest(ctx context.Context, deps Deps, p domain.Principal, requestID kernel.Secret) (string, *OAuthRequest, *OAuthClient, error) {
	if !oauthOn(deps) {
		return "", nil, nil, errOAuthOff()
	}
	if p.Via != domain.ViaSession {
		return "", nil, nil, domain.Err(domain.CodeForbidden, "only a web session may decide an authorization")
	}
	notFound := domain.Err(domain.CodeNotFound, "authorization request not found or expired")
	if !requestID.IsSet() || requestID.Reveal() == "" {
		return "", nil, nil, notFound
	}
	hash := deps.Hasher.Hex(requestID.Reveal())
	req, err := deps.OAuth.FindRequest(ctx, hash, deps.Clock.Now())
	if err != nil {
		return "", nil, nil, err
	}
	if req == nil {
		return "", nil, nil, notFound
	}
	client, err := deps.OAuth.FindClient(ctx, req.ClientID)
	if err != nil {
		return "", nil, nil, err
	}
	if client == nil {
		return "", nil, nil, notFound
	}
	return hash, req, client, nil
}

// ReadAuthorization describes a pending request to the signed-in person; not_found when it is
// unknown or expired.
func ReadAuthorization(ctx context.Context, deps Deps, p domain.Principal, requestID kernel.Secret) (AuthorizationView, error) {
	_, req, client, err := pendingRequest(ctx, deps, p, requestID)
	if err != nil {
		return AuthorizationView{}, err
	}
	host := ""
	if u, perr := url.Parse(req.RedirectURI); perr == nil {
		host = u.Host
	}
	v := AuthorizationView{ClientName: client.Name, ClientURI: client.ClientURI, RedirectHost: host, Scope: req.Scope}
	if client.MetadataURL != "" {
		v.ClientHost = domain.MetadataClientHost(client.MetadataURL)
		v.LoopbackRedirect = domain.IsLoopbackRedirect(req.RedirectURI)
	}
	return v, nil
}

// DecideAuthorization records the signed-in person's decision on a pending request and returns
// where the browser goes: the redirect URI with a one-time oac_ code (allow) or access_denied
// (deny), the state and the issuer. Only a web session decides; a service account, a suspended,
// disabled or unknown person is forbidden. The decision consumes the request and is audited
// (oauth.grant or oauth.deny) in its transaction.
func DecideAuthorization(ctx context.Context, deps Deps, p domain.Principal, requestID kernel.Secret, allow bool) (string, error) {
	hash, req, client, err := pendingRequest(ctx, deps, p, requestID)
	if err != nil {
		return "", err
	}
	user, err := deps.Users.FindByID(ctx, p.UserID)
	if err != nil {
		return "", err
	}
	now := deps.Clock.Now()
	// The sign-in age is not judged here: the person has a live session. It is judged on every
	// use of the chain (AuthenticateOAuthAccess, RefreshTokens).
	switch domain.OAuthHolderRefusal(user, now, 0) {
	case "":
	case domain.HolderServiceAccount:
		return "", domain.Err(domain.CodeForbidden, "service accounts cannot authorize clients")
	case domain.HolderSuspended:
		return "", domain.Err(domain.CodeForbidden, "access suspended: sign in again")
	default:
		return "", domain.Err(domain.CodeForbidden, "account cannot authorize clients")
	}
	entry := kernel.AuditEntry{
		ActorID: ptr(p.UserID), Action: actionOAuthDeny, Target: ptr(client.ID),
		Meta: map[string]any{"clientId": client.ExternalID(), "clientName": client.Name},
	}
	params := url.Values{}
	var code *OAuthCode
	if allow {
		random, rerr := deps.Random.Base64URL(oauthRandomBytes)
		if rerr != nil {
			return "", rerr
		}
		value := domain.AuthCodePrefix + random
		code = &OAuthCode{
			Hash: deps.Hasher.Hex(value), ClientID: client.ID, UserID: p.UserID, RedirectURI: req.RedirectURI,
			CodeChallenge: req.CodeChallenge, Scope: req.Scope, Resource: req.Resource, ExpiresAt: now.Add(domain.AuthCodeTTL),
		}
		entry.Action = actionOAuthGrant
		params.Set("code", value)
	} else {
		params.Set("error", domain.CodeAccessDenied)
	}
	decided, err := deps.OAuth.Decide(ctx, hash, now, allow, code, []kernel.AuditEntry{entry})
	if err != nil {
		return "", err
	}
	if !decided {
		return "", domain.Err(domain.CodeNotFound, "authorization request not found or expired")
	}
	return authorizationResponse(deps, req.RedirectURI, req.State, params), nil
}

// --- token endpoint ---

// TokenResponse is a successful token response: the pair (handed to the client once), the access
// token's lifetime in seconds and the granted scope.
type TokenResponse struct {
	Access    kernel.Secret
	Refresh   kernel.Secret
	ExpiresIn int
	Scope     string
}

// CodeExchangeInput is a token request with grant_type authorization_code. RedirectURI may be
// empty (PKCE binds the code); when given it must be the one the code was issued for.
type CodeExchangeInput struct {
	ClientID     string
	Code         kernel.Secret
	RedirectURI  string
	CodeVerifier kernel.Secret
	Resource     string
}

// RefreshInput is a token request with grant_type refresh_token. Scope and resource may be empty;
// given, they must be the chain's.
type RefreshInput struct {
	ClientID     string
	RefreshToken kernel.Secret
	Scope        string
	Resource     string
}

// tokenFailure counts a refused token request against ip with TokenEndpointLimiter; past the
// budget the refusal becomes rate_limited with the delay. A failure of the store is not counted.
func tokenFailure(ctx context.Context, deps Deps, ip string, err error) error {
	if err == nil || deps.TokenEndpointLimiter == nil {
		return err
	}
	if _, ok := domain.AsError(err); !ok {
		return err
	}
	allowed, retryAfter, _, lerr := deps.TokenEndpointLimiter.Hit(ctx, ip)
	if lerr != nil {
		return lerr
	}
	if !allowed {
		return limited(deps, kernel.LimiterOAuthToken, retryAfter)
	}
	return err
}

// tokenClient checks the client of a token request: invalid_request without one, invalid_client
// for an unknown one.
func tokenClient(ctx context.Context, deps Deps, clientID string) (*OAuthClient, error) {
	if clientID == "" {
		return nil, domain.Err(domain.CodeInvalidRequest, "client_id is required")
	}
	c, err := storedClient(ctx, deps, clientID)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, domain.Err(domain.CodeInvalidClient, "unknown client")
	}
	return c, nil
}

// revealed is a secret's value, "" when unset.
func revealed(s kernel.Secret) string {
	if !s.IsSet() {
		return ""
	}
	return s.Reveal()
}

// newPair draws an access and a refresh token and their hashes.
func newPair(deps Deps, now time.Time) (TokenPair, error) {
	a, err := deps.Random.Base64URL(oauthRandomBytes)
	if err != nil {
		return TokenPair{}, err
	}
	r, err := deps.Random.Base64URL(oauthRandomBytes)
	if err != nil {
		return TokenPair{}, err
	}
	access, refresh := domain.AccessTokenPrefix+a, domain.RefreshTokenPrefix+r
	return TokenPair{
		Access: kernel.NewSecret(access), Refresh: kernel.NewSecret(refresh),
		AccessHash: deps.Hasher.Hex(access), RefreshHash: deps.Hasher.Hex(refresh),
		AccessExpiresAt: now.Add(domain.AccessTokenTTL),
	}, nil
}

func tokenResponse(p TokenPair, scope string) TokenResponse {
	return TokenResponse{Access: p.Access, Refresh: p.Refresh, ExpiresIn: int(domain.AccessTokenTTL / time.Second), Scope: scope}
}

// ExchangeCode redeems an authorization code for the chain's first token pair. The code is
// one-time whatever the outcome; a code of another client, for another redirect URI, with a wrong
// verifier, expired, used, or of a person since disabled is invalid_grant. Every refusal counts
// against ip (TokenEndpointLimiter).
func ExchangeCode(ctx context.Context, deps Deps, ip string, in CodeExchangeInput) (TokenResponse, error) {
	if !oauthOn(deps) {
		return TokenResponse{}, errOAuthOff()
	}
	out, err := exchangeCode(ctx, deps, in)
	return out, tokenFailure(ctx, deps, ip, err)
}

func exchangeCode(ctx context.Context, deps Deps, in CodeExchangeInput) (TokenResponse, error) {
	client, err := tokenClient(ctx, deps, in.ClientID)
	if err != nil {
		return TokenResponse{}, err
	}
	code, verifier := revealed(in.Code), revealed(in.CodeVerifier)
	if code == "" || verifier == "" {
		return TokenResponse{}, domain.Err(domain.CodeInvalidRequest, "code and code_verifier are required")
	}
	resource := ""
	if in.Resource != "" {
		if resource, err = domain.ResolveResource(in.Resource, deps.OAuthResource); err != nil {
			return TokenResponse{}, err
		}
	}
	invalid := domain.Err(domain.CodeInvalidGrant, "the code is invalid, expired or already used")
	if !domain.LooksLikeOAuthValue(code, domain.AuthCodePrefix) {
		return TokenResponse{}, invalid
	}
	now := deps.Clock.Now()
	var pair TokenPair
	grant, err := deps.OAuth.Redeem(ctx, deps.Hasher.Hex(code), now, func(c OAuthCode) (TokenPair, error) {
		switch {
		case c.ClientID != client.ID:
			return TokenPair{}, domain.Err(domain.CodeInvalidGrant, "the code was issued to another client")
		case in.RedirectURI != "" && in.RedirectURI != c.RedirectURI:
			return TokenPair{}, domain.Err(domain.CodeInvalidGrant, "redirect_uri does not match the authorization request")
		case !domain.VerifyPKCE(c.CodeChallenge, verifier, deps.Hasher.Base64URL):
			return TokenPair{}, domain.Err(domain.CodeInvalidGrant, "code_verifier does not match the code_challenge")
		case resource != "" && resource != c.Resource:
			return TokenPair{}, domain.Err(domain.CodeInvalidTarget, "resource differs from the authorization request")
		}
		p, perr := newPair(deps, now)
		pair = p
		return p, perr
	}, nil)
	if err != nil {
		return TokenResponse{}, err
	}
	if grant == nil {
		return TokenResponse{}, invalid
	}
	return tokenResponse(pair, grant.Scope), nil
}

// RefreshTokens rotates a refresh token: the presented one is spent and a new pair issued. The
// chain's person is judged first, as an sk_ token's owner is (gone, disabled, suspended, last
// sign-in too old): a refusal revokes the chain (oauth.revoke) and is invalid_grant. A token of
// another client is invalid_grant and changes nothing; a replay of a spent token revokes the chain
// (oauth.refresh_reuse); a chain older than OAuthMaxSession is revoked (oauth.revoke, reason
// max_session). Every refusal counts against ip (TokenEndpointLimiter).
func RefreshTokens(ctx context.Context, deps Deps, ip string, in RefreshInput) (TokenResponse, error) {
	if !oauthOn(deps) {
		return TokenResponse{}, errOAuthOff()
	}
	out, err := refreshTokens(ctx, deps, in)
	return out, tokenFailure(ctx, deps, ip, err)
}

func refreshTokens(ctx context.Context, deps Deps, in RefreshInput) (TokenResponse, error) {
	client, err := tokenClient(ctx, deps, in.ClientID)
	if err != nil {
		return TokenResponse{}, err
	}
	token := revealed(in.RefreshToken)
	if token == "" {
		return TokenResponse{}, domain.Err(domain.CodeInvalidRequest, "refresh_token is required")
	}
	if in.Scope != "" {
		if _, err := domain.ResolveScope(in.Scope); err != nil {
			return TokenResponse{}, err
		}
	}
	resource := deps.OAuthResource
	if in.Resource != "" {
		if resource, err = domain.ResolveResource(in.Resource, deps.OAuthResource); err != nil {
			return TokenResponse{}, err
		}
	}
	invalid := domain.Err(domain.CodeInvalidGrant, "the refresh token is invalid, revoked or already used")
	if !domain.LooksLikeOAuthValue(token, domain.RefreshTokenPrefix) {
		return TokenResponse{}, invalid
	}
	hash := deps.Hasher.Hex(token)
	now := deps.Clock.Now()

	// A first pass reads the row and writes nothing (RefreshRevoked), so the person is judged with
	// no lock held; the second pass judges the row afresh.
	var row *RefreshRow
	if _, err := deps.OAuth.Refresh(ctx, hash, now, func(r RefreshRow) domain.RefreshVerdict {
		row = &r
		return domain.RefreshRevoked
	}, nil, nil); err != nil {
		return TokenResponse{}, err
	}
	if row == nil || row.ClientID != client.ID || row.RevokedAt != nil || row.Resource != resource {
		return TokenResponse{}, invalid
	}
	user, err := deps.Users.FindByID(ctx, row.UserID)
	if err != nil {
		return TokenResponse{}, err
	}
	if reason := domain.OAuthHolderRefusal(user, now, deps.MaxLoginAge); reason != "" {
		if _, err := deps.OAuth.RevokeGrant(ctx, row.UserID, row.GrantID, []kernel.AuditEntry{
			chainAudit(actionOAuthRevoke, row.GrantID, client.ExternalID(), row.UserID, reason),
		}); err != nil {
			return TokenResponse{}, err
		}
		return TokenResponse{}, invalid
	}

	out, err := deps.OAuth.Refresh(ctx, hash, now, func(r RefreshRow) domain.RefreshVerdict {
		if r.ClientID != client.ID {
			return domain.RefreshRevoked
		}
		return domain.JudgeRefresh(domain.RefreshState{
			UsedAt: r.UsedAt, RevokedAt: r.RevokedAt, ChainStartedAt: r.StartedAt, MaxSession: deps.OAuthMaxSession,
		}, now)
	}, func() (TokenPair, error) {
		return newPair(deps, now)
	}, func(o RefreshOutcome) []kernel.AuditEntry {
		switch o.Verdict {
		// The judge refuses another client's token, so the chain is the client's: name it as it named itself.
		case domain.RefreshReused:
			return []kernel.AuditEntry{chainAudit(actionOAuthRefreshReuse, o.Grant.ID, client.ExternalID(), o.Grant.UserID, "")}
		case domain.RefreshChainTooOld:
			return []kernel.AuditEntry{chainAudit(actionOAuthRevoke, o.Grant.ID, client.ExternalID(), o.Grant.UserID, revokeReasonMaxSession)}
		}
		return nil
	})
	if err != nil {
		return TokenResponse{}, err
	}
	if out.Verdict != domain.RefreshRotate || out.Pair == nil {
		return TokenResponse{}, invalid
	}
	return tokenResponse(*out.Pair, out.Grant.Scope), nil
}

// chainAudit is a record about a chain that nobody signed in did: no actor, the chain as target,
// the client and the person in meta, and the reason when there is one.
func chainAudit(action, grantID, clientID, userID, reason string) kernel.AuditEntry {
	meta := map[string]any{"clientId": clientID, "userId": userID}
	if reason != "" {
		meta["reason"] = reason
	}
	return kernel.AuditEntry{Action: action, Target: ptr(grantID), Meta: meta}
}

// --- /mcp ---

// AuthenticateOAuthAccess checks an oat_ access token presented on /mcp by ip: known, its chain
// live, unexpired, issued for this gateway's resource, and its person judged as an sk_ token's
// owner (gone or disabled: the generic refusal; suspended or last sign-in too old: the refusal
// with its description). Every failure goes through the sk_ limiter (rejectBearer). The principal
// is the person's, Via ViaOAuth, TokenID the chain's id. The chain's age is not judged here (the
// row carries no start): an access token lives an hour, and the chain is refused at its next
// refresh.
func AuthenticateOAuthAccess(ctx context.Context, deps Deps, token, ip string) (domain.Principal, error) {
	reject := func(challenge string) (domain.Principal, error) {
		return domain.Principal{}, rejectBearer(ctx, deps, ip, challenge)
	}
	if !oauthOn(deps) || !domain.LooksLikeOAuthValue(token, domain.AccessTokenPrefix) {
		return reject("")
	}
	row, err := deps.OAuth.FindAccess(ctx, deps.Hasher.Hex(token))
	if err != nil {
		return domain.Principal{}, err
	}
	if row == nil || row.GrantRevoked || row.Resource != deps.OAuthResource {
		return reject("")
	}
	now := deps.Clock.Now()
	// A chain past the maximum session is over even while its last access token lives: the
	// person's list no longer shows it, so nothing it issued may still work.
	if !now.Before(row.ExpiresAt) || domain.ChainTooOld(row.StartedAt, now, deps.OAuthMaxSession) {
		return reject(domain.RejectText(domain.RejectExpired, deps.TokensURL))
	}
	user, err := deps.Users.FindByID(ctx, row.UserID)
	if err != nil {
		return domain.Principal{}, err
	}
	switch domain.OAuthHolderRefusal(user, now, deps.MaxLoginAge) {
	case "":
		p := deps.principalOf(*user, domain.ViaOAuth, row.GrantID)
		p.Client = &domain.MCPClient{ID: row.ClientID, Name: row.ClientName}
		return p, nil
	case domain.HolderSuspended:
		return reject(domain.RejectText(domain.RejectSuspended, deps.TokensURL))
	case domain.HolderLoginTooOld:
		return reject(domain.RejectText(domain.RejectLoginTooOld, deps.TokensURL))
	default:
		return reject("")
	}
}

// --- revocation and the person's list ---

// RevokeOAuthToken revokes the chain of an access or refresh token on its client's request (RFC
// 7009): an unknown token, another client's or an already revoked chain answers nil and writes
// nothing. A request without a client_id is invalid_request: a public client identifies itself
// (RFC 7009 section 2.1 with RFC 6749 section 2.3). Audited as oauth.revoke (no actor, reason client).
func RevokeOAuthToken(ctx context.Context, deps Deps, token, clientID string) error {
	if !oauthOn(deps) {
		return errOAuthOff()
	}
	if token == "" {
		return domain.Err(domain.CodeInvalidRequest, "token is required")
	}
	if clientID == "" {
		return domain.Err(domain.CodeInvalidRequest, "client_id is required")
	}
	if !domain.LooksLikeOAuthValue(token, domain.AccessTokenPrefix) && !domain.LooksLikeOAuthValue(token, domain.RefreshTokenPrefix) {
		return nil
	}
	// The chain is matched by the stored client's id; an unknown client_id revokes nothing.
	client, err := storedClient(ctx, deps, clientID)
	if err != nil || client == nil {
		return err
	}
	return deps.OAuth.RevokeByToken(ctx, deps.Hasher.Hex(token), client.ID, func(g OAuthGrant) []kernel.AuditEntry {
		return []kernel.AuditEntry{chainAudit(actionOAuthRevoke, g.ID, client.ExternalID(), g.UserID, revokeReasonClient)}
	})
}

// ListOAuthGrants lists the person's live chains (the clients they allowed), newest first; never nil.
func ListOAuthGrants(ctx context.Context, deps Deps, p domain.Principal) ([]GrantSummary, error) {
	if !oauthOn(deps) {
		return nil, errOAuthOff()
	}
	gs, err := deps.OAuth.ListGrants(ctx, p.UserID, deps.Clock.Now(), deps.OAuthMaxSession)
	if err != nil {
		return nil, err
	}
	if gs == nil {
		gs = []GrantSummary{}
	}
	return gs, nil
}

// RevokeOAuthGrant revokes one of the person's own live chains (oauth.revoke, reason user);
// another person's, an unknown or a revoked one is not_found.
func RevokeOAuthGrant(ctx context.Context, deps Deps, p domain.Principal, grantID string) error {
	if !oauthOn(deps) {
		return errOAuthOff()
	}
	revoked, err := deps.OAuth.RevokeGrant(ctx, p.UserID, grantID, []kernel.AuditEntry{{
		ActorID: ptr(p.UserID), Action: actionOAuthRevoke, Target: ptr(grantID),
		Meta: map[string]any{"reason": revokeReasonUser},
	}})
	if err != nil {
		return err
	}
	if !revoked {
		return domain.Err(domain.CodeNotFound, "grant not found")
	}
	return nil
}
