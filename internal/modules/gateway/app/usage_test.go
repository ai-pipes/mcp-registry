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

func signedIn() app.Principal {
	return identity.Principal{UserID: "u-alice", Role: identity.RoleMember, Via: identity.ViaSession}
}

func TestOwnUsageNeedsASession(t *testing.T) {
	h := newHarness()
	token := signedIn()
	token.Via, token.TokenID = identity.ViaToken, "t-1"
	for name, p := range map[string]app.Principal{"nobody": {}, "nobody with a session": {Via: identity.ViaSession}, "a token": token} {
		_, err := app.OwnUsage(context.Background(), h.d, app.OwnUsageQuery{Principal: p, Zone: time.UTC})
		if de, ok := kernel.AsDomainError(err); !ok || de.Code != "unauthenticated" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(h.log.usageAsked) != 0 {
		t.Fatalf("the log was read: %+v", h.log.usageAsked)
	}
}

func TestOwnUsageAsksForTheSignedInPersonAndTheDaysOfTheZone(t *testing.T) {
	h := newHarness()
	h.d.Clock = kernel.FixedClock{T: time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)}
	belgrade, err := time.LoadLocation("Europe/Belgrade")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.OwnUsage(context.Background(), h.d, app.OwnUsageQuery{Principal: signedIn(), Zone: belgrade}); err != nil {
		t.Fatal(err)
	}
	if len(h.log.usageAsked) != 1 {
		t.Fatalf("asked %d times", len(h.log.usageAsked))
	}
	f := h.log.usageAsked[0]
	if f.UserID != "u-alice" || f.MaxServers != app.MaxUsageServers {
		t.Fatalf("filter %+v", f)
	}
	var hours []float64
	for i := range domain.UsageDays {
		hours = append(hours, f.Bounds[i+1].Sub(f.Bounds[i]).Hours())
	}
	// Summer time ended on 25 October 2026.
	if !slices.Equal(hours, []float64{24, 24, 24, 24, 25, 24, 24}) || !f.Bounds[7].Equal(time.Date(2026, 10, 27, 23, 0, 0, 0, time.UTC)) {
		t.Fatalf("bounds %v", f.Bounds)
	}
}

func TestOwnUsageNamesTheDaysAndKeepsTheEmptyOnes(t *testing.T) {
	h := newHarness()
	h.log.usage = app.UsageCounts{
		HasCalls: true,
		Days:     [domain.UsageDays]app.DayCount{2: {Calls: 5, Failed: 2}, 6: {Calls: 1}},
		Servers:  []app.ServerUsage{{Server: "gitea", Calls: 6, Failed: 2, SignIn: 1, Timeout: 1}},
	}
	u, err := app.OwnUsage(context.Background(), h.d, app.OwnUsageQuery{Principal: signedIn(), Zone: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	want := []app.DayUsage{
		{Day: "2026-10-24"},
		{Day: "2026-10-25"},
		{Day: "2026-10-26", Calls: 5, Failed: 2},
		{Day: "2026-10-27"},
		{Day: "2026-10-28"},
		{Day: "2026-10-29"},
		{Day: "2026-10-30", Calls: 1},
	}
	if !u.HasCalls || !slices.Equal(u.Days, want) || !slices.Equal(u.Servers, h.log.usage.Servers) {
		t.Fatalf("%+v", u)
	}
}

func TestOwnUsageReportsAFailedRead(t *testing.T) {
	h := newHarness()
	h.log.usageErr = errors.New("db down")
	if _, err := app.OwnUsage(context.Background(), h.d, app.OwnUsageQuery{Principal: signedIn(), Zone: time.UTC}); !errors.Is(err, h.log.usageErr) {
		t.Fatalf("err %v", err)
	}
}
