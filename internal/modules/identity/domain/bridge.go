package domain

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The bridge is the agent of the agents registry this gateway holds the key of, to call other
// agents on behalf of its people.

// BridgeState is where the bridge's registration stands.
type BridgeState string

// The states of the bridge: pending until the registry's administrator approved the agent.
const (
	BridgePending BridgeState = "pending"
	BridgeActive  BridgeState = "active"
)

// CardStatus is what the registry said about the bridge card last sent; "" means not sent.
type CardStatus string

// The card statuses of the registry's register answer.
const (
	CardPublished CardStatus = "published"
	CardPending   CardStatus = "pending"
	CardRejected  CardStatus = "rejected"
)

// BridgeNeed is one server of the gateway that is an agent: what the bridge card says it requires.
type BridgeNeed struct {
	Server, ServerName, AgentID string
	Skills                      []string
}

// The limits of the registry's manifest; a card beyond one of them loses its whole manifest.
const (
	maxNeedEntries  = 64
	maxNeedPairs    = 256 // distinct (agent, skill) pairs
	maxSkillIDBytes = 128
)

// IsAgentID says whether s is an agent's id as the registry writes it: a canonical lowercase UUID.
func IsAgentID(s string) bool { return isCanonicalUUID(s) }

// NormalizeNeeds returns the needs in the order the card lists them (by agent, then server), with
// sorted skills without duplicates, and refuses what the registry would not accept: it drops the
// whole manifest for one bad entry, and every person's delegation to the bridge with it. A server
// may appear once, so that the order, and with it the card, is always the same. The result is never
// nil and shares nothing with in.
func NormalizeNeeds(in []BridgeNeed) ([]BridgeNeed, *Error) {
	if len(in) > maxNeedEntries {
		return nil, Err(CodeInvalidInput, fmt.Sprintf("at most %d servers can be agents", maxNeedEntries))
	}
	out := make([]BridgeNeed, 0, len(in))
	pairs := map[[2]string]bool{}
	servers := map[string]bool{}
	for _, n := range in {
		if !isCanonicalUUID(n.AgentID) {
			return nil, Err(CodeInvalidInput, "agentId must be a UUID")
		}
		if servers[n.Server] {
			return nil, Err(CodeInvalidInput, "a server can be listed once")
		}
		servers[n.Server] = true
		if len(n.Skills) == 0 {
			return nil, Err(CodeInvalidInput, "a server that is an agent needs at least one skill")
		}
		n.Skills = slices.Clone(n.Skills)
		slices.Sort(n.Skills)
		n.Skills = slices.Compact(n.Skills)
		for _, skill := range n.Skills {
			if len(skill) > maxSkillIDBytes {
				return nil, Err(CodeInvalidInput, fmt.Sprintf("a skill id has at most %d bytes", maxSkillIDBytes))
			}
			if !isScopeToken(skill) {
				return nil, Err(CodeInvalidInput, "a skill id is printable ASCII without spaces, quotes and backslashes")
			}
			pairs[[2]string{n.AgentID, skill}] = true
		}
		out = append(out, n)
	}
	if len(pairs) > maxNeedPairs {
		return nil, Err(CodeInvalidInput, fmt.Sprintf("the agents have at most %d skills together", maxNeedPairs))
	}
	slices.SortFunc(out, func(a, b BridgeNeed) int {
		return cmp.Or(strings.Compare(a.AgentID, b.AgentID), strings.Compare(a.Server, b.Server))
	})
	return out, nil
}

// isScopeToken is the registry's rule for a skill id, which goes into the space-separated scope of
// a token: not empty, bytes 0x21 to 0x7e without '"' and '\' (RFC 6749, 3.3).
func isScopeToken(s string) bool {
	for i := range len(s) {
		if c := s[i]; c < 0x21 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return s != ""
}

// freshSignInSkew is how much earlier than the start of the flow auth_time may be.
const freshSignInSkew = time.Minute

// FreshSignIn says whether a sign-in with this auth_time was made for the flow that started at
// startedAt. A zero authTime passes: some providers send no auth_time, and the registry then counts
// no presence from the ID token. A missing claim must therefore be passed as time.Time{}, not as
// time.Unix(0, 0).
func FreshSignIn(authTime, startedAt time.Time) bool {
	return authTime.IsZero() || !authTime.Before(startedAt.Add(-freshSignInSkew))
}

// SameOrigin says whether candidate is an absolute http(s) URL without userinfo on the scheme and
// host of issuer: only such an address of the registry is shown to people.
func SameOrigin(candidate, issuer string) bool {
	c, err := url.Parse(candidate)
	if err != nil || c.User != nil || c.Host == "" || (c.Scheme != "https" && c.Scheme != "http") {
		return false
	}
	i, err := url.Parse(issuer)
	return err == nil && c.Scheme == i.Scheme && strings.EqualFold(c.Host, i.Host)
}

// DelegationStatePrefix marks the OIDC state of a delegation sign-in. Other states are base64url,
// which has no '.', so the callback can tell them apart.
const DelegationStatePrefix = "dlg."

// IsDelegationState says whether an OIDC state belongs to a delegation sign-in.
func IsDelegationState(state string) bool { return strings.HasPrefix(state, DelegationStatePrefix) }
