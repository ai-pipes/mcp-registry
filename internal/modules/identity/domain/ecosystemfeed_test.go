package domain_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/identity/domain"
)

const (
	feedAgentA = "2b6f1c2a-4d5e-4f60-8a7b-9c0d1e2f3a4b"
	feedAgentB = "7a1e9d40-1111-4222-8333-944455556666"
)

var feedNow = time.Unix(1_800_000_000, 0)

func ev(kind, agentID string, notBefore int64) domain.FeedEvent {
	return domain.FeedEvent{ID: "v1.1.1", Type: kind, AgentID: agentID, NotBefore: notBefore}
}

func TestPlanFeedChanges(t *testing.T) {
	change := func(id string, state domain.AgentState, nb int64) domain.AgentChange {
		c := domain.AgentChange{AgentID: id, State: state}
		if nb != 0 {
			c.NotBefore = time.Unix(nb, 0)
		}
		return c
	}
	for _, tc := range []struct {
		name   string
		events []domain.FeedEvent
		want   domain.FeedChanges
	}{
		{"nothing", nil, domain.FeedChanges{}},
		{
			"suspended",
			[]domain.FeedEvent{ev("agent.suspended", feedAgentA, 100)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentSuspended, 100)}},
		},
		{
			"resumed keeps the threshold and takes none of its own",
			[]domain.FeedEvent{ev("agent.suspended", feedAgentA, 100), ev("agent.resumed", feedAgentA, 500)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentActive, 100)}},
		},
		{
			"resumed alone",
			[]domain.FeedEvent{ev("agent.resumed", feedAgentA, 0)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentActive, 0)}},
		},
		{
			"retired after resumed",
			[]domain.FeedEvent{ev("agent.resumed", feedAgentA, 0), ev("agent.retired", feedAgentA, 100)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentRetired, 100)}},
		},
		{
			"retired then resumed or suspended in one page stays retired",
			[]domain.FeedEvent{ev("agent.retired", feedAgentA, 100), ev("agent.resumed", feedAgentA, 0), ev("agent.suspended", feedAgentA, 200)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentRetired, 200)}},
		},
		{
			"retired then resumed",
			[]domain.FeedEvent{ev("agent.retired", feedAgentA, 100), ev("agent.resumed", feedAgentA, 0)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentRetired, 100)}},
		},
		{
			"access changed keeps the state",
			[]domain.FeedEvent{ev("agent.access_changed", feedAgentA, 200)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, "", 200)}},
		},
		{
			"the largest threshold wins, whatever the order",
			[]domain.FeedEvent{ev("agent.suspended", feedAgentA, 300), ev("agent.access_changed", feedAgentA, 200)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentA, domain.AgentSuspended, 300)}},
		},
		{
			"one change per agent in order of first appearance",
			[]domain.FeedEvent{ev("agent.access_changed", feedAgentB, 100), ev("agent.suspended", feedAgentA, 110), ev("agent.access_changed", feedAgentB, 120)},
			domain.FeedChanges{Agents: []domain.AgentChange{change(feedAgentB, "", 120), change(feedAgentA, domain.AgentSuspended, 110)}},
		},
		{
			"resource access changed",
			[]domain.FeedEvent{ev("resource.access_changed", "", 300), ev("resource.access_changed", "", 250)},
			domain.FeedChanges{LinkNotBefore: time.Unix(300, 0)},
		},
	} {
		if got := domain.PlanFeedChanges(tc.events, feedNow); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestPlanFeedChangesBounds(t *testing.T) {
	for name, e := range map[string]domain.FeedEvent{
		"short id":            ev("agent.suspended", "x", 100),
		"upper case id":       ev("agent.suspended", "2B6F1C2A-4D5E-4F60-8A7B-9C0D1E2F3A4B", 100),
		"no id":               ev("agent.resumed", "", 0),
		"bad id and bad time": ev("agent.retired", "x", 0),
	} {
		got := domain.PlanFeedChanges([]domain.FeedEvent{e}, feedNow)
		if want := (domain.FeedChanges{Skipped: 1}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}

	got := domain.PlanFeedChanges([]domain.FeedEvent{ev("agent.renamed", feedAgentA, 100), ev("", "x", 0)}, feedNow)
	if !reflect.DeepEqual(got, domain.FeedChanges{}) {
		t.Errorf("unknown types: %+v", got)
	}

	// A threshold far ahead would lock the agent out: it is capped, also where time.Unix overflows.
	limit := feedNow.Add(domain.MaxNotBeforeAhead)
	for name, nb := range map[string]int64{
		"a year ahead": feedNow.AddDate(1, 0, 0).Unix(),
		"max int64":    math.MaxInt64,
	} {
		got := domain.PlanFeedChanges([]domain.FeedEvent{ev("agent.access_changed", feedAgentA, nb), ev("resource.access_changed", "", nb)}, feedNow)
		want := domain.FeedChanges{
			Agents:        []domain.AgentChange{{AgentID: feedAgentA, NotBefore: limit}},
			LinkNotBefore: limit,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}

func TestJudgeEcosystemToken(t *testing.T) {
	iat := time.Unix(1000, 0)
	linked := domain.LinkView{State: domain.LinkLinked}
	agent := func(state domain.AgentState, nb time.Time) *domain.EcosystemAgent {
		return &domain.EcosystemAgent{AgentID: feedAgentA, State: state, NotBefore: nb}
	}
	later := iat.Add(time.Second)
	for _, tc := range []struct {
		name  string
		link  domain.LinkView
		agent *domain.EcosystemAgent
		want  domain.TokenVerdict
	}{
		{"linked, unknown agent", linked, nil, domain.VerdictAccept},
		{"refused link", domain.LinkView{State: domain.LinkRefused}, nil, domain.VerdictRefuse},
		{"unlinked", domain.LinkView{State: domain.LinkUnlinked}, agent(domain.AgentActive, time.Time{}), domain.VerdictRefuse},
		{"linking", domain.LinkView{State: domain.LinkLinking}, nil, domain.VerdictRefuse},
		{"no link state", domain.LinkView{}, nil, domain.VerdictRefuse},
		{"active agent", linked, agent(domain.AgentActive, time.Time{}), domain.VerdictAccept},
		{"suspended agent", linked, agent(domain.AgentSuspended, time.Time{}), domain.VerdictRefuse},
		{"retired agent", linked, agent(domain.AgentRetired, time.Time{}), domain.VerdictRefuse},
		{"suspended beats renew", domain.LinkView{State: domain.LinkLinked, NotBefore: later}, agent(domain.AgentSuspended, later), domain.VerdictRefuse},
		{"unknown agent state", linked, agent("", time.Time{}), domain.VerdictRefuse},
		{"older than the agent's threshold", linked, agent(domain.AgentActive, later), domain.VerdictRenew},
		{"older than the link's threshold", domain.LinkView{State: domain.LinkLinked, NotBefore: later}, agent(domain.AgentActive, time.Time{}), domain.VerdictRenew},
		{"link threshold, unknown agent", domain.LinkView{State: domain.LinkLinked, NotBefore: later}, nil, domain.VerdictRenew},
		{"issued at the thresholds", domain.LinkView{State: domain.LinkLinked, NotBefore: iat}, agent(domain.AgentActive, iat), domain.VerdictAccept},
	} {
		if got := domain.JudgeEcosystemToken(iat, tc.link, tc.agent); got != tc.want {
			t.Errorf("%s: verdict %d, want %d", tc.name, got, tc.want)
		}
	}
}

// A revocation with an unusable not_before still applies, from the gateway's own clock.
func TestPlanFeedChangesFailsClosed(t *testing.T) {
	now := feedNow.Add(700 * time.Millisecond)
	fallback := time.Unix(feedNow.Unix()+2, 0)
	of := func(state domain.AgentState) domain.FeedChanges {
		return domain.FeedChanges{
			Agents:    []domain.AgentChange{{AgentID: feedAgentA, State: state, NotBefore: fallback}},
			Anomalies: 1,
		}
	}
	for name, tc := range map[string]struct {
		event domain.FeedEvent
		want  domain.FeedChanges
	}{
		"suspended without":       {ev("agent.suspended", feedAgentA, 0), of(domain.AgentSuspended)},
		"retired with a negative": {ev("agent.retired", feedAgentA, -1), of(domain.AgentRetired)},
		"access changed without":  {ev("agent.access_changed", feedAgentA, 0), of("")},
		"resource change without": {ev("resource.access_changed", "", 0), domain.FeedChanges{LinkNotBefore: fallback, Anomalies: 1}},
		"resumed carries none":    {ev("agent.resumed", feedAgentA, -1), domain.FeedChanges{Agents: []domain.AgentChange{{AgentID: feedAgentA, State: domain.AgentActive}}}},
	} {
		if got := domain.PlanFeedChanges([]domain.FeedEvent{tc.event}, now); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
