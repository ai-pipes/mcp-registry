package app

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// MaxSummaryCallers is how many callers the summary of everyone's calls lists at most, those with
// the most calls first.
const MaxSummaryCallers = 5000

// CallsSummaryQuery asks for the summary of everyone's calls.
type CallsSummaryQuery struct {
	Principal Principal
	// Zone is the time zone whose calendar days are counted.
	Zone *time.Location
}

// CallsSummary is the calls of everyone, people and service accounts, in the last
// domain.UsageDays days: numbers, server names and ids of callers, no tools or arguments.
type CallsSummary struct {
	// Days are oldest first, today last, days without calls included.
	Days []DayUsage
	// Outcomes, Servers (at most MaxUsageServers) and Callers (at most MaxSummaryCallers) are as in
	// SummaryCounts.
	Outcomes []OutcomeCount
	Servers  []ServerCount
	Callers  []CallerCount
}

// FailingServer is a server whose calls fail now (domain.ServerDay.Failing).
type FailingServer struct {
	Server        string
	Calls, Failed int
	// Reason is the most frequent failure.
	Reason domain.CallOutcome
}

// SummarizeCalls is the summary of everyone's calls in the last days of the administrator's zone.
func SummarizeCalls(ctx context.Context, d Deps, q CallsSummaryQuery) (CallsSummary, error) {
	if err := administratorSession(q.Principal); err != nil {
		return CallsSummary{}, err
	}
	week := domain.UsageWeekOf(d.Clock.Now(), q.Zone)
	c, err := d.CallLog.Summary(ctx, SummaryFilter{Bounds: week.Bounds, MaxServers: MaxUsageServers, MaxCallers: MaxSummaryCallers})
	if err != nil {
		return CallsSummary{}, err
	}
	return CallsSummary{Days: daysOf(week, c.Days), Outcomes: c.Outcomes, Servers: c.Servers, Callers: c.Callers}, nil
}

// ListFailingServers is the servers whose calls fail in the last domain.FailingWindow, by failed
// calls descending, then by the bytes of the name. A name in the log may belong to a server that
// was disabled or removed since.
func ListFailingServers(ctx context.Context, d Deps, p Principal) ([]FailingServer, error) {
	if err := administratorSession(p); err != nil {
		return nil, err
	}
	reached, err := d.CallLog.ReachedSince(ctx, d.Clock.Now().Add(-domain.FailingWindow))
	if err != nil {
		return nil, err
	}
	var out []FailingServer
	for _, s := range reached {
		if s.Failing() {
			out = append(out, FailingServer{Server: s.Server, Calls: s.Calls, Failed: s.Failed(), Reason: s.Reason()})
		}
	}
	slices.SortFunc(out, func(a, b FailingServer) int {
		return cmp.Or(cmp.Compare(b.Failed, a.Failed), cmp.Compare(a.Server, b.Server))
	})
	return out, nil
}

// administratorSession refuses everyone but an administrator with a session, in the order of the
// web API's guards.
func administratorSession(p Principal) error {
	if p.UserID == "" || p.Via != identity.ViaSession {
		return kernel.NewDomainError("unauthenticated", "sign in required")
	}
	if p.Role != identity.RoleAdmin {
		return kernel.NewDomainError("forbidden", "administrators only")
	}
	return nil
}
