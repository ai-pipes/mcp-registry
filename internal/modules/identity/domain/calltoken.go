package domain

import (
	"slices"
	"strings"
	"time"
)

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

// The sub_profile values of contract v2; a token without one is a v1 agent token.
const (
	SubjectProfileAgent = "ai_agent"
	SubjectProfileUser  = "user"
)

// CallTokenMaxActorDepth is the longest act chain: the issuer's own limit.
const CallTokenMaxActorDepth = 5

// personSubMax is the longest idp.sub, in bytes (OpenID Connect Core).
const personSubMax = 255

// CallTokenActor is one entry of the act claim.
type CallTokenActor struct{ Issuer, Subject, SubjectProfile string }

// CallTokenIdentity is the idp claim: the person at the identity provider.
type CallTokenIdentity struct{ Issuer, Subject string }

// CallTokenMode is who a call token acts as.
type CallTokenMode int

// The modes.
const (
	CallAutonomous CallTokenMode = iota + 1
	CallOnBehalf
)

// CallTokenFault is why claims are not served.
type CallTokenFault int

// The faults.
const (
	FaultNone CallTokenFault = iota
	// FaultClaims is outside the rules: the IP limiter counts it.
	FaultClaims
	// FaultUnsupported is valid in the contract but not served here: the generic invalid token,
	// not counted.
	FaultUnsupported
)

// CallTokenReading is what JudgeCallTokenClaims makes of accepted claims.
type CallTokenReading struct {
	Mode CallTokenMode
	// AgentID is client_id, the presenter.
	AgentID string
	// AccountSub is the sub of the presenter's service account.
	AccountSub string
	// Agents is every agent the feed must judge: AgentID, then the act subjects, each once.
	Agents []string
	// Chain is the act subjects after the presenter, most recent first; nil when there are none.
	Chain []string
	// PersonIssuer and PersonSub are set only for CallOnBehalf.
	PersonIssuer, PersonSub string
	Delegation, Txn         string
}

// CallTokenClaims are the claims of a call token whose signature has been verified.
type CallTokenClaims struct {
	Issuer, Subject, ClientID, JTI, KeyThumbprint string
	Audience                                      []string
	// Scope and Groups are the token's claims as issued: CallTokenSections and
	// CallTokenEcosystemGroups read them.
	Scope               string
	Groups              []string
	IssuedAt, ExpiresAt time.Time
	// The claims of contract v2, all empty in a v1 token.
	SubjectProfile string
	// Act is outermost (the presenter) first; nil without act.
	Act                        []CallTokenActor
	IDP                        *CallTokenIdentity
	Delegation, Txn, ParentJTI string
}

// JudgeCallTokenClaims checks the claims the signature does not (D-8 items 7-11 and contract v2)
// and says who the token acts as. With a fault the reading is empty. now is the server clock. The
// issuer and audience are configuration and checked by the adapter; expiry is CallTokenExpired.
func JudgeCallTokenClaims(c CallTokenClaims, now time.Time) (CallTokenReading, CallTokenFault) {
	switch {
	case !isCanonicalUUID(c.Subject),
		!isCanonicalUUID(c.ClientID),
		!isJTI(c.JTI),
		// Only an agent with a key pair has a cnf.
		c.KeyThumbprint != "" && !isThumbprint(c.KeyThumbprint),
		c.IssuedAt.After(now.Add(CallTokenLeeway)),
		!c.ExpiresAt.After(c.IssuedAt),
		c.ExpiresAt.Sub(c.IssuedAt) > CallTokenMaxLifetime,
		c.Txn != "" && !isTxn(c.Txn),
		c.ParentJTI != "" && !isJTI(c.ParentJTI):
		return CallTokenReading{}, FaultClaims
	}
	r := CallTokenReading{
		AgentID:    c.ClientID,
		AccountSub: CallTokenSubPrefix + c.ClientID,
		Agents:     []string{c.ClientID},
		Txn:        c.Txn,
	}
	switch c.SubjectProfile {
	case "", SubjectProfileAgent:
		if c.ClientID != c.Subject || c.IDP != nil || c.Delegation != "" {
			return CallTokenReading{}, FaultClaims
		}
		// Chains of autonomous agents are in the contract, but not served yet.
		if len(c.Act) > 0 {
			return CallTokenReading{}, FaultUnsupported
		}
		r.Mode = CallAutonomous
	case SubjectProfileUser:
		if !actsFor(c) || c.IDP == nil || c.IDP.Issuer == "" || !isPersonSub(c.IDP.Subject) ||
			!isCanonicalUUID(c.Delegation) {
			return CallTokenReading{}, FaultClaims
		}
		r.Mode = CallOnBehalf
		r.PersonIssuer, r.PersonSub, r.Delegation = c.IDP.Issuer, c.IDP.Subject, c.Delegation
		for _, a := range c.Act[1:] {
			r.Chain = append(r.Chain, a.Subject)
			if !slices.Contains(r.Agents, a.Subject) {
				r.Agents = append(r.Agents, a.Subject)
			}
		}
	default:
		return CallTokenReading{}, FaultUnsupported
	}
	return r, FaultNone
}

// actsFor checks the act chain of a token on behalf of a person: agents of the token's issuer,
// the presenter outermost.
func actsFor(c CallTokenClaims) bool {
	if len(c.Act) == 0 || len(c.Act) > CallTokenMaxActorDepth || c.Act[0].Subject != c.ClientID {
		return false
	}
	for _, a := range c.Act {
		if a.Issuer != c.Issuer || !isCanonicalUUID(a.Subject) || a.SubjectProfile != SubjectProfileAgent {
			return false
		}
	}
	return true
}

// isPersonSub is true for 1 to personSubMax bytes without spaces or control characters.
func isPersonSub(s string) bool {
	if s == "" || len(s) > personSubMax {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x21 {
			return false
		}
	}
	return true
}

// isTxn is true for 32 lower-case hex characters.
func isTxn(s string) bool {
	return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == ""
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
