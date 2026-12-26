//go:build integration

package infra

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// userBot is a service account: a person's id like any other in the log.
const userBot = "33333333-3333-3333-3333-333333333333"

func usageFilter(t *testing.T, user, zone string, now time.Time) app.UsageFilter {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return app.UsageFilter{UserID: user, Bounds: domain.UsageWeekOf(now, loc).Bounds, MaxServers: 100}
}

func usageOf(t *testing.T, s Stores, f app.UsageFilter) app.UsageCounts {
	t.Helper()
	u, err := s.CallLog.Usage(ctxT(t), f)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUsageCountsOnlyThePersonsOwnCalls(t *testing.T) {
	_, s := setup(t)
	record(t, s, entry(userA, "gitea", t0, domain.OutcomeOK))
	record(t, s, entry(userA, "gitea", t0, domain.OutcomeTimeout))
	record(t, s, entry(userB, "youtrack", t0, domain.OutcomeDeniedExpired))
	record(t, s, entry(userBot, "grafana", t0, domain.OutcomeOK))
	for _, c := range []struct {
		user string
		day  app.DayCount
		want []app.ServerUsage
	}{
		{userA, app.DayCount{Calls: 2, Failed: 1}, []app.ServerUsage{{Server: "gitea", Calls: 2, Failed: 1, Timeout: 1}}},
		{userB, app.DayCount{Calls: 1, Failed: 1}, []app.ServerUsage{{Server: "youtrack", Calls: 1, Failed: 1, SignIn: 1}}},
		{userBot, app.DayCount{Calls: 1}, []app.ServerUsage{{Server: "grafana", Calls: 1}}},
	} {
		u := usageOf(t, s, usageFilter(t, c.user, "UTC", t0))
		if !u.HasCalls || u.Days != [domain.UsageDays]app.DayCount{6: c.day} || !slices.Equal(u.Servers, c.want) {
			t.Errorf("%s: %+v", c.user, u)
		}
	}
	u := usageOf(t, s, usageFilter(t, "44444444-4444-4444-4444-444444444444", "UTC", t0))
	if u.HasCalls || u.Days != [domain.UsageDays]app.DayCount{} || len(u.Servers) != 0 {
		t.Errorf("a person without calls: %+v", u)
	}
}

func TestUsageCountsEveryOutcomeAsTheDomainDecides(t *testing.T) {
	_, s := setup(t)
	want := app.ServerUsage{Server: "gitea"}
	for _, o := range domain.AllOutcomes() {
		record(t, s, entry(userA, "gitea", t0, o))
		switch o.Kind() {
		case domain.KindInterim:
			continue
		case domain.KindSignIn:
			want.SignIn++
		case domain.KindTimeout:
			want.Timeout++
		}
		want.Calls++
		if o.Kind() != domain.KindWorked {
			want.Failed++
		}
	}
	u := usageOf(t, s, usageFilter(t, userA, "UTC", t0))
	if !slices.Equal(u.Servers, []app.ServerUsage{want}) || u.Days[6] != (app.DayCount{Calls: want.Calls, Failed: want.Failed}) {
		t.Fatalf("got %+v, want %+v", u, want)
	}
}

// Interim records are no calls, yet the person's agent has reached the gateway; so has one whose
// calls are all older than the week.
func TestUsageHasCallsForAnyRecord(t *testing.T) {
	_, s := setup(t)
	record(t, s, entry(userA, "gitea", t0, domain.OutcomeInputRequired))
	record(t, s, entry(userB, "gitea", t0.AddDate(0, 0, -30), domain.OutcomeOK))
	for _, user := range []string{userA, userB} {
		u := usageOf(t, s, usageFilter(t, user, "UTC", t0))
		if !u.HasCalls || u.Days != [domain.UsageDays]app.DayCount{} || len(u.Servers) != 0 {
			t.Errorf("%s: %+v", user, u)
		}
	}
}

func TestUsagePutsACallInTheDayOfTheZone(t *testing.T) {
	_, s := setup(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	f := usageFilter(t, userA, "Europe/Belgrade", now) // 21 to 27 October; the 25th has 25 hours
	for i, b := range f.Bounds {
		record(t, s, entry(userA, "gitea", b.Add(-time.Millisecond), domain.OutcomeOK)) // the last moment of the day before
		if i%2 == 0 {
			record(t, s, entry(userA, "gitea", b, domain.OutcomeTimeout)) // the first moment of the day
		}
	}
	record(t, s, entry(userA, "gitea", time.Date(2026, 10, 25, 22, 30, 0, 0, time.UTC), domain.OutcomeOK)) // 23:30, the 25th hour
	u := usageOf(t, s, f)
	want := [domain.UsageDays]app.DayCount{
		{Calls: 2, Failed: 1}, {Calls: 1}, {Calls: 2, Failed: 1}, {Calls: 1}, {Calls: 3, Failed: 1}, {Calls: 1}, {Calls: 2, Failed: 1},
	}
	if u.Days != want {
		t.Fatalf("days %+v, want %+v", u.Days, want)
	}
	if len(u.Servers) != 1 || u.Servers[0].Calls != 12 || u.Servers[0].Failed != 4 {
		t.Fatalf("servers cover other days: %+v", u.Servers)
	}
}

func TestUsageOrdersServersAndBoundsTheirNumber(t *testing.T) {
	_, s := setup(t)
	for _, server := range []string{"b", "a", "B", "c", "c", "", "d"} {
		record(t, s, entry(userA, server, t0, domain.OutcomeOK))
	}
	f := usageFilter(t, userA, "UTC", t0)
	names := func(u app.UsageCounts) (out []string) {
		for _, v := range u.Servers {
			out = append(out, v.Server)
		}
		return out
	}
	if got := names(usageOf(t, s, f)); !slices.Equal(got, []string{"c", "", "B", "a", "b", "d"}) {
		t.Fatalf("order %q", got)
	}
	f.MaxServers = 2
	u := usageOf(t, s, f)
	if got := names(u); !slices.Equal(got, []string{"c", ""}) || u.Days[6].Calls != 7 {
		t.Fatalf("servers %q, calls of the day %d, want 2 servers and all 7 calls", got, u.Days[6].Calls)
	}
}

// Home asks every few seconds while a new person waits for the first call, so no statement may
// read the calls of everybody, also where three people made them all.
func TestUsageReadsThroughThePersonsIndex(t *testing.T) {
	pool, s := setup(t)
	ctx := ctxT(t)
	if _, err := pool.Exec(ctx, `insert into gateway.calls (user_id, server, tool, started_at, duration_ms, outcome)
		select md5((i % 3)::text)::uuid, 'gitea', 'x', $1::timestamptz - i * interval '1 second', 1, 'ok' from generate_series(1, 50000) i`, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `vacuum analyze gateway.calls`); err != nil {
		t.Fatal(err)
	}
	record(t, s, entry(userA, "gitea", t0, domain.OutcomeOK))
	for _, user := range []string{userA, userB} { // with one call, and new
		f := usageFilter(t, user, "UTC", t0)
		for name, st := range usageStatements(f) {
			plan := explain(ctx, t, pool, st)
			if !strings.Contains(plan, "calls_user_started_at_idx") || strings.Contains(plan, "Seq Scan") {
				t.Errorf("%s of %s:\n%s", name, user, plan)
			}
		}
	}

	// The plans above are made for the person. A named prepared statement would turn to a generic
	// plan after five runs, and that one scans the table.
	cfg := pool.Config()
	cfg.MaxConns = 1
	one, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	usageOf(t, NewPg(one), usageFilter(t, userA, "UTC", t0))
	var named int
	if err := one.QueryRow(ctx, `select count(*) from pg_prepared_statements where name <> '' and statement like '%from gateway.calls%' and statement not like '%pg_prepared_statements%'`).Scan(&named); err != nil || named != 0 {
		t.Errorf("named statements: %d (%v)", named, err)
	}
}

func explain(ctx context.Context, t *testing.T, pool *pgxpool.Pool, st statement) string {
	t.Helper()
	rows, err := pool.Query(ctx, "explain "+st.sql, st.args...)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}
