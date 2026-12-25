package domain

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The gateway links to an agents registry with one string: the address of the registry's discovery
// document, and in its fragment a one-time code.

// EcosystemContractVersion is the version of the ecosystem contract the gateway speaks.
const EcosystemContractVersion = "1"

const (
	linkStringMax  = 512
	registryURLMax = 2048
	discoveryPath  = "/.well-known/oauth-authorization-server"
)

var linkCodeShape = regexp.MustCompile(`^rlc_[A-Za-z0-9_-]{43}$`)

// LinkString is a parsed link string.
type LinkString struct {
	// DiscoveryURL is the link without its fragment.
	DiscoveryURL string
	// Base is scheme://host[:port] of the link: the address the registry is reached at.
	Base string
	Code kernel.Secret
}

// ParseLinkString reads what an administrator pasted. Every refusal is the same invalid_input, so
// nothing of the value, which holds a code, is repeated.
func ParseLinkString(raw string) (LinkString, *Error) {
	refused := Err(CodeInvalidInput, "link: must be the link string from the agents registry")
	s := kernel.JSTrim(raw)
	if len(s) > linkStringMax {
		return LinkString{}, refused
	}
	address, code, _ := strings.Cut(s, "#")
	u, ok := registryURL(address)
	if !ok || u.EscapedPath() != discoveryPath || !linkCodeShape.MatchString(code) {
		return LinkString{}, refused
	}
	return LinkString{DiscoveryURL: address, Base: u.Scheme + "://" + u.Host, Code: kernel.NewSecret(code)}, nil
}

// registryURL parses an address of the agents registry under the rule of CALL_TOKEN_ISSUER: https,
// or http on a loopback host, without credentials, query or fragment. Only visible ASCII passes.
func registryURL(raw string) (*url.URL, bool) {
	if len(raw) > registryURLMax || strings.ContainsAny(raw, "?#") ||
		strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return nil, false
	}
	loopback := slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, u.Hostname())
	return u, u.Scheme == "https" || u.Scheme == "http" && loopback
}

// RegistryMetadata is what the gateway reads of the registry's discovery document: RFC 8414 and
// the registry's "ecosystem" member.
type RegistryMetadata struct {
	Issuer        string `json:"issuer"`
	TokenEndpoint string `json:"token_endpoint"`
	JWKSURI       string `json:"jwks_uri"`
	Ecosystem     *struct {
		ContractVersion  string `json:"contract_version"`
		LinkEndpoint     string `json:"resource_link_endpoint"`
		SectionsEndpoint string `json:"resource_sections_endpoint"`
		EventsEndpoint   string `json:"resource_events_endpoint"`
		SelfEndpoint     string `json:"resource_link_self_endpoint"`
	} `json:"ecosystem"`
}

// RegistryEndpoints are the registry's addresses as the gateway calls them: the paths of the
// document on the base of the link, which may differ from the public address. Issuer stays as the
// registry says it: it is compared with iss byte for byte.
type RegistryEndpoints struct{ Issuer, Token, JWKS, Link, Sections, Events, Self string }

// EcosystemEndpointsOf checks the discovery document and moves its addresses to base
// (LinkString.Base). Every address must be on the issuer's origin, or the gateway would be told to
// send its requests elsewhere. A refusal names the member, never its value.
func EcosystemEndpointsOf(m RegistryMetadata, base string) (RegistryEndpoints, *Error) {
	refuse := func(what string) (RegistryEndpoints, *Error) {
		return RegistryEndpoints{}, Err(CodeInvalidInput, "link: the discovery document of the agents registry: "+what)
	}
	if m.Ecosystem == nil {
		return refuse("no ecosystem member, the registry does not support linking")
	}
	if m.Ecosystem.ContractVersion != EcosystemContractVersion {
		return refuse("unsupported ecosystem.contract_version")
	}
	issuer, ok := registryURL(m.Issuer)
	if !ok || strings.HasSuffix(m.Issuer, "/") {
		return refuse("issuer must be https (http only on a loopback host) without a trailing slash")
	}
	e := RegistryEndpoints{Issuer: m.Issuer}
	for _, f := range []struct {
		name, value string
		to          *string
	}{
		{"token_endpoint", m.TokenEndpoint, &e.Token},
		{"jwks_uri", m.JWKSURI, &e.JWKS},
		{"ecosystem.resource_link_endpoint", m.Ecosystem.LinkEndpoint, &e.Link},
		{"ecosystem.resource_sections_endpoint", m.Ecosystem.SectionsEndpoint, &e.Sections},
		{"ecosystem.resource_events_endpoint", m.Ecosystem.EventsEndpoint, &e.Events},
		{"ecosystem.resource_link_self_endpoint", m.Ecosystem.SelfEndpoint, &e.Self},
	} {
		u, ok := registryURL(f.value)
		if !ok || u.Scheme != issuer.Scheme || !strings.EqualFold(u.Host, issuer.Host) || u.Path == "" {
			return refuse(f.name + " must be an address on the issuer's origin")
		}
		*f.to = base + u.EscapedPath()
	}
	return e, nil
}
