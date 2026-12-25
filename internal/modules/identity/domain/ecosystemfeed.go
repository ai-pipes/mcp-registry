package domain

import "time"

// The gateway learns from the events feed of the agents registry (the ecosystem) what a call token's
// signature cannot say: its agent was suspended or its access changed after it was issued.

// LinkState is the state of the gateway's link to the agents registry.
type LinkState string

// The states of a link.
const (
	LinkLinking  LinkState = "linking"
	LinkLinked   LinkState = "linked"
	LinkRefused  LinkState = "refused"
	LinkUnlinked LinkState = "unlinked"
)

// LinkView is what judging a token needs to know of the link.
type LinkView struct {
	State LinkState
	// NotBefore refuses every agent's token issued earlier; zero refuses none.
	NotBefore time.Time
}

// AgentState is the state of an agent as the feed last reported it.
type AgentState string

// The states of an agent.
const (
	AgentActive    AgentState = "active"
	AgentSuspended AgentState = "suspended"
	AgentRetired   AgentState = "retired"
)

// EcosystemAgent is what the feed has said about one agent.
type EcosystemAgent struct {
	AgentID string
	State   AgentState
	// NotBefore refuses the agent's tokens issued earlier; zero refuses none.
	NotBefore time.Time
}

// FeedEvent is an event of the feed, as decoded and not yet checked.
type FeedEvent struct {
	ID, Type, AgentID string
	NotBefore         int64 // Unix seconds, 0 when absent
}

// AgentChange is what a page of the feed changes for one agent.
type AgentChange struct {
	AgentID   string
	State     AgentState // "" leaves the state
	NotBefore time.Time  // zero leaves the threshold; a threshold never moves back
}

// FeedChanges is what a page of the feed changes.
type FeedChanges struct {
	Agents        []AgentChange // one per agent, in order of first appearance
	LinkNotBefore time.Time     // zero leaves the link's threshold
	Skipped       int           // events dropped: their agent id is not usable
	Anomalies     int           // events applied with a local threshold: theirs was missing or not positive
}

// MaxNotBeforeAhead caps how far ahead of the gateway's clock a threshold may lie, so that a wrong
// one cannot lock agents out for longer.
const MaxNotBeforeAhead = 5 * time.Minute

// notBeforeMargin is in seconds: the registry's not_before is floor(occurred_at) + 2, and a
// threshold made here has the same form.
const notBeforeMargin = 2

// The event types of the feed.
const (
	feedAgentSuspended        = "agent.suspended"
	feedAgentResumed          = "agent.resumed"
	feedAgentRetired          = "agent.retired"
	feedAgentAccessChanged    = "agent.access_changed"
	feedResourceAccessChanged = "resource.access_changed"
)

// PlanFeedChanges folds a page of events, in the feed's order: of an agent's states the last one
// wins, except that retired is final; of the thresholds the largest one wins. An event of an unknown type is
// ignored; one of a known type with an agent id that is not a canonical UUID is skipped and counted.
// It fails closed on a missing or non-positive not_before: the event applies with a local threshold
// and is counted as an anomaly.
func PlanFeedChanges(events []FeedEvent, now time.Time) FeedChanges {
	var out FeedChanges
	index := map[string]int{}
	for _, e := range events {
		var state AgentState
		ofAgent, hasThreshold := true, true
		switch e.Type {
		case feedAgentSuspended:
			state = AgentSuspended
		case feedAgentResumed:
			state, hasThreshold = AgentActive, false
		case feedAgentRetired:
			state = AgentRetired
		case feedAgentAccessChanged:
		case feedResourceAccessChanged:
			ofAgent = false
		default:
			continue
		}
		if ofAgent && !isCanonicalUUID(e.AgentID) {
			out.Skipped++
			continue
		}
		var notBefore time.Time
		if hasThreshold {
			seconds := e.NotBefore
			if seconds <= 0 {
				seconds = now.Unix() + notBeforeMargin
				out.Anomalies++
			}
			notBefore = feedThreshold(seconds, now)
		}
		if !ofAgent {
			out.LinkNotBefore = later(out.LinkNotBefore, notBefore)
			continue
		}
		i, seen := index[e.AgentID]
		if !seen {
			i = len(out.Agents)
			index[e.AgentID] = i
			out.Agents = append(out.Agents, AgentChange{AgentID: e.AgentID})
		}
		// Retired is forever: nothing later in the page brings the agent back.
		if state != "" && out.Agents[i].State != AgentRetired {
			out.Agents[i].State = state
		}
		out.Agents[i].NotBefore = later(out.Agents[i].NotBefore, notBefore)
	}
	return out
}

// feedThreshold is seconds as a time, capped at now + MaxNotBeforeAhead. The seconds are compared
// first: time.Unix overflows for the largest ones.
func feedThreshold(seconds int64, now time.Time) time.Time {
	limit := now.Add(MaxNotBeforeAhead)
	if seconds > limit.Unix() {
		return limit
	}
	return time.Unix(seconds, 0)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// TokenVerdict is what the link and the feed say about a call token that is otherwise valid.
type TokenVerdict int

// The verdicts.
const (
	VerdictAccept TokenVerdict = iota
	// VerdictRenew refuses a token issued before a threshold: a new one passes.
	VerdictRenew
	// VerdictRefuse refuses the agent whatever token it gets.
	VerdictRefuse
)

// JudgeEcosystemToken judges a call token issued at iat; agent is nil when the feed has said nothing
// about its agent. It fails closed: only a linked link and an active agent let a token through.
// A token issued exactly at a threshold passes: not_before is floor(occurred_at) + 2 (contract S6),
// so such a token was issued at least 1 s after the event.
func JudgeEcosystemToken(iat time.Time, link LinkView, agent *EcosystemAgent) TokenVerdict {
	if link.State != LinkLinked || agent != nil && agent.State != AgentActive {
		return VerdictRefuse
	}
	if iat.Before(link.NotBefore) || agent != nil && iat.Before(agent.NotBefore) {
		return VerdictRenew
	}
	return VerdictAccept
}
