package domain

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// OAuth Client ID Metadata Documents (MCP 2026-07-28, "Client Registration"; the IETF draft
// draft-ietf-oauth-client-id-metadata-document-00): a client may use an https URL as its client_id,
// and the gateway reads the client's metadata from the document at that URL.

// ClientIDKind is what a presented client_id names.
type ClientIDKind int

// The kinds of ClassifyClientID.
const (
	ClientIDUnknown ClientIDKind = iota
	// ClientIDRegistered is the id of a dynamically registered client (a UUID).
	ClientIDRegistered
	// ClientIDMetadataURL is the URL of a client ID metadata document.
	ClientIDMetadataURL
)

const (
	maxClientIDURLLen = 2000 // bytes
	// MetadataValidity is the longest a stored document serves, a failed re-fetch included: past
	// fetched_at + MetadataValidity the client is unknown until a fetch succeeds.
	MetadataValidity      = 24 * time.Hour
	metadataMaxAgeFloor   = 5 * time.Minute
	metadataMaxAgeDefault = time.Hour
	metadataPrefix        = "client metadata document: "
)

// registeredClientID is the loose 8-4-4-4-12 shape the store reads as a registered client's id.
var registeredClientID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ClassifyClientID judges a presented client_id: a UUID is a registered client; an https URL with a
// path, no fragment, no userinfo, no "." or ".." path segment and at most 2000 bytes is a metadata
// document's URL (draft section 3; a query and a port are allowed); anything else is unknown.
func ClassifyClientID(raw string) ClientIDKind {
	if registeredClientID.MatchString(raw) {
		return ClientIDRegistered
	}
	if _, ok := metadataURL(raw); ok {
		return ClientIDMetadataURL
	}
	return ClientIDUnknown
}

func metadataURL(raw string) (*url.URL, bool) {
	if raw == "" || len(raw) > maxClientIDURLLen || strings.Contains(raw, "#") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Hostname() == "" || u.Path == "" {
		return nil, false
	}
	// A host that is not ASCII (u.Host is decoded, so %D0%B0 counts too) could imitate another one on
	// the consent page while the fetch goes to its punycode name: refused. Punycode (xn--) is ASCII
	// and shown as written.
	if !isASCII(u.Host) {
		return nil, false
	}
	// u.Path is decoded, so %2e%2e is seen as "..".
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return nil, false
		}
	}
	return u, true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// MetadataClientHost is the host (and port, as written) of a metadata document's URL: the consent
// page names it. "" for any other client_id.
func MetadataClientHost(clientID string) string {
	if u, ok := metadataURL(clientID); ok {
		return u.Host
	}
	return ""
}

// IsLoopbackRedirect reports whether a redirect URI is a loopback http one (RFC 8252).
func IsLoopbackRedirect(raw string) bool {
	_, loopback, ok := parseRedirect(raw)
	return ok && loopback
}

func metadataErr(reason string) *Error { return Err(CodeInvalidClient, metadataPrefix+reason) }

// effectivePort is the URL's port, 443 for an https URL without one.
func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return "443"
}

// clientMetadataDocument holds each key raw, so a value of the wrong type is a refusal rather
// than a zero value.
type clientMetadataDocument struct {
	ClientID                *json.RawMessage `json:"client_id"`
	ClientName              *json.RawMessage `json:"client_name"`
	RedirectURIs            *json.RawMessage `json:"redirect_uris"`
	ClientURI               *json.RawMessage `json:"client_uri"`
	TokenEndpointAuthMethod *json.RawMessage `json:"token_endpoint_auth_method"`
	GrantTypes              *json.RawMessage `json:"grant_types"`
	ResponseTypes           *json.RawMessage `json:"response_types"`
	ClientSecret            *json.RawMessage `json:"client_secret"`
	ClientSecretExpiresAt   *json.RawMessage `json:"client_secret_expires_at"`
}

func rawString(m *json.RawMessage) (string, bool) {
	var s string
	if m == nil || json.Unmarshal(*m, &s) != nil {
		return "", false
	}
	return s, true
}

func rawStrings(m *json.RawMessage) ([]string, bool) {
	var s []string
	if m == nil || json.Unmarshal(*m, &s) != nil || s == nil {
		return nil, false
	}
	return s, true
}

// NewClientMetadata validates a fetched document for the metadata URL clientID (draft section 4.1
// and the MCP specification's requirements): a JSON object whose client_id equals the URL byte for
// byte (simple string comparison, RFC 3986 section 6.2.1), a client_name, 1..10 redirect_uris each
// a loopback http URL (any port) or an https URL on the client_id's host and effective port; when
// present token_endpoint_auth_method none, grant_types within authorization_code and refresh_token,
// response_types exactly [code], client_uri https; no client_secret. logo_uri and unknown keys are
// ignored. Every refusal is invalid_client.
func NewClientMetadata(clientID string, body []byte) (ClientRegistration, error) {
	id, ok := metadataURL(clientID)
	if !ok {
		return ClientRegistration{}, metadataErr("client_id is not a metadata document URL")
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ClientRegistration{}, metadataErr("not a JSON object")
	}
	var doc clientMetadataDocument
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&doc); err != nil || dec.More() {
		return ClientRegistration{}, metadataErr("not a JSON object")
	}
	if s, ok := rawString(doc.ClientID); !ok || s != clientID {
		return ClientRegistration{}, metadataErr("client_id does not match the document URL")
	}
	if doc.ClientSecret != nil || doc.ClientSecretExpiresAt != nil {
		return ClientRegistration{}, metadataErr("client_secret must not be used")
	}
	var authMethod string
	if doc.TokenEndpointAuthMethod != nil {
		s, ok := rawString(doc.TokenEndpointAuthMethod)
		if !ok || s != authMethodNone {
			return ClientRegistration{}, metadataErr("token_endpoint_auth_method may only be none")
		}
		authMethod = s
	}
	var grants []string
	if doc.GrantTypes != nil {
		if grants, ok = rawStrings(doc.GrantTypes); !ok {
			return ClientRegistration{}, metadataErr("grant_types must be a list of strings")
		}
	}
	if doc.ResponseTypes != nil {
		rt, ok := rawStrings(doc.ResponseTypes)
		if !ok || len(rt) != 1 || rt[0] != responseTypeCode {
			return ClientRegistration{}, metadataErr("response_types may only be [code]")
		}
	}
	if err := ValidateRegistrationMethods(grants, nil, authMethod); err != nil {
		return ClientRegistration{}, metadataErr("grant_types may only be authorization_code and refresh_token")
	}
	name, ok := rawString(doc.ClientName)
	if !ok {
		return ClientRegistration{}, metadataErr("client_name is required")
	}
	name, err := clientName(name, "")
	if err != nil {
		return ClientRegistration{}, metadataErr("client_name must hold 1 to 100 characters")
	}
	redirects, ok := rawStrings(doc.RedirectURIs)
	if !ok || len(redirects) < 1 || len(redirects) > maxRedirectURIs {
		return ClientRegistration{}, metadataErr("redirect_uris must hold from 1 to 10 addresses")
	}
	for _, r := range redirects {
		u, loopback, ok := parseRedirect(r)
		if !ok {
			return ClientRegistration{}, metadataErr(redirectInvalidText)
		}
		if !loopback && (!strings.EqualFold(u.Hostname(), id.Hostname()) || effectivePort(u) != effectivePort(id)) {
			return ClientRegistration{}, metadataErr("redirect_uris must be loopback or on the client_id's host")
		}
	}
	clientURI := ""
	if doc.ClientURI != nil {
		s, ok := rawString(doc.ClientURI)
		if !ok {
			return ClientRegistration{}, metadataErr("client_uri must be an https URL")
		}
		if clientURI, err = validClientURI(s); err != nil {
			return ClientRegistration{}, metadataErr("client_uri must be an https URL without credentials or a fragment")
		}
	}
	return ClientRegistration{Name: name, RedirectURIs: redirects, ClientURI: clientURI, ApplicationType: appTypeNative}, nil
}

// MetadataMaxAge is how long a fetched document stays fresh, from its Cache-Control header: no-store
// or no-cache is 5 minutes; a max-age (seconds, directive names in any case) is clamped to 5
// minutes..24 hours; no header or no readable max-age is 1 hour (draft section 4.4 lets the
// authorization server bound the lifetime).
func MetadataMaxAge(cacheControl string) time.Duration {
	maxAge, found := time.Duration(0), false
	for _, d := range strings.Split(cacheControl, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), "=")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "no-store", "no-cache":
			return metadataMaxAgeFloor
		case "max-age":
			if found {
				continue
			}
			v := strings.Trim(strings.TrimSpace(value), `"`)
			if v == "" || strings.TrimLeft(v, "0123456789") != "" {
				continue
			}
			found = true
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n > int64(MetadataValidity/time.Second) {
				maxAge = MetadataValidity
			} else {
				maxAge = time.Duration(n) * time.Second
			}
		}
	}
	if !found {
		return metadataMaxAgeDefault
	}
	return min(max(maxAge, metadataMaxAgeFloor), MetadataValidity)
}

// MetadataFresh reports whether a document fetched at fetchedAt is still fresh at now.
func MetadataFresh(fetchedAt time.Time, maxAge time.Duration, now time.Time) bool {
	return now.Before(fetchedAt.Add(maxAge))
}

// MetadataUsable reports whether a stored document may still serve at now when a re-fetch failed.
func MetadataUsable(fetchedAt, now time.Time) bool {
	return now.Before(fetchedAt.Add(MetadataValidity))
}
