package http

import (
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// The metadata documents of the gateway as protected resource (RFC 9728) and as authorization
// server (RFC 8414). When PUBLIC_URL has a path, each document's address is built by inserting
// that path after the well-known name (/.well-known/<name><path>), as both RFCs require.

const (
	wellKnownResource = app.WellKnownProtectedResource
	wellKnownAS       = "/.well-known/oauth-authorization-server"
	// resourceName is the human-readable name of the protected resource.
	resourceName = "mcp-registry"
)

// protectedResourceMetadata is the RFC 9728 document. Both of the gateway's documents (the one at
// the root and the one with /mcp) describe the one resource, <PUBLIC_URL>/mcp.
type protectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
	ResourceName           string   `json:"resource_name"`
}

// authorizationServerMetadata is the RFC 8414 document. offline_access is not listed (clients
// would then ask for it) and client ID metadata documents are not offered.
type authorizationServerMetadata struct {
	Issuer                                     string   `json:"issuer"`
	AuthorizationEndpoint                      string   `json:"authorization_endpoint"`
	TokenEndpoint                              string   `json:"token_endpoint"`
	RegistrationEndpoint                       string   `json:"registration_endpoint"`
	RevocationEndpoint                         string   `json:"revocation_endpoint"`
	ResponseTypesSupported                     []string `json:"response_types_supported"`
	GrantTypesSupported                        []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported"`
	TokenEndpointAuthMethodsSupported          []string `json:"token_endpoint_auth_methods_supported"`
	RevocationEndpointAuthMethodsSupported     []string `json:"revocation_endpoint_auth_methods_supported"`
	ScopesSupported                            []string `json:"scopes_supported"`
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported"`
	// ClientIDMetadataDocumentSupported is true with MCP_OAUTH_CIMD on, absent with it off.
	ClientIDMetadataDocumentSupported *bool `json:"client_id_metadata_document_supported,omitempty"`
}

// wellKnownRoutes are the three metadata documents, each with its CORS preflight.
func (h *handlers) wellKnownRoutes() []httpx.Route {
	path := app.IssuerPath(h.d.OAuthIssuer)
	prm := protectedResourceMetadata{
		Resource:               h.d.OAuthResource,
		AuthorizationServers:   []string{h.d.OAuthIssuer},
		ScopesSupported:        []string{domain.OAuthScope},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           resourceName,
	}
	as := authorizationServerMetadata{
		Issuer:                                     h.d.OAuthIssuer,
		AuthorizationEndpoint:                      h.d.OAuthIssuer + "/oauth/authorize",
		TokenEndpoint:                              h.d.OAuthIssuer + "/oauth/token",
		RegistrationEndpoint:                       h.d.OAuthIssuer + "/oauth/register",
		RevocationEndpoint:                         h.d.OAuthIssuer + "/oauth/revoke",
		ResponseTypesSupported:                     []string{"code"},
		GrantTypesSupported:                        []string{grantAuthorizationCode, grantRefreshToken},
		CodeChallengeMethodsSupported:              []string{"S256"},
		TokenEndpointAuthMethodsSupported:          []string{"none"},
		RevocationEndpointAuthMethodsSupported:     []string{"none"},
		ScopesSupported:                            []string{domain.OAuthScope},
		AuthorizationResponseIssParameterSupported: true,
	}
	if h.d.OAuthCIMD {
		supported := true
		as.ClientIDMetadataDocumentSupported = &supported
	}
	document := func(v any) http.Handler {
		return cors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, v) }))
	}
	var routes []httpx.Route
	for _, doc := range []struct {
		path string
		v    any
	}{
		{wellKnownResource + path, prm},
		{app.ResourceMetadataPath(h.d.OAuthIssuer), prm}, // the document /mcp's challenge names
		{wellKnownAS + path, as},
	} {
		routes = append(routes,
			httpx.Route{Method: "GET", Path: doc.path, Handler: document(doc.v)},
			httpx.Route{Method: "OPTIONS", Path: doc.path, Handler: preflight()},
		)
	}
	return routes
}

// cors lets any origin read the answer, without credentials (decision 6): browser clients such as
// the MCP Inspector discover, register and fetch tokens from another origin.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next.ServeHTTP(w, r)
	})
}

// preflight answers a CORS preflight of the routes cors opens: 204, any origin, GET and POST, the
// two request headers a browser client sends.
func preflight() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST")
		h.Set("Access-Control-Allow-Headers", "Content-Type, MCP-Protocol-Version")
		w.WriteHeader(http.StatusNoContent)
	})
}
