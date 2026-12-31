package identity

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// Principal is who is making a request.
type Principal = domain.Principal

// OnBehalf is the agent that acts for a person.
type OnBehalf = domain.OnBehalf

// MCPClient is the OAuth client of a principal.
type MCPClient = domain.MCPClient

// Role is the type of Principal.Role, so another module can read a principal without importing
// identity's domain.
type Role = domain.Role

// Via is the type of Principal.Via: how the principal authenticated.
type Via = domain.Via

// The roles and the ways of authenticating, aliasing the domain's values.
const (
	RoleAdmin  = domain.RoleAdmin
	RoleMember = domain.RoleMember
	ViaSession = domain.ViaSession
	ViaToken   = domain.ViaToken
	ViaOAuth   = domain.ViaOAuth
	// ViaCallToken is an agents registry call token; it opens /mcp only.
	ViaCallToken = domain.ViaCallToken
)

// MaxSessionIDLength is the longest session cookie value looked up; a longer one counts as absent.
const MaxSessionIDLength = 64

// SessionCookieName is the web session cookie's name; identity/http sets and clears it under this
// name and the session guards read only it. With COOKIE_SECURE on it is "__Host-mcp_session": a
// browser accepts such a cookie only from a secure origin with Path=/ and without Domain, so a
// sibling host or a plain-http answer cannot plant one. A browser refuses the prefix on a cookie
// without Secure, so with COOKIE_SECURE off the name stays "mcp_session".
func SessionCookieName(secure bool) string {
	if secure {
		return "__Host-mcp_session"
	}
	return "mcp_session"
}

type principalKey struct{}

// PrincipalOf is the principal RequireSession, RequireBearerToken or RequireSessionOrToken stored
// for the request.
func PrincipalOf(r *http.Request) (Principal, bool) {
	p, ok := r.Context().Value(principalKey{}).(Principal)
	return p, ok
}

// withPrincipal stores p for PrincipalOf and sets the audit context's Via by the way p
// authenticated (session, sk_ or call token, OAuth access token), so the audit records of the request
// say how it came in; the request's access record names the person and the token (httpx.SetLogIdentity:
// the sk_ token's id, the OAuth chain's id for an oat_ token, or the thumbprint of the agent's key
// for a call token).
func withPrincipal(r *http.Request, p Principal) *http.Request {
	httpx.SetLogIdentity(r, p.UserID, p.TokenID)
	ctx := context.WithValue(r.Context(), principalKey{}, p)
	return r.WithContext(kernel.WithAuditVia(ctx, auditVia(p.Via)))
}

// auditVia is the audit context's name of a way of authenticating.
func auditVia(v Via) string {
	switch v {
	case ViaToken, ViaCallToken:
		return kernel.AuditViaToken
	case ViaOAuth:
		return kernel.AuditViaOAuth
	default:
		return kernel.AuditViaSession
	}
}

// Service is identity's public surface for other modules and the composition: the guards of the
// web API and of /mcp, and the admin check. It holds the module's dependencies privately, since
// other modules cannot name identity's app.Deps. Build it once with New and share the instance.
type Service struct {
	d app.Deps
	o Options
}

// Section is one section of this gateway's resource in the agents registry.
type Section = app.Section

// PublishesSections is whether the gateway publishes its sections to the agents registry now: it
// has a resource key there (a link, or CALL_TOKEN_RESOURCE_KEY_FILE).
func (s *Service) PublishesSections(ctx context.Context) (bool, error) {
	if s.d.Sections == nil || s.d.Trust == nil {
		return false, nil
	}
	snap, err := s.d.Trust.Current(ctx)
	return err == nil && snap.Resource != nil, err
}

// callTokensOn is whether a JWT-shaped value is judged as a call token: call tokens are or were
// configured. A trust that cannot be read says so only when it is known to be configured (the
// value then gets the answer that it is unavailable); otherwise the value goes the way of a
// gateway without call tokens.
func (s *Service) callTokensOn(ctx context.Context) bool {
	if s.d.Trust == nil {
		return false
	}
	snap, _ := s.d.Trust.Current(ctx) // the error is AuthenticateCallToken's to answer
	return snap.Configured
}

// PublishSections replaces the resource's sections in the agents registry with exactly these; it
// does nothing while publishing is off.
func (s *Service) PublishSections(ctx context.Context, sections []Section) error {
	return app.PublishSections(ctx, s.d, sections)
}

// PollEcosystemFeed reads the agents registry's events feed once (app.PollEcosystemFeed).
func (s *Service) PollEcosystemFeed(ctx context.Context) error {
	return app.PollEcosystemFeed(ctx, s.d)
}

// SweepEcosystemAgents forgets what the feed said about agents and no longer refuses a token.
func (s *Service) SweepEcosystemAgents(ctx context.Context) error {
	if s.d.EcosystemAgents == nil {
		return nil
	}
	_, err := s.d.EcosystemAgents.Sweep(ctx)
	return err
}

// Options configure the service.
type Options struct {
	// CookieSecure is COOKIE_SECURE: the Secure attribute of the cookies and the session cookie's
	// name (SessionCookieName).
	CookieSecure bool
}

// New builds the service over the module's dependencies. Without a DirectoryMode in d the service
// gets its own, off.
func New(d app.Deps, o Options) *Service {
	if d.DirectoryMode == nil {
		d.DirectoryMode = &app.DirectoryMode{}
	}
	if d.FeedWatch == nil && d.Clock != nil {
		d.FeedWatch = app.NewFeedWatch(d.Clock.Now())
	}
	return &Service{d: d, o: o}
}

// EnableDirectoryMode makes the identity provider the owner of the people it linked through SCIM
// (domain.IDPOwns): their name, email and being enabled follow the directory, their groups and role
// too once the directory has set them (domain.DirectoryOwnsGroups), and the admin's disable becomes
// a block. Off until called; the scim extension calls it while the
// composition builds the modules, before anything serves (the mode is an atomic flag every copy of
// the dependencies shares, so the routes built earlier see it too). It cannot be switched off.
func (s *Service) EnableDirectoryMode() { s.d.DirectoryMode.Enable() }

// DirectoryModeOn is whether EnableDirectoryMode was called.
func (s *Service) DirectoryModeOn() bool { return s.d.DirectoryMode.On() }

// CookieSecure is the COOKIE_SECURE the service was built with; identity/http sets its cookies by
// it, so the setting has one source.
func (s *Service) CookieSecure() bool { return s.o.CookieSecure }

// EventUserDisabled is the outbox event written in the transaction that disables a person;
// payload {userId, by, at} (at in RFC 3339 with nanoseconds, UTC).
const EventUserDisabled = domain.EventUserDisabled

// EventEcosystemLinked is the outbox event written in the transaction that links the gateway to an
// agents registry; payload {resourceId}.
const EventEcosystemLinked = domain.EventEcosystemLinked

// ForgetTrust makes the next judgement read the link to the agents registry again, for a
// subscriber that learnt of a change another process made.
func (s *Service) ForgetTrust() {
	if s.d.Trust != nil {
		s.d.Trust.Invalidate()
	}
}

// EventTypes lists every outbox event type identity emits (domain.EventTypes). The composition
// puts it in the module's Emits, so the worker refuses to start without a handler for each.
func EventTypes() []string { return domain.EventTypes() }

func hasAuthorization(r *http.Request) bool { return len(r.Header.Values("Authorization")) > 0 }

// SessionIDOf is the session cookie's value unless it is absent, empty or longer than
// MaxSessionIDLength (such a value is treated as absent and never looked up). Only the name of the
// service's setting is read: with COOKIE_SECURE on, an "mcp_session" cookie counts as absent.
func (s *Service) SessionIDOf(r *http.Request) (string, bool) {
	c, err := r.Cookie(SessionCookieName(s.o.CookieSecure))
	if err != nil || c.Value == "" || len(c.Value) > MaxSessionIDLength {
		return "", false
	}
	return c.Value, true
}

// SessionPrincipal is the person behind the session cookie, for routes that answer a missing
// session with a redirect rather than 401 (provider callbacks). A request carrying an
// Authorization header gets no principal. err is a store failure, which is not "signed out". The
// person found is named in the request's access record, as by the guards.
func (s *Service) SessionPrincipal(r *http.Request) (Principal, bool, error) {
	if hasAuthorization(r) {
		return Principal{}, false, nil
	}
	id, ok := s.SessionIDOf(r)
	if !ok {
		return Principal{}, false, nil
	}
	p, err := app.AuthenticateSession(r.Context(), s.d, id)
	if err != nil || p == nil {
		return Principal{}, false, err
	}
	httpx.SetLogIdentity(r, p.UserID, p.TokenID)
	return *p, true, nil
}

// RequireSession is the guard of /api/**: the session cookie is the only credential. Any
// Authorization header, an sk_ token in particular, is refused even next to a valid cookie.
func (s *Service) RequireSession() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hasAuthorization(r) {
				httpx.WriteError(w, "unauthenticated", "tokens do not work on the web API")
				return
			}
			p, ok, err := s.SessionPrincipal(r)
			if err != nil {
				httpx.WriteDomainError(w, r, err)
				return
			}
			if !ok {
				httpx.WriteError(w, "unauthenticated", "sign in required")
				return
			}
			next.ServeHTTP(w, withPrincipal(r, p))
		})
	}
}

// RequireAdmin runs after RequireSession: only admins pass, before any body or id is parsed.
func RequireAdmin() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalOf(r)
			if !ok {
				httpx.WriteError(w, "unauthenticated", "sign in required")
				return
			}
			if !domain.IsAdmin(p) {
				httpx.WriteError(w, "forbidden", "admin only")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isJSSpace is JavaScript's \s (what the TypeScript regex's \S excludes).
func isJSSpace(r rune) bool {
	return (unicode.IsSpace(r) && r != '\u0085') || r == 0xFEFF
}

// bearerToken is /^Bearer[ \t]+(\S+)$/i: the scheme in any case, blanks, then one token without
// whitespace and nothing after it.
func bearerToken(header string) (string, bool) {
	const scheme = "bearer"
	if len(header) < len(scheme) || !equalFoldASCII(header[:len(scheme)], scheme) {
		return "", false
	}
	rest := header[len(scheme):]
	i := 0
	for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
		i++
	}
	token := rest[i:]
	if i == 0 || token == "" {
		return "", false
	}
	for _, r := range token {
		if isJSSpace(r) {
			return "", false
		}
	}
	return token, true
}

func equalFoldASCII(a, b string) bool {
	for i := range len(a) {
		c := a[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != b[i] {
			return false
		}
	}
	return true
}

// RequireBearerToken is the guard of /mcp: "Authorization: Bearer <token>" is the only credential,
// the cookie is ignored. An oat_ value is an OAuth access token (app.AuthenticateOAuthAccess), a
// JWT-shaped one (looksLikeJWT) an agents registry call token once those are configured, by the
// variables or a link (app.AuthenticateCallToken), anything else an sk_ token (app.AuthenticateToken); all refuse
// through the one failed-attempts limiter. An unreachable registry is 503
// call_token_issuer_unavailable, without WWW-Authenticate: the token was not judged. A missing or
// malformed header is 401 unauthenticated and is not counted by the limiter; a bad token is 401
// invalid_token. Both carry WWW-Authenticate (see challenge); a refused client address is 429
// rate_limited with one Retry-After and no WWW-Authenticate (decided deviation
// token-429-retry-after). The client address is httpx.ClientIPOf.
func (s *Service) RequireBearerToken() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p, ok := s.authenticateBearer(w, r, true); ok {
				next.ServeHTTP(w, withPrincipal(r, p))
			}
		})
	}
}

// RequireSessionOrToken is the guard of the artifact API, which the CLI reaches with an sk_ token.
// With an Authorization header it authenticates exactly as RequireBearerToken (same limiter,
// answers and WWW-Authenticate; the cookie is then ignored, a refused token never falls back to the
// session), except that an oat_ value and, while call tokens are on, a JWT-shaped one are refused
// with 401 invalid_token: OAuth access tokens and call tokens open /mcp only. Without one it is
// RequireSession. httpx.CSRF exempts such a token from the Origin check only on the same prefixes
// and only without a Cookie header.
func (s *Service) RequireSessionOrToken() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		session := s.RequireSession()(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !hasAuthorization(r) {
				session.ServeHTTP(w, r)
				return
			}
			if p, ok := s.authenticateBearer(w, r, false); ok {
				next.ServeHTTP(w, withPrincipal(r, p))
			}
		})
	}
}

// oauthOnlyAtMCP refuses an OAuth access token outside /mcp.
const oauthOnlyAtMCP = "OAuth access tokens work only at /mcp"

// callTokenOnlyAtMCP refuses a call token outside /mcp.
const callTokenOnlyAtMCP = "call tokens work only at /mcp"

// looksLikeJWT is whether token has the shape of a compact JWS, three parts by two dots, and none of
// the gateway's own prefixes. It only picks the way of checking; the check itself judges the value.
func looksLikeJWT(token string) bool {
	return strings.Count(token, ".") == 2 &&
		!strings.HasPrefix(token, domain.TokenMark) && !strings.HasPrefix(token, domain.AccessTokenPrefix)
}

// authenticateBearer is the bearer half of the guards: the principal of the request's token, or
// false after writing the refusal (see RequireBearerToken). mcpOnly admits the credentials that open
// /mcp only: oat_ values and call tokens.
func (s *Service) authenticateBearer(w http.ResponseWriter, r *http.Request, mcpOnly bool) (Principal, bool) {
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		w.Header().Set("WWW-Authenticate", s.challenge(nil))
		httpx.WriteError(w, "unauthenticated", "bearer token required")
		return Principal{}, false
	}
	authenticate := app.AuthenticateToken
	switch {
	case strings.HasPrefix(token, domain.AccessTokenPrefix):
		if !mcpOnly {
			s.refuseOutsideMCP(w, oauthOnlyAtMCP)
			return Principal{}, false
		}
		authenticate = app.AuthenticateOAuthAccess
	case looksLikeJWT(token) && s.callTokensOn(r.Context()):
		if !mcpOnly {
			s.refuseOutsideMCP(w, callTokenOnlyAtMCP)
			return Principal{}, false
		}
		authenticate = app.AuthenticateCallToken
	}
	p, err := authenticate(r.Context(), s.d, token, httpx.ClientIPOf(r))
	if err != nil {
		de, isDomain := domain.AsError(err)
		switch {
		case !isDomain:
			httpx.WriteDomainError(w, r, err)
		case de.Code == domain.CodeRateLimited:
			w.Header().Set("Retry-After", strconv.Itoa(max(de.RetryAfterSec, 1)))
			httpx.WriteError(w, de.Code, de.Message)
		case de.Code == domain.CodeCallTokenIssuerUnavailable:
			httpx.WriteError(w, de.Code, de.Message)
		default:
			w.Header().Set("WWW-Authenticate", s.challenge(de))
			httpx.WriteError(w, de.Code, de.Message)
		}
		return Principal{}, false
	}
	return p, true
}

// refuseOutsideMCP writes the 401 of a credential that opens /mcp only; it is not counted by the
// limiter.
func (s *Service) refuseOutsideMCP(w http.ResponseWriter, text string) {
	refused := domain.ErrTokenRefused(text)
	w.Header().Set("WWW-Authenticate", s.challenge(refused))
	httpx.WriteError(w, refused.Code, refused.Message)
}

// challenge is /mcp's WWW-Authenticate value; refused is nil when no token was presented.
//
// With MCP_OAUTH=off it is 2.3.0's, byte for byte: the plain "Bearer", or for a refusal that carries
// a description `Bearer error="<code>", error_description="<text>"` (RFC 6750 section 3).
//
// With OAuth on (decided deviation mcp-oauth) it points the client at the protected-resource
// metadata (RFC 9728 section 5.1) in a fixed order: resource_metadata, scope, then for a refused
// token error (always) and error_description (when the refusal carries one):
//
//	Bearer resource_metadata="<url>", scope="mcp"[, error="<code>"[, error_description="<text>"]]
//
// Every value is a quoted-string (RFC 7235): '\' and '"' are escaped.
func (s *Service) challenge(refused *domain.Error) string {
	var params []string
	if s.d.OAuthEnabled {
		params = append(params,
			`resource_metadata="`+quoted(app.ResourceMetadataURL(s.d.OAuthIssuer))+`"`,
			`scope="`+domain.OAuthScope+`"`)
		if refused != nil {
			params = append(params, `error="`+quoted(refused.Code)+`"`)
		}
	}
	if refused != nil && refused.Challenge != "" {
		if !s.d.OAuthEnabled {
			params = append(params, `error="`+quoted(refused.Code)+`"`)
		}
		params = append(params, `error_description="`+quoted(refused.Challenge)+`"`)
	}
	if len(params) == 0 {
		return "Bearer"
	}
	return "Bearer " + strings.Join(params, ", ")
}

// quoted escapes v for a quoted-string (RFC 7235): a backslash before '\' and '"'.
func quoted(v string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) }

// IsUserEnabled reports whether the person exists and is not disabled, as stored now: connections
// asks it right before storing a connection and when it handles identity.user_disabled.
func (s *Service) IsUserEnabled(ctx context.Context, userID string) (bool, error) {
	return app.IsUserEnabled(ctx, s.d, userID)
}

// CountEnabledPeople is the number of enabled people who signed in at least once (service accounts
// left out): the seats the enterprise edition's licence counts.
func (s *Service) CountEnabledPeople(ctx context.Context) (int, error) {
	return app.CountEnabledPeople(ctx, s.d)
}

// ExistingUsers returns the ids that name a stored person or service account (disabled ones
// too), in the order given: the catalog refuses to grant a server to an unknown id. Every id must
// be a UUID (the catalog checks that first).
func (s *Service) ExistingUsers(ctx context.Context, ids []string) ([]string, error) {
	return app.ExistingUsers(ctx, s.d, ids)
}

// UserNames maps the ids that name a stored person or service account (disabled ones too) to their
// names, in one read; unknown ids (and ids that are not UUIDs) are absent.
func (s *Service) UserNames(ctx context.Context, ids []string) (map[string]string, error) {
	return app.UserNames(ctx, s.d, ids)
}

// KindService is the AccessSubject.Kind of a service account.
const KindService = domain.KindService

// AccessSubject is a stored person or service account as access rules see them, with what stops them
// from using their access.
type AccessSubject = app.AccessSubject

// AccessSubjects maps the ids that name a stored person or service account to how access rules see
// them now, for explaining to an administrator who may see what; unknown ids are absent. Admins only
// (forbidden otherwise).
func (s *Service) AccessSubjects(ctx context.Context, by Principal, ids []string) (map[string]AccessSubject, error) {
	return app.AccessSubjects(ctx, s.d, by, ids)
}

// IsUserActiveAdmin reports whether the person is still an enabled admin, for work done on an
// admin's behalf without a session, such as scheduled catalog sync.
func (s *Service) IsUserActiveAdmin(ctx context.Context, userID string) (bool, error) {
	return app.IsUserActiveAdmin(ctx, s.d, userID)
}

// ServiceAccountPrincipal is the principal of an enabled service account (kind service, not
// disabled), for an admin connecting a server on its behalf: connections judges the server by its
// groups. Anything else is a not_found domain error `service account not found`.
func (s *Service) ServiceAccountPrincipal(ctx context.Context, id string) (Principal, error) {
	return app.ServiceAccountPrincipal(ctx, s.d, id)
}

// KnownGroups lists the group names an admin may grant a server to: every local group and every
// group an enabled person or service account has, sorted (at most 1000). Admins only (forbidden
// otherwise).
func (s *Service) KnownGroups(ctx context.Context, p Principal) ([]string, error) {
	return app.KnownGroups(ctx, s.d, p)
}

// DirectoryPerson is a person as an identity provider provisions them through SCIM.
type DirectoryPerson = app.DirectoryPerson

// DirectoryResult is the person ProvisionDirectoryPerson stored and whether it created them.
type DirectoryResult = app.DirectoryResult

// DirectoryGroups is a person's whole set of directory groups.
type DirectoryGroups = app.DirectoryGroups

// DirectoryView is a person as the directory reads them back.
type DirectoryView = app.DirectoryView

// CodeLastAdmin is the code of the refusal of a directory change that would leave no active admin.
const CodeLastAdmin = domain.CodeLastAdmin

// ProvisionDirectoryPerson creates the person with that exact subject, or links the existing one
// (never by email); a service account's subject is refused (service_account).
func (s *Service) ProvisionDirectoryPerson(ctx context.Context, in DirectoryPerson) (DirectoryResult, error) {
	return app.ProvisionDirectoryPerson(ctx, s.d, in)
}

// UpdateDirectoryProfile sets a linked person's name and email (not_found for anyone else).
func (s *Service) UpdateDirectoryProfile(ctx context.Context, userID, name string, email *string) error {
	return app.UpdateDirectoryProfile(ctx, s.d, userID, name, email)
}

// ApplyDirectoryGroups replaces the groups of linked people in one transaction, the role and
// access following the group policy; the whole batch is refused (CodeLastAdmin) when it would leave
// no active admin. A group name with the reserved ar: prefix is left out, refusing nothing.
func (s *Service) ApplyDirectoryGroups(ctx context.Context, batch []DirectoryGroups) error {
	return app.ApplyDirectoryGroups(ctx, s.d, batch)
}

// SetDirectoryActive sets a linked person's directory flag: deactivating disables them (the whole
// disable), activating enables them unless an admin blocked them; refused (CodeLastAdmin) when it
// would leave no active admin.
func (s *Service) SetDirectoryActive(ctx context.Context, userID string, active bool) error {
	return app.SetDirectoryActive(ctx, s.d, userID, active)
}

// DirectoryPersonOf reads a person for the directory (not_found for a service account or an
// unknown id).
func (s *Service) DirectoryPersonOf(ctx context.Context, userID string) (DirectoryView, error) {
	return app.DirectoryPersonOf(ctx, s.d, userID)
}

// DirectoryPeopleOf reads several people for the directory in one read, by user id: service
// accounts and unknown ids are left out.
func (s *Service) DirectoryPeopleOf(ctx context.Context, ids []string) (map[string]DirectoryView, error) {
	return app.DirectoryPeopleOf(ctx, s.d, ids)
}

// DirectoryPersonBySub reads the person with that exact subject; nil when there is none.
func (s *Service) DirectoryPersonBySub(ctx context.Context, sub string) (*DirectoryView, error) {
	return app.DirectoryPersonBySub(ctx, s.d, sub)
}
