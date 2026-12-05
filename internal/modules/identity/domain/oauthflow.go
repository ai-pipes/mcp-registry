package domain

import (
	"net/url"
	"strings"
	"time"
)

const (
	pkceMethodS256    = "S256"
	maxClientStateLen = 2000 // bytes
)

// PickRedirect chooses the redirect URI of an authorization request among the client's registered
// ones: the first that RedirectMatches the presented one (returned as presented, so a loopback
// port the client chose is kept), or, when none is presented, the only registered one. ok is false
// when nothing may be used: the caller then must not redirect at all.
func PickRedirect(registered []string, presented string) (string, bool) {
	if presented == "" {
		if len(registered) == 1 {
			return registered[0], true
		}
		return "", false
	}
	for _, r := range registered {
		if RedirectMatches(r, presented) {
			return presented, true
		}
	}
	return "", false
}

// ValidateAuthorizeParams judges what an authorization request asks for once its client and
// redirect URI are known: response_type code only (unsupported_response_type), PKCE S256 with a
// challenge of 43 to 128 unreserved characters, and a state of at most 2000 bytes (invalid_request).
func ValidateAuthorizeParams(responseType, challenge, method, state string) error {
	if responseType != responseTypeCode {
		return Err(CodeUnsupportedResponseType, "response_type must be code")
	}
	if method != pkceMethodS256 || !unreservedOfLength(challenge, pkceVerifierMinLen, pkceVerifierMaxLen) {
		return Err(CodeInvalidRequest, "code_challenge with code_challenge_method S256 is required")
	}
	if len(state) > maxClientStateLen {
		return Err(CodeInvalidRequest, "state must be at most 2000 bytes")
	}
	return nil
}

// unreservedOfLength reports whether s has lo to hi characters, all of the RFC 3986 unreserved set.
func unreservedOfLength(s string, lo, hi int) bool {
	if len(s) < lo || len(s) > hi {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		unreserved := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~'
		if !unreserved {
			return false
		}
	}
	return true
}

// AuthorizationRedirect is the authorization response's address: params appended to the redirect
// URI's own query, which is kept byte for byte (RFC 6749 section 3.1.2).
func AuthorizationRedirect(redirectURI string, params url.Values) string {
	base := strings.TrimSuffix(redirectURI, "?")
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + params.Encode()
}

// Why a person may not hold (refresh or use) an OAuth chain; "" from OAuthHolderRefusal means they may.
const (
	HolderGone           = "gone"
	HolderDisabled       = "disabled"
	HolderSuspended      = "suspended"
	HolderLoginTooOld    = "login_too_old"
	HolderServiceAccount = "service_account"
)

// OAuthHolderRefusal judges the person an OAuth chain belongs to, as an sk_ token's owner is judged:
// gone, disabled, access suspended or last sign-in older than maxLoginAge (0: off). A service
// account never holds a chain (it cannot consent), so one found holding a chain is refused too.
func OAuthHolderRefusal(u *User, now time.Time, maxLoginAge time.Duration) string {
	switch {
	case u == nil:
		return HolderGone
	case u.Disabled:
		return HolderDisabled
	case Exempt(*u):
		return HolderServiceAccount
	case IsAccessSuspended(u):
		return HolderSuspended
	case LoginTooOld(u.LastLoginAt, now, maxLoginAge):
		return HolderLoginTooOld
	}
	return ""
}

// LooksLikeOAuthValue reports whether s may be an OAuth token or code of the kind prefix marks
// (AccessTokenPrefix, RefreshTokenPrefix, AuthCodePrefix): it starts with it and is at most
// MaxTokenLength long, so nothing else is looked up.
func LooksLikeOAuthValue(s, prefix string) bool {
	return len(s) <= MaxTokenLength && strings.HasPrefix(s, prefix)
}
