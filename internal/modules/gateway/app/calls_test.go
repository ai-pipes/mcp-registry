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

func admin() app.Principal { return identity.Principal{UserID: "u-admin", Role: identity.RoleAdmin} }

func TestListCallsRefusesMembersWithoutReadingTheLog(t *testing.T) {
	h := newHarness()
	_, err := app.ListCalls(context.Background(), h.d, app.ListCallsQuery{Principal: h.alice})
	de, ok := kernel.AsDomainError(err)
	if !ok || de.Code != "forbidden" || de.Message != "administrators only" || h.log.listed {
		t.Fatalf("err %v listed %v", err, h.log.listed)
	}
}

func TestListCallsDefaultsAndFilters(t *testing.T) {
	h := newHarness()
	rows, err := app.ListCalls(context.Background(), h.d, app.ListCallsQuery{Principal: admin(), Server: sp("gitea")})
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("rows %#v err %v", rows, err)
	}
	if f := h.log.filter; f.Limit != 100 || f.Server == nil || *f.Server != "gitea" || f.UserID != nil || f.Outcomes != nil || f.From != nil || f.To != nil || f.Before != nil || f.BeforeID != nil {
		t.Fatalf("filter %+v", f)
	}
	oc := domain.OutcomeOK
	before := time.Date(2026, 10, 30, 12, 0, 0, 123987000, time.UTC)
	h.log.stored = []app.CallRecord{{ID: "7"}}
	rows, err = app.ListCalls(context.Background(), h.d, app.ListCallsQuery{Principal: admin(), UserID: sp("u"), Outcome: &oc, Before: &before, BeforeID: sp("9"), Limit: 5})
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", rows, err)
	}
	f := h.log.filter
	if f.Limit != 5 || *f.UserID != "u" || !slices.Equal(f.Outcomes, []domain.CallOutcome{oc}) || *f.BeforeID != "9" || !f.Before.Equal(before.Truncate(time.Millisecond)) || f.Before.Nanosecond() != 123000000 {
		t.Fatalf("filter %+v", f)
	}
}

func TestListCallsThatDidNotWork(t *testing.T) {
	h := newHarness()
	// The route refuses the two together; here Failed wins.
	ok := domain.OutcomeOK
	if _, err := app.ListCalls(context.Background(), h.d, app.ListCallsQuery{Principal: admin(), Failed: true, Outcome: &ok}); err != nil {
		t.Fatal(err)
	}
	if got := h.log.filter.Outcomes; !slices.Equal(got, domain.FailedOutcomes()) {
		t.Fatalf("outcomes %v, want %v", got, domain.FailedOutcomes())
	}
}

func TestListCallsCutsTheTimesToTheMillisecond(t *testing.T) {
	h := newHarness()
	from := time.Date(2026, 10, 30, 12, 0, 0, 123987000, time.UTC)
	to := from.Add(time.Hour)
	if _, err := app.ListCalls(context.Background(), h.d, app.ListCallsQuery{Principal: admin(), From: &from, To: &to}); err != nil {
		t.Fatal(err)
	}
	f := h.log.filter
	want := time.Date(2026, 10, 30, 12, 0, 0, 123000000, time.UTC)
	if f.From == nil || !f.From.Equal(want) || f.To == nil || !f.To.Equal(want.Add(time.Hour)) || f.Before != nil {
		t.Fatalf("filter %+v", f)
	}
}

func TestPruneGatewayHistory(t *testing.T) {
	h := newHarness()
	h.d.Clock = kernel.FixedClock{T: time.Date(2026, 10, 30, 1, 0, 0, 0, time.UTC)}
	r, err := app.PruneGatewayHistory(context.Background(), h.d, 90)
	if err != nil || r != (app.PruneResult{Calls: 4, QuotaDays: 2}) {
		t.Fatalf("%+v %v", r, err)
	}
	if want := time.Date(2026, 8, 1, 1, 0, 0, 0, time.UTC); !h.log.cutoff.Equal(want) {
		t.Fatalf("cutoff %v, want %v", h.log.cutoff, want)
	}
	if h.quota.before != "2026-10-29" {
		t.Fatalf("quota day %q", h.quota.before)
	}
}

func TestPruneStopsWhenTheLogDeleteFails(t *testing.T) {
	h := newHarness()
	h.log.delErr = errors.New("x")
	if _, err := app.PruneGatewayHistory(context.Background(), h.d, 90); err == nil || h.quota.delCalls != 0 {
		t.Fatalf("err %v, quota deletes %d", err, h.quota.delCalls)
	}
}
