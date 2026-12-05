package app

import (
	"net/url"
	"strings"
)

// WellKnownProtectedResource is the well-known name of the protected-resource metadata (RFC 9728).
const WellKnownProtectedResource = "/.well-known/oauth-protected-resource"

// IssuerPath is the escaped path of the issuer (PUBLIC_URL) without trailing slashes, "" for none.
// The metadata documents insert it after their well-known name (RFC 8414, RFC 9728). It is the
// escaped form because the router matches escaped paths.
func IssuerPath(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.EscapedPath(), "/")
}

// ResourceMetadataPath is the path of the protected-resource metadata of /mcp:
// /.well-known/oauth-protected-resource<issuer path>/mcp.
func ResourceMetadataPath(issuer string) string {
	return WellKnownProtectedResource + IssuerPath(issuer) + "/mcp"
}

// ResourceMetadataURL is the absolute address of that document on the issuer's origin, the
// resource_metadata of /mcp's WWW-Authenticate challenge; "" when the issuer is not a URL.
func ResourceMetadataURL(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + ResourceMetadataPath(issuer)
}
