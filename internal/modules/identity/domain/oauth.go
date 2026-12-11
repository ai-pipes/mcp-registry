package domain

import (
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// Constants of the OAuth 2.1 flow in which the gateway is the authorization server of its own /mcp.
const (
	// OAuthScope is the only scope: access to /mcp.
	OAuthScope = "mcp"

	AccessTokenTTL  = time.Hour
	AuthCodeTTL     = 60 * time.Second
	AuthRequestTTL  = 10 * time.Minute
	UnusedClientTTL = 24 * time.Hour

	AccessTokenPrefix  = "oat_"
	RefreshTokenPrefix = "ort_"
	AuthCodePrefix     = "oac_"
)

const (
	maxRedirectURILen   = 2000 // bytes
	maxRedirectURIs     = 10
	maxClientNameLen    = 100
	defaultClientName   = "MCP client"
	appTypeNative       = "native"
	appTypeWeb          = "web"
	pkceVerifierMinLen  = 43
	pkceVerifierMaxLen  = 128
	maxClientURILen     = 2000 // bytes
	grantAuthCode       = "authorization_code"
	grantRefreshToken   = "refresh_token"
	responseTypeCode    = "code"
	authMethodNone      = "none"
	redirectInvalidText = "redirect_uri must be an https URL or a loopback http URL without a fragment or credentials"
)

// parseRedirect parses a redirect URI and reports whether it is a loopback http one (RFC 8252
// section 7.3: 127.0.0.1, [::1], localhost). It returns false for a URI that may not be used at all.
func parseRedirect(raw string) (u *url.URL, loopback, ok bool) {
	if raw == "" || len(raw) > maxRedirectURILen || strings.Contains(raw, "#") {
		return nil, false, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || u.Host == "" || u.Hostname() == "" {
		return nil, false, false
	}
	switch u.Scheme {
	case "https":
		return u, false, true
	case "http":
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "::1", "localhost":
			return u, true, true
		}
	}
	return nil, false, false
}

// ValidateRedirectURI accepts an https URL or a loopback http URL (RFC 8252), without a fragment or
// userinfo and at most 2000 bytes. Custom schemes are refused.
func ValidateRedirectURI(raw string) error {
	if _, _, ok := parseRedirect(raw); !ok {
		return Err(CodeInvalidRedirectURI, redirectInvalidText)
	}
	return nil
}

// RedirectMatches judges a presented redirect_uri against a registered one: exact, except that for a
// loopback address only the port may differ (host, scheme, path and query must match).
func RedirectMatches(registered, presented string) bool {
	r, rLoop, ok := parseRedirect(registered)
	if !ok {
		return false
	}
	p, pLoop, ok := parseRedirect(presented)
	if !ok || rLoop != pLoop {
		return false
	}
	if r.Scheme != p.Scheme || !strings.EqualFold(r.Hostname(), p.Hostname()) ||
		r.EscapedPath() != p.EscapedPath() || r.RawQuery != p.RawQuery || r.ForceQuery != p.ForceQuery {
		return false
	}
	return rLoop || r.Port() == p.Port()
}

// ClientRegistration is the validated metadata of a dynamically registered client (RFC 7591).
type ClientRegistration struct {
	Name            string
	RedirectURIs    []string
	ClientURI       string
	ApplicationType string
}

// NewClientRegistration validates what a client sent to the registration endpoint. An empty
// application type is native; an empty name becomes "MCP client".
func NewClientRegistration(name string, redirects []string, clientURI, applicationType string) (ClientRegistration, error) {
	name, err := clientName(name, defaultClientName)
	if err != nil {
		return ClientRegistration{}, err
	}
	switch applicationType {
	case "":
		applicationType = appTypeNative
	case appTypeNative, appTypeWeb:
	default:
		return ClientRegistration{}, Err(CodeInvalidClientMetadata, "application_type must be native or web")
	}
	if len(redirects) < 1 || len(redirects) > maxRedirectURIs {
		return ClientRegistration{}, Err(CodeInvalidRedirectURI, "redirect_uris must hold from 1 to 10 addresses")
	}
	for _, r := range redirects {
		if err := ValidateRedirectURI(r); err != nil {
			return ClientRegistration{}, err
		}
	}
	clientURI, err = validClientURI(clientURI)
	if err != nil {
		return ClientRegistration{}, err
	}
	return ClientRegistration{
		Name:            name,
		RedirectURIs:    slices.Clone(redirects),
		ClientURI:       clientURI,
		ApplicationType: applicationType,
	}, nil
}

// clientName is a client's name JS-trimmed, fallback when blank ("" refuses a blank one), at most
// 100 characters.
func clientName(name, fallback string) (string, error) {
	name = kernel.JSTrim(name)
	if name == "" {
		name = fallback
	}
	if name == "" || utf8.RuneCountInString(name) > maxClientNameLen {
		return "", Err(CodeInvalidClientMetadata, "client_name must be at most 100 characters")
	}
	return name, nil
}

// validClientURI is a client's home page JS-trimmed ("" when none): it is rendered as a link on the
// consent page, so only an https URL without credentials or a fragment, at most 2000 bytes.
func validClientURI(clientURI string) (string, error) {
	clientURI = kernel.JSTrim(clientURI)
	if clientURI != "" {
		if u, _, ok := parseRedirect(clientURI); !ok || u.Scheme != "https" || len(clientURI) > maxClientURILen {
			return "", Err(CodeInvalidClientMetadata, "client_uri must be an https URL without credentials or a fragment")
		}
	}
	return clientURI, nil
}

// ValidateRegistrationMethods refuses the registration metadata the gateway does not support: grant
// types other than authorization_code and refresh_token, response types other than code, and a
// token endpoint authentication method other than none. Omitted values are accepted.
func ValidateRegistrationMethods(grantTypes, responseTypes []string, authMethod string) error {
	for _, g := range grantTypes {
		if g != grantAuthCode && g != grantRefreshToken {
			return Err(CodeInvalidClientMetadata, "grant_types may only be authorization_code and refresh_token")
		}
	}
	for _, r := range responseTypes {
		if r != responseTypeCode {
			return Err(CodeInvalidClientMetadata, "response_types may only be code")
		}
	}
	if authMethod != "" && authMethod != authMethodNone {
		return Err(CodeInvalidClientMetadata, "token_endpoint_auth_method may only be none")
	}
	return nil
}

// ResolveScope returns the granted scope: empty or "mcp" is "mcp", anything else is invalid_scope.
func ResolveScope(requested string) (string, error) {
	if requested == "" || requested == OAuthScope {
		return OAuthScope, nil
	}
	return "", Err(CodeInvalidScope, "scope must be mcp")
}

// ResolveResource returns the audience (RFC 8707): empty is the gateway's own resource, and the own
// resource with one trailing slash is accepted as the own one; anything else is invalid_target.
func ResolveResource(requested, own string) (string, error) {
	if requested == "" || requested == own || requested == own+"/" {
		return own, nil
	}
	return "", Err(CodeInvalidTarget, "resource does not name this server")
}

// VerifyPKCE checks a PKCE verifier (RFC 7636): 43 to 128 characters of the unreserved alphabet whose
// S256 transform, given by s256, equals the challenge.
func VerifyPKCE(challenge, verifier string, s256 func(string) string) bool {
	if challenge == "" || !unreservedOfLength(verifier, pkceVerifierMinLen, pkceVerifierMaxLen) {
		return false
	}
	return s256(verifier) == challenge
}

// RefreshVerdict is the outcome of judging a presented refresh token.
type RefreshVerdict string

// The verdicts of JudgeRefresh. RefreshExpired is reserved for a token with a stored expiry of its own;
// JudgeRefresh never returns it, since a refresh token lives as long as its chain.
const (
	RefreshRotate      RefreshVerdict = "rotate"
	RefreshReused      RefreshVerdict = "reused"
	RefreshExpired     RefreshVerdict = "expired"
	RefreshChainTooOld RefreshVerdict = "chain_too_old"
	RefreshRevoked     RefreshVerdict = "revoked"
)

// RefreshState is what the store knows about a refresh token and its chain.
type RefreshState struct {
	UsedAt         *time.Time
	RevokedAt      *time.Time
	ChainStartedAt time.Time
	MaxSession     time.Duration
}

// ChainTooOld reports whether a chain started at startedAt has outlived the maximum session at now
// (started at or before now - maxSession; never when maxSession <= 0). Its refresh revokes it, its
// access tokens are refused and the person's list leaves it out.
func ChainTooOld(startedAt, now time.Time, maxSession time.Duration) bool {
	return maxSession > 0 && !now.Before(startedAt.Add(maxSession))
}

// JudgeRefresh decides in order: revoked, already used (a replay), the chain older than the maximum
// session (none when MaxSession <= 0), else rotate. A refresh token has no lifetime of its own beyond its chain's.
func JudgeRefresh(t RefreshState, now time.Time) RefreshVerdict {
	switch {
	case t.RevokedAt != nil:
		return RefreshRevoked
	case t.UsedAt != nil:
		return RefreshReused
	case ChainTooOld(t.ChainStartedAt, now, t.MaxSession):
		return RefreshChainTooOld
	}
	return RefreshRotate
}
