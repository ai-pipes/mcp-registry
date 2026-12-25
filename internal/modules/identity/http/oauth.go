package http

import (
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
	"github.com/ai-pipes/mcp-registry/internal/platform/logging"
)

// The gateway as OAuth 2.1 authorization server of its own /mcp (MCP_OAUTH=auto): dynamic client
// registration (RFC 7591), the authorization endpoint, the token endpoint, revocation (RFC 7009),
// and the session API of the consent page. The endpoints under /oauth answer in OAuth's own error
// format ({"error","error_description"}, RFC 6749 section 5.2) with Cache-Control: no-store; the
// authorization endpoint never sends the browser to a redirect URI it has not verified. Token,
// code and request values are never logged: the access log records the path only.

const (
	grantAuthorizationCode = "authorization_code"
	grantRefreshToken      = "refresh_token"
	formType               = "application/x-www-form-urlencoded"
	// consentPage and consentErrorPage are the web UI's pages the authorization endpoint sends the
	// browser to (outside /oauth, which is the server's).
	consentPage      = "/consent"
	consentErrorPage = "/consent/error"
	// codeServerError is the OAuth error of an unexpected failure.
	codeServerError = "server_error"
	// maxRequestIDLen bounds the request id the consent API reads (an issued id has 43 characters).
	maxRequestIDLen = 128
)

// oauthRoutes are the authorization server's routes and the session-guarded consent API.
func (h *handlers) oauthRoutes() ([]httpx.Route, []httpx.Prefix) {
	fn := func(f func(http.ResponseWriter, *http.Request)) http.Handler { return http.HandlerFunc(f) }
	routes := h.wellKnownRoutes()
	for _, p := range []struct {
		path string
		f    func(http.ResponseWriter, *http.Request)
	}{
		{"/oauth/register", h.register},
		{"/oauth/token", h.token},
		{"/oauth/revoke", h.revoke},
	} {
		routes = append(routes,
			httpx.Route{Method: "POST", Path: p.path, Handler: cors(fn(p.f))},
			httpx.Route{Method: "OPTIONS", Path: p.path, Handler: preflight()},
		)
	}
	routes = append(routes,
		httpx.Route{Method: "GET", Path: "/oauth/authorize", Handler: fn(h.authorize)},
		// HEAD would otherwise be served by the GET route and store a request nobody decides.
		httpx.Route{Method: "HEAD", Path: "/oauth/authorize", Handler: fn(onlyGET)},
		httpx.Route{Method: "POST", Path: "/api/oauth/authorization", Handler: fn(h.readAuthorization)},
		httpx.Route{Method: "POST", Path: "/api/oauth/authorization/decision", Handler: fn(h.decideAuthorization)},
		httpx.Route{Method: "GET", Path: "/api/oauth/grants", Handler: fn(h.listGrants)},
		httpx.Route{Method: "DELETE", Path: "/api/oauth/grants/{id}", Handler: fn(h.revokeGrant)},
	)
	prefixes := []httpx.Prefix{{Path: "/api/oauth", Middleware: []httpx.Middleware{h.svc.RequireSession()}}}
	return routes, prefixes
}

// --- errors ---

// oauthErrorBody is the error answer of RFC 6749 section 5.2 and RFC 7591 section 3.2.2.
type oauthErrorBody struct {
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

// noStore marks an answer of the OAuth endpoints as never cached (RFC 6749 section 5.1).
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// oauthStatus is the status of an OAuth error: invalid_client 401 (RFC 6749 section 5.2),
// rate_limited 429, a body over the limit 413, everything else 400.
func oauthStatus(code string) int {
	switch code {
	case domain.CodeInvalidClient:
		return http.StatusUnauthorized
	case domain.CodeRateLimited:
		return http.StatusTooManyRequests
	case "limit_exceeded":
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// writeOAuthError answers err in OAuth's format. A refusal keeps its code and message (fixed texts
// that never quote a value) with Retry-After when it has a delay; anything else is logged without
// its text and answered server_error, 500.
func (h *handlers) writeOAuthError(w http.ResponseWriter, r *http.Request, err error) {
	noStore(w)
	de, ok := kernel.AsDomainError(err)
	if !ok && httpx.UnstorableTextError(err) {
		writeJSON(w, http.StatusBadRequest, oauthErrorBody{Error: "invalid_request", Description: httpx.UnstorableText})
		return
	}
	if !ok {
		h.o.Logger.ErrorContext(r.Context(), "unhandled error", "reqId", httpx.RequestIDOf(r), logging.ErrAttr(err))
		writeJSON(w, http.StatusInternalServerError, oauthErrorBody{Error: codeServerError, Description: "Internal error"})
		return
	}
	if e, ok := domain.AsError(err); ok && e.RetryAfterSec > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfterSec))
	}
	writeJSON(w, oauthStatus(de.Code), oauthErrorBody{Error: de.Code, Description: de.Message})
}

// --- registration ---

// registerRequest is the client metadata of RFC 7591 the gateway reads; every other member is
// ignored, as the RFC asks.
type registerRequest struct {
	ClientName              *string  `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	ClientURI               *string  `json:"client_uri"`
	ApplicationType         *string  `json:"application_type"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod *string  `json:"token_endpoint_auth_method"`
}

// registerResponse is the registration answer (RFC 7591 section 3.2.1): the registered metadata.
type registerResponse struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	ClientURI               string   `json:"client_uri,omitempty"`
	ApplicationType         string   `json:"application_type"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// register is POST /oauth/register: a body that is not the expected JSON is
// invalid_client_metadata; the use case counts the address and validates the metadata. 201.
func (h *handlers) register(w http.ResponseWriter, r *http.Request) {
	var body registerRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		if de, ok := kernel.AsDomainError(err); ok && de.Code == "invalid_request" {
			err = domain.Err(domain.CodeInvalidClientMetadata, de.Message)
		}
		h.writeOAuthError(w, r, err)
		return
	}
	c, err := app.RegisterClient(r.Context(), h.d, httpx.ClientIPOf(r), app.RegisterClientInput{
		Name: deref(body.ClientName), RedirectURIs: body.RedirectURIs, ClientURI: deref(body.ClientURI),
		ApplicationType: deref(body.ApplicationType), GrantTypes: body.GrantTypes, ResponseTypes: body.ResponseTypes,
		TokenEndpointAuthMethod: deref(body.TokenEndpointAuthMethod),
	})
	if err != nil {
		h.writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, registerResponse{
		ClientID: c.ClientID, ClientIDIssuedAt: c.IssuedAt.Unix(), ClientName: c.Name, RedirectURIs: c.RedirectURIs,
		ClientURI: c.ClientURI, ApplicationType: c.ApplicationType, GrantTypes: c.GrantTypes,
		ResponseTypes: c.ResponseTypes, TokenEndpointAuthMethod: c.TokenEndpointAuthMethod,
	})
}

// --- authorization ---

// errorPage sends the browser to the web UI's error page with code: the answer to a request whose
// client or redirect URI is not established (never a redirect to the client).
func errorPage(w http.ResponseWriter, code string) {
	redirect(w, consentErrorPage+"?code="+url.QueryEscape(code))
}

// authorize is GET /oauth/authorize: the request is stored and the browser sent to the consent
// page with its id. A query that cannot be read or repeats a parameter (RFC 6749 section 3.1) is
// refused on the error page, as is an unknown client or redirect URI; once both are verified a
// refusal goes back to the client's redirect URI when that is a loopback one, and is shown on the
// error page otherwise (AuthorizeError.RedirectSafe).
func (h *handlers) authorize(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || repeated(q) {
		errorPage(w, domain.CodeInvalidRequest)
		return
	}
	in := app.AuthorizeInput{
		ClientID: q.Get("client_id"), RedirectURI: q.Get("redirect_uri"), ResponseType: q.Get("response_type"),
		CodeChallenge: q.Get("code_challenge"), CodeChallengeMethod: q.Get("code_challenge_method"),
		Scope: q.Get("scope"), Resource: q.Get("resource"), IP: httpx.ClientIPOf(r),
	}
	if q.Has("state") {
		in.State = kernel.NewSecret(q.Get("state"))
	}
	id, err := app.StartAuthorization(r.Context(), h.d, in)
	if err != nil {
		var ae *app.AuthorizeError
		switch {
		case errors.As(err, &ae) && ae.RedirectSafe:
			redirect(w, ae.RedirectTo)
		case errors.As(err, &ae):
			errorPage(w, ae.Code)
		default:
			h.o.Logger.ErrorContext(r.Context(), "unhandled error", "reqId", httpx.RequestIDOf(r), logging.ErrAttr(err))
			errorPage(w, codeServerError)
		}
		return
	}
	redirect(w, consentPage+"?request="+url.QueryEscape(id.Reveal()))
}

// onlyGET refuses a HEAD of the authorization endpoint: 405, Allow: GET, nothing stored.
func onlyGET(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", http.MethodGet)
	w.WriteHeader(http.StatusMethodNotAllowed)
}

// repeated reports whether a parameter of q appears more than once.
func repeated(q url.Values) bool {
	for _, v := range q {
		if len(v) > 1 {
			return true
		}
	}
	return false
}

// --- token and revocation endpoints ---

// readForm reads a form body (RFC 6749 section 3.2): application/x-www-form-urlencoded only, and a
// parameter at most once.
func readForm(r *http.Request) (url.Values, error) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != formType {
		return nil, domain.Err(domain.CodeInvalidRequest, "the body must be "+formType)
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, err
		}
		return nil, domain.Err(domain.CodeInvalidRequest, "the body could not be read")
	}
	v, err := url.ParseQuery(string(raw))
	if err != nil {
		return nil, domain.Err(domain.CodeInvalidRequest, "the body is not a valid form")
	}
	var f httpx.Fields
	for _, k := range slices.Sorted(maps.Keys(v)) {
		f.Check(len(v[k]) == 1, k, "must not be repeated")
	}
	if err := f.Err(); err != nil {
		de, _ := kernel.AsDomainError(err)
		return nil, domain.Err(domain.CodeInvalidRequest, de.Message)
	}
	return v, nil
}

// formError is readForm's refusal as an OAuth error (a body over the limit stays limit_exceeded).
func formError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return kernel.NewDomainError("limit_exceeded", "request body is too large")
	}
	return err
}

// tokenResponseBody is the successful token answer (RFC 6749 section 5.1), filled by Reveal and
// written at once.
type tokenResponseBody struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// token is POST /oauth/token: grant types authorization_code and refresh_token, a public client
// named by client_id. 200 with the pair, never cached.
func (h *handlers) token(w http.ResponseWriter, r *http.Request) {
	v, err := readForm(r)
	if err != nil {
		h.writeOAuthError(w, r, formError(err))
		return
	}
	ip := httpx.ClientIPOf(r)
	var out app.TokenResponse
	switch v.Get("grant_type") {
	case "":
		err = domain.Err(domain.CodeInvalidRequest, "grant_type is required")
	case grantAuthorizationCode:
		out, err = app.ExchangeCode(r.Context(), h.d, ip, app.CodeExchangeInput{
			ClientID: v.Get("client_id"), Code: kernel.NewSecret(v.Get("code")), RedirectURI: v.Get("redirect_uri"),
			CodeVerifier: kernel.NewSecret(v.Get("code_verifier")), Resource: v.Get("resource"),
		})
	case grantRefreshToken:
		out, err = app.RefreshTokens(r.Context(), h.d, ip, app.RefreshInput{
			ClientID: v.Get("client_id"), RefreshToken: kernel.NewSecret(v.Get("refresh_token")),
			Scope: v.Get("scope"), Resource: v.Get("resource"),
		})
	default:
		err = domain.Err(domain.CodeUnsupportedGrantType, "grant_type must be authorization_code or refresh_token")
	}
	if err != nil {
		h.writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, tokenResponseBody{
		AccessToken: out.Access.Reveal(), TokenType: "Bearer", ExpiresIn: out.ExpiresIn,
		RefreshToken: out.Refresh.Reveal(), Scope: out.Scope,
	})
}

// revoke is POST /oauth/revoke (RFC 7009): 200 for any token, known or not, of this client or
// not; a request without a token or a client_id, or with a malformed form, is refused.
func (h *handlers) revoke(w http.ResponseWriter, r *http.Request) {
	v, err := readForm(r)
	if err == nil && v.Get("token") == "" {
		err = domain.Err(domain.CodeInvalidRequest, "token is required")
	}
	if err != nil {
		h.writeOAuthError(w, r, formError(err))
		return
	}
	if err := app.RevokeOAuthToken(r.Context(), h.d, v.Get("token"), v.Get("client_id")); err != nil {
		h.writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusOK)
}

// --- the consent page's API (session) ---

// authorizationView is AuthorizationView of the contracts.
type authorizationView struct {
	ClientName   string  `json:"clientName"`
	ClientURI    *string `json:"clientUri"`
	RedirectHost string  `json:"redirectHost"`
	Scope        string  `json:"scope"`
	// ClientHost is the host of a client known by its metadata document URL; null for a
	// registered client. LoopbackRedirect: the code goes to an app on the person's computer.
	ClientHost       *string `json:"clientHost"`
	LoopbackRedirect bool    `json:"loopbackRedirect"`
}

// authorizationReadRequest is AuthorizationReadRequest of the contracts. The request id is a
// secret (only its SHA-256 is stored): it travels in the body, never in a path or query, which the
// access log and proxies record.
type authorizationReadRequest struct {
	Request *string `json:"request"`
}

// decisionRequest is DecisionRequest of the contracts.
type decisionRequest struct {
	Request *string `json:"request"`
	Allow   *bool   `json:"allow"`
}

// decisionResponse is DecisionResponse of the contracts: where the browser goes next.
type decisionResponse struct {
	RedirectTo string `json:"redirectTo"`
}

// grantSummary is OAuthGrantSummary of the contracts.
type grantSummary struct {
	ID         string  `json:"id"`
	ClientName string  `json:"clientName"`
	ClientURI  *string `json:"clientUri"`
	StartedAt  string  `json:"startedAt"`
	LastUsedAt string  `json:"lastUsedAt"`
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// requestIDOf validates the request id of a consent API body (422 when missing); an id longer than
// any the server issues is the same not_found as an unknown one. ok is false once answered.
func requestIDOf(w http.ResponseWriter, r *http.Request, f *httpx.Fields, raw *string) (kernel.Secret, bool) {
	f.Check(raw != nil && *raw != "", "request", "is required")
	if err := f.Err(); err != nil {
		httpx.WriteDomainError(w, r, err)
		return kernel.Secret{}, false
	}
	id := *raw
	if len(id) > maxRequestIDLen {
		httpx.WriteError(w, domain.CodeNotFound, "authorization request not found or expired")
		return kernel.Secret{}, false
	}
	return kernel.NewSecret(id), true
}

// readAuthorization is POST /api/oauth/authorization {request}: what the consent page shows
// (never cached).
func (h *handlers) readAuthorization(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body authorizationReadRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	id, ok := requestIDOf(w, r, &f, body.Request)
	if !ok {
		return
	}
	v, err := app.ReadAuthorization(r.Context(), h.d, p, id)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, authorizationView{
		ClientName: v.ClientName, ClientURI: nullable(v.ClientURI), RedirectHost: v.RedirectHost, Scope: v.Scope,
		ClientHost: nullable(v.ClientHost), LoopbackRedirect: v.LoopbackRedirect,
	})
}

// decideAuthorization is POST /api/oauth/authorization/decision {request, allow}: the body (422),
// then the decision; the answer carries the client's redirect URI with the code (never cached).
func (h *handlers) decideAuthorization(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body decisionRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var f httpx.Fields
	allow := f.Bool("allow", body.Allow)
	id, ok := requestIDOf(w, r, &f, body.Request)
	if !ok {
		return
	}
	to, err := app.DecideAuthorization(r.Context(), h.d, p, id, allow)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, decisionResponse{RedirectTo: to})
}

// listGrants is GET /api/oauth/grants: the clients the person allowed, newest first.
func (h *handlers) listGrants(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	gs, err := app.ListOAuthGrants(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	out := make([]grantSummary, 0, len(gs))
	for _, g := range gs {
		out = append(out, grantSummary{
			ID: g.ID, ClientName: g.ClientName, ClientURI: nullable(g.ClientURI), StartedAt: iso(g.StartedAt), LastUsedAt: iso(g.LastUsedAt),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// revokeGrant is DELETE /api/oauth/grants/{id}: one of the person's own grants. 204.
func (h *handlers) revokeGrant(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	id, ok := parseID(w, r, "grant")
	if !ok {
		return
	}
	if err := app.RevokeOAuthGrant(r.Context(), h.d, p, id); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	noContent(w)
}
