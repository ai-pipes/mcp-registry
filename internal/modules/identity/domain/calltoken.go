package domain

import "time"

// A call token is what the agents registry's STS issues an agent to call the gateway. Each agent
// acts as the service account named after its id.
const (
	// CallTokenSubPrefix starts the sub of an agent's service account (ServiceSub of "agent-<id>").
	CallTokenSubPrefix = ServiceSubPrefix + "agent-"
	// CallTokenLeeway is the clock difference with the issuer that is tolerated.
	CallTokenLeeway = 30 * time.Second
	// CallTokenMaxLifetime is the longest exp - iat a call token may have.
	CallTokenMaxLifetime = 60 * time.Minute

	// jktLen is the length of a base64url SHA-256 JWK thumbprint without padding.
	jktLen = 43
)

// CallTokenClaims are the claims of a call token whose signature has been verified.
type CallTokenClaims struct {
	Issuer, Subject, ClientID, JTI, KeyThumbprint string
	Audience                                      []string
	IssuedAt, ExpiresAt                           time.Time
}

// CallTokenSub checks the claims the signature does not (D-8 items 7-11) and returns the sub of
// the bound service account, svc-agent-<sub>. Any failure is ("", false); the caller refuses
// with the generic invalid token. now is the server clock. The issuer and audience are
// configuration and checked by the adapter; expiry is CallTokenExpired.
func CallTokenSub(c CallTokenClaims, now time.Time) (sub string, ok bool) {
	switch {
	case !isCanonicalUUID(c.Subject),
		c.ClientID != c.Subject,
		c.JTI == "",
		!isThumbprint(c.KeyThumbprint),
		c.IssuedAt.After(now.Add(CallTokenLeeway)),
		!c.ExpiresAt.After(c.IssuedAt),
		c.ExpiresAt.Sub(c.IssuedAt) > CallTokenMaxLifetime:
		return "", false
	}
	return CallTokenSubPrefix + c.Subject, true
}

// CallTokenExpired reports whether exp is past now beyond the leeway (the one refusal after the
// signature that the app layer distinguishes for the limiter, D-9).
func CallTokenExpired(c CallTokenClaims, now time.Time) bool {
	return now.Sub(c.ExpiresAt) > CallTokenLeeway
}

// isCanonicalUUID is true for the lower-case 8-4-4-4-12 form only, so one agent has one sub.
func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

// isThumbprint is true for jktLen characters of the base64url alphabet.
func isThumbprint(s string) bool {
	if len(s) != jktLen {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
