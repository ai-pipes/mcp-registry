package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

func adminSession() app.Principal {
	p := admin()
	p.Via = identity.ViaSession
	return p
}

func TestTheCallsOfEveryoneAreForAdministratorsWithASession(t *testing.T) {
	h := newHarness()
	token := adminSession()
	token.Via, token.TokenID = identity.ViaToken, "t-1"
	for _, c := range []struct {
		name string
		p    app.Principal
		code string
	}{
		{"nobody", app.Principal{}, "unauthenticated"},
		{"an administrator's token", token, "unauthenticated"},
		{"a member", signedIn(), "forbidden"},
	} {
		_, summary := app.SummarizeCalls(context.Background(), h.d, app.CallsSummaryQuery{Principal: c.p, Zone: time.UTC})
		_, failing := app.ListFailingServers(context.Background(), h.d, c.p)
		for what, err := range map[string]error{"summary": summary, "failing": failing} {
			if de, ok := kernel.AsDomainError(err); !ok || de.Code != c.code {
				t.Errorf("%s, %s: %v, want %s", c.name, what, err, c.code)
			}
		}
	}
	if len(h.log.summaryAsked) != 0 || len(h.log.reachedAsked) != 0 {
		t.Fatalf("the log was read: %+v %v", h.log.summaryAsked, h.log.reachedAsked)
	}
}

func TestSummarizeCallsCountsTheDaysOfTheZone(t *testing.T) {
	h := newHarness()
	now := time.Date(2026, 10, 27, 23, 30, 0, 0, time.UTC) // already the 28th in Belgrade
	h.d.Clock = kernel.FixedClock{T: now}
	h.log.summary = app.SummaryCounts{
		Days:     [domain.UsageDays]app.DayCount{2: {Calls: 5, Failed: 2}, 6: {Calls: 1}},
		Outcomes: []app.OutcomeCount{{Outcome: domain.OutcomeTimeout, Calls: 2}},
		Servers:  []app.ServerCount{{Server: "gitea", Calls: 6, Failed: 2}},
		Callers:  []app.CallerCount{{UserID: "u-1", Calls: 6, Failed: 2}},
	}
	belgrade, err := time.LoadLocation("Europe/Belgrade")
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.SummarizeCalls(context.Background(), h.d, app.CallsSummaryQuery{Principal: adminSession(), Zone: belgrade})
	if err != nil {
		t.Fatal(err)
	}
	want := []app.DayUsage{
		{Day: "2026-10-22"},
		{Day: "2026-10-23"},
		{Day: "2026-10-24", Calls: 5, Failed: 2},
		{Day: "2026-10-25"},
		{Day: "2026-10-26"},
		{Day: "2026-10-27"},
		{Day: "2026-10-28", Calls: 1},
	}
	if !slices.Equal(s.Days, want) || !slices.Equal(s.Outcomes, h.log.summary.Outcomes) ||
		!slices.Equal(s.Servers, h.log.summary.Servers) || !slices.Equal(s.Callers, h.log.summary.Callers) {
		t.Fatalf("%+v", s)
	}
	if len(h.log.summaryAsked) != 1 {
		t.Fatalf("asked %d times", len(h.log.summaryAsked))
	}
	if f := h.log.summaryAsked[0]; f != (app.SummaryFilter{Bounds: domain.UsageWeekOf(now, belgrade).Bounds, MaxServers: 100, MaxCallers: 5000}) {
		t.Fatalf("filter %+v", f)
	}
}

func TestListFailingServersJudgesTheLastDay(t *testing.T) {
	h := newHarness()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	h.d.Clock = kernel.FixedClock{T: now}
	h.log.reached = []domain.ServerDay{
		{Server: "works", Calls: 100, Upstream: 10},
		{Server: "b", Calls: 10, Transport: 5},
		{Server: "worst", Calls: 20, Timeout: 1, Upstream: 11},
		{Server: "a", Calls: 12, Timeout: 5},
	}
	got, err := app.ListFailingServers(context.Background(), h.d, adminSession())
	if err != nil {
		t.Fatal(err)
	}
	want := []app.FailingServer{
		{Server: "worst", Calls: 20, Failed: 12, Reason: domain.OutcomeUpstreamError},
		{Server: "a", Calls: 12, Failed: 5, Reason: domain.OutcomeTimeout},
		{Server: "b", Calls: 10, Failed: 5, Reason: domain.OutcomeTransportError},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	if len(h.log.reachedAsked) != 1 || !h.log.reachedAsked[0].Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("asked since %v", h.log.reachedAsked)
	}
}

func TestTheCallsOfEveryoneReportAFailedRead(t *testing.T) {
	h := newHarness()
	h.log.usageErr = errors.New("db down")
	if _, err := app.SummarizeCalls(context.Background(), h.d, app.CallsSummaryQuery{Principal: adminSession(), Zone: time.UTC}); !errors.Is(err, h.log.usageErr) {
		t.Errorf("summary: %v", err)
	}
	if _, err := app.ListFailingServers(context.Background(), h.d, adminSession()); !errors.Is(err, h.log.usageErr) {
		t.Errorf("failing: %v", err)
	}
}
