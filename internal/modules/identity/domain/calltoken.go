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
	// EcosystemThresholdRetention is how long an active agent's threshold is kept: well past the
	// longest a token issued before it can still be accepted (lifetime plus leeway).
	EcosystemThresholdRetention = 2 * (CallTokenMaxLifetime + CallTokenLeeway)
	// CallTokenJTIMax is the longest jti, in bytes.
	CallTokenJTIMax = 128

	// jktLen is the length of a base64url SHA-256 JWK thumbprint without padding.
	jktLen = 43
)

// CallTokenClaims are the claims of a call token whose signature has been verified.
type CallTokenClaims struct {
	Issuer, Subject, ClientID, JTI, KeyThumbprint string
	Audience                                      []string
	// Scope and Groups are the token's claims as issued: CallTokenSections and
	// CallTokenEcosystemGroups read them.
	Scope               string
	Groups              []string
	IssuedAt, ExpiresAt time.Time
}

// CallTokenSub checks the claims the signature does not (D-8 items 7-11) and returns the sub of
// the bound service account, svc-agent-<sub>. Any failure is ("", false); the caller refuses
// with the generic invalid token. now is the server clock. The issuer and audience are
// configuration and checked by the adapter; expiry is CallTokenExpired.
func CallTokenSub(c CallTokenClaims, now time.Time) (sub string, ok bool) {
	switch {
	case !isCanonicalUUID(c.Subject),
		c.ClientID != c.Subject,
		!isJTI(c.JTI),
		// Only an agent with a key pair has a cnf.
		c.KeyThumbprint != "" && !isThumbprint(c.KeyThumbprint),
		c.IssuedAt.After(now.Add(CallTokenLeeway)),
		!c.ExpiresAt.After(c.IssuedAt),
		c.ExpiresAt.Sub(c.IssuedAt) > CallTokenMaxLifetime:
		return "", false
	}
	return CallTokenSubPrefix + c.Subject, true
}

// CallTokenID identifies the credential behind a call token: the agent's key (cnf.jkt), which
// stays the same from one token to the next, or the jti of a token without cnf.
func CallTokenID(c CallTokenClaims) string {
	if c.KeyThumbprint != "" {
		return c.KeyThumbprint
	}
	return c.JTI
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

// isJTI is true for 1 to CallTokenJTIMax visible ASCII bytes: a jti may end up in the logs.
func isJTI(s string) bool {
	if s == "" || len(s) > CallTokenJTIMax {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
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
