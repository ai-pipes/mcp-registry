package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// MaxUsageServers is how many servers the summary lists at most, those with the most calls first.
// The log keeps whatever server name an agent made up, so their number has no other limit.
const MaxUsageServers = 100

// OwnUsageQuery asks for the summary of the principal's own calls. There is no way to name
// another person.
type OwnUsageQuery struct {
	Principal Principal
	// Zone is the time zone whose calendar days are counted.
	Zone *time.Location
}

// Usage is the summary of one person's calls: numbers and server names, no tools or arguments.
type Usage struct {
	// HasCalls is true once the log holds any record of the person, an interim one included.
	HasCalls bool
	// Days are the last domain.UsageDays days, oldest first, today last, days without calls included.
	Days []DayUsage
	// Servers cover the same days; at most MaxUsageServers, by calls descending, then by name.
	Servers []ServerUsage
}

// DayUsage is the calls of one calendar day (YYYY-MM-DD).
type DayUsage struct {
	Day           string
	Calls, Failed int
}

// OwnUsage is the summary of the signed-in person's own calls in the last days of their zone. A
// token does not read it, like every route of the web API.
func OwnUsage(ctx context.Context, d Deps, q OwnUsageQuery) (Usage, error) {
	if q.Principal.UserID == "" || q.Principal.Via != identity.ViaSession {
		return Usage{}, kernel.NewDomainError("unauthenticated", "sign in required")
	}
	week := domain.UsageWeekOf(d.Clock.Now(), q.Zone)
	c, err := d.CallLog.Usage(ctx, UsageFilter{UserID: q.Principal.UserID, Bounds: week.Bounds, MaxServers: MaxUsageServers})
	if err != nil {
		return Usage{}, err
	}
	u := Usage{HasCalls: c.HasCalls, Days: make([]DayUsage, 0, domain.UsageDays), Servers: c.Servers}
	for i, day := range week.Days {
		u.Days = append(u.Days, DayUsage{Day: day, Calls: c.Days[i].Calls, Failed: c.Days[i].Failed})
	}
	return u, nil
}
