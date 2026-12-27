//go:build integration

package infra

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
)

func summaryFilter() app.SummaryFilter {
	return app.SummaryFilter{Bounds: domain.UsageWeekOf(t0, time.UTC).Bounds, MaxServers: 100, MaxCallers: 100}
}

func summaryOf(t *testing.T, s Stores, f app.SummaryFilter) app.SummaryCounts {
	t.Helper()
	c, err := s.CallLog.Summary(ctxT(t), f)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSummaryAddsUpEveryonesCalls(t *testing.T) {
	_, s := setup(t)
	yesterday := t0.AddDate(0, 0, -1)
	record(t, s, entry(userA, "gitea", t0, domain.OutcomeOK))
	record(t, s, entry(userA, "gitea", yesterday, domain.OutcomeTimeout))
	record(t, s, entry(userB, "gitea", t0, domain.OutcomeTimeout))
	record(t, s, entry(userB, "", t0, domain.OutcomeDeniedNotFound))
	record(t, s, entry(userBot, "grafana", t0, domain.OutcomeCancelled))
	// No calls: interim records, and those outside the week.
	record(t, s, entry(userBot, "grafana", t0, domain.OutcomeInputRequired))
	record(t, s, entry(userBot, "grafana", t0, domain.OutcomeTask))
	f := summaryFilter()
	record(t, s, entry(userA, "old", f.Bounds[0].Add(-time.Millisecond), domain.OutcomeOK))
	record(t, s, entry(userA, "tomorrow", f.Bounds[domain.UsageDays], domain.OutcomeOK))

	c := summaryOf(t, s, f)
	if want := [domain.UsageDays]app.DayCount{5: {Calls: 1, Failed: 1}, 6: {Calls: 4, Failed: 2}}; c.Days != want {
		t.Errorf("days %+v", c.Days)
	}
	if want := []app.OutcomeCount{{Outcome: domain.OutcomeTimeout, Calls: 2}, {Outcome: domain.OutcomeDeniedNotFound, Calls: 1}}; !slices.Equal(c.Outcomes, want) {
		t.Errorf("outcomes %+v", c.Outcomes)
	}
	if want := []app.ServerCount{{Server: "gitea", Calls: 3, Failed: 2}, {Server: "", Calls: 1, Failed: 1}, {Server: "grafana", Calls: 1}}; !slices.Equal(c.Servers, want) {
		t.Errorf("servers %+v", c.Servers)
	}
	if want := []app.CallerCount{{UserID: userA, Calls: 2, Failed: 1}, {UserID: userB, Calls: 2, Failed: 2}, {UserID: userBot, Calls: 1}}; !slices.Equal(c.Callers, want) {
		t.Errorf("callers %+v", c.Callers)
	}
}

func TestSummaryCountsEveryOutcomeAsTheDomainDecides(t *testing.T) {
	_, s := setup(t)
	var total app.DayCount
	var failed []app.OutcomeCount
	for i, o := range domain.AllOutcomes() {
		for range i%3 + 1 { // some outcomes are as frequent as others
			record(t, s, entry(userA, "gitea", t0, o))
		}
		if slices.Contains(domain.CountedOutcomes(), o) {
			total.Calls += i%3 + 1
		}
		if slices.Contains(domain.FailedOutcomes(), o) {
			total.Failed += i%3 + 1
			failed = append(failed, app.OutcomeCount{Outcome: o, Calls: i%3 + 1})
		}
	}
	slices.SortFunc(failed, func(a, b app.OutcomeCount) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Outcome, b.Outcome))
	})
	c := summaryOf(t, s, summaryFilter())
	if c.Days[6] != total || !slices.Equal(c.Outcomes, failed) {
		t.Fatalf("day %+v, want %+v; outcomes %+v, want %+v", c.Days[6], total, c.Outcomes, failed)
	}
}

func TestSummaryIsEmptyWithoutCalls(t *testing.T) {
	_, s := setup(t)
	c := summaryOf(t, s, summaryFilter())
	if c.Days != [domain.UsageDays]app.DayCount{} || len(c.Outcomes)+len(c.Servers)+len(c.Callers) != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestSummaryBoundsItsListsButNotTheCalls(t *testing.T) {
	_, s := setup(t)
	for _, e := range []struct{ user, server string }{{userB, "b"}, {userA, "a"}, {userA, "B"}, {userB, "c"}, {userBot, "c"}} {
		record(t, s, entry(e.user, e.server, t0, domain.OutcomeOK))
	}
	f := summaryFilter()
	f.MaxServers, f.MaxCallers = 3, 2
	c := summaryOf(t, s, f)
	if want := []app.ServerCount{{Server: "c", Calls: 2}, {Server: "B", Calls: 1}, {Server: "a", Calls: 1}}; !slices.Equal(c.Servers, want) {
		t.Errorf("servers %+v", c.Servers)
	}
	if want := []app.CallerCount{{UserID: userA, Calls: 2}, {UserID: userB, Calls: 2}}; !slices.Equal(c.Callers, want) {
		t.Errorf("callers %+v", c.Callers)
	}
	if c.Days[6].Calls != 5 {
		t.Errorf("calls of the day: %d, want all 5", c.Days[6].Calls)
	}
}

func TestReachedSinceCountsWhatGotToAServer(t *testing.T) {
	_, s := setup(t)
	for _, o := range domain.AllOutcomes() {
		record(t, s, entry(userA, "gitea", t0, o))
	}
	record(t, s, entry(userB, "gitea", t0, domain.OutcomeUpstreamError))
	record(t, s, entry(userB, "gitea", t0.Add(-time.Millisecond), domain.OutcomeUpstreamError)) // before the window
	record(t, s, entry(userBot, "made-up", t0, domain.OutcomeDeniedNotFound))
	record(t, s, entry(userBot, "grafana", t0.Add(time.Hour), domain.OutcomeOK))
	got, err := s.CallLog.ReachedSince(ctxT(t), t0)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(got, func(a, b domain.ServerDay) int { return cmp.Compare(a.Server, b.Server) })
	want := []domain.ServerDay{{Server: "gitea", Calls: 6, Timeout: 1, Transport: 1, Upstream: 2}, {Server: "grafana", Calls: 1}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}

// The log keeps months: a week or a day of it must not read the rest.
func TestTheCallsOfEveryoneAreReadThroughTheTimeIndex(t *testing.T) {
	pool, _ := setup(t)
	ctx := ctxT(t)
	// 90 days, a call every two and a half minutes.
	if _, err := pool.Exec(ctx, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome)
		select md5((i % 50)::text)::uuid, 's' || i % 20, 'x', $1::timestamptz - i * interval '150 seconds', 1, 'ok' from generate_series(0, 51839) i`, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `vacuum analyze gateway.calls`); err != nil {
		t.Fatal(err)
	}
	since, until := regexp.MustCompile(`Index Cond: \(+started_at >=`), regexp.MustCompile(`Index Cond: \(+started_at <=`)
	server, dayAgo, twoMonthsAgo := "s1", t0.Add(-24*time.Hour), t0.AddDate(0, 0, -60)
	for name, c := range map[string]struct {
		statement
		bound *regexp.Regexp
	}{
		"summary":            {summaryStatement(summaryFilter()), since},
		"reached":            {reachedStatement(t0.Add(-domain.FailingWindow)), since},
		"list":               {listStatement(app.CallLogFilter{From: &dayAgo, Limit: 100}), since},
		"list up to a day":   {listStatement(app.CallLogFilter{To: &twoMonthsAgo, Limit: 100}), until},
		"failures of server": {listStatement(app.CallLogFilter{Server: &server, Outcomes: domain.FailedOutcomes(), From: &dayAgo, Limit: 100}), since},
	} {
		// The index must hold the bound, not only the order: walked for the order alone, it leads
		// through the whole log.
		if plan := explain(ctx, t, pool, c.statement); !strings.Contains(plan, "calls_started_at_idx") || !c.bound.MatchString(plan) || strings.Contains(plan, "Seq Scan") {
			t.Errorf("%s:\n%s", name, plan)
		}
	}
}
