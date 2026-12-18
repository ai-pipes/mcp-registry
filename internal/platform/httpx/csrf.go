package httpx

import (
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// OriginOf is the origin of a URL the way browsers write the Origin header (and WHATWG URL's
// origin): lower-case scheme and host, the port only when it is not the scheme's default, no path.
// ok is false for a URL without a scheme or host. CSRF and the /mcp Origin check use it.
func OriginOf(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, true
}

// CSRF requires mutating requests (POST, PUT, PATCH, DELETE) to /api and /api/** to carry an
// Origin header equal to the origin of publicURL (scheme, host, port; PUBLIC_URL may have a path).
// Refusal: 403 csrf. It panics at construction when publicURL is not an absolute URL or a token
// prefix is not a clean absolute path below the root: configuration validates them earlier.
//
// The one exemption is the CLI's credential path: a request at or under one of tokenPrefixes that
// carries exactly one "Authorization: Bearer sk_…" header, no Cookie header and no Origin (a
// foreign Origin is always refused) needs no Origin. A browser cannot send Authorization
// cross-origin without a CORS preflight, which the server never grants, and any cookie brings the
// check back. The path must be under the prefix both as sent (clean, the way the router matches
// it) and decoded and cleaned, so an encoded slash or a dot segment cannot reach another route
// through the exemption. The route's guard still authenticates the token.
func CSRF(publicURL string, tokenPrefixes ...string) Middleware {
	expected, ok := OriginOf(publicURL)
	if !ok {
		panic("httpx.CSRF: the public URL is not an absolute URL")
	}
	for _, p := range tokenPrefixes {
		if !isClean(p) || p == "/" {
			panic("httpx.CSRF: invalid token prefix " + p)
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// An /api request in either form: decoded and cleaned (so //api/x and /x/../api/x are
			// covered) or as sent, which the router matches (so /api/x/..%2F..%2Fy is covered).
			p := path.Clean("/" + r.URL.Path)
			isAPI := underPrefix(p, "/api") || underPrefix(path.Clean("/"+r.URL.EscapedPath()), "/api")
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				origin := r.Header.Get("Origin")
				if isAPI && origin != expected && (origin != "" || !tokenRequest(r, p, tokenPrefixes)) {
					WriteError(w, "csrf", "cross-origin request rejected")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// tokenRequest reports whether r is exempt from the Origin check (see CSRF); cleaned is the
// decoded, cleaned path.
func tokenRequest(r *http.Request, cleaned string, prefixes []string) bool {
	if _, hasCookie := r.Header["Cookie"]; hasCookie || !isSKBearer(r.Header.Values("Authorization")) {
		return false
	}
	raw := r.URL.EscapedPath()
	if !isClean(raw) {
		return false
	}
	for _, prefix := range prefixes {
		if underPrefix(raw, prefix) && underPrefix(cleaned, prefix) {
			return true
		}
	}
	return false
}

// tokenMark starts every API token (identity's domain.TokenMark; platform does not import modules).
const tokenMark = "sk_"

// isSKBearer's grammar must stay a subset of identity's bearerToken (what the guard accepts).
//
// isSKBearer: exactly one header, "Bearer" in any case, blanks, then one sk_ token without
// whitespace and nothing after it (identity's guard parses the same grammar and checks the token).
func isSKBearer(values []string) bool {
	const scheme = "bearer"
	if len(values) != 1 || len(values[0]) < len(scheme) || !strings.EqualFold(values[0][:len(scheme)], scheme) {
		return false
	}
	rest := values[0][len(scheme):]
	token := strings.TrimLeft(rest, " \t")
	if len(token) == len(rest) || !strings.HasPrefix(token, tokenMark) {
		return false
	}
	return !strings.ContainsFunc(token, unicode.IsSpace)
}
