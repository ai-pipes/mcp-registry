package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
)

// DefaultCallsLimit is the page size when the caller names none.
const DefaultCallsLimit = 100

// ListCallsQuery is a page of the call log. Nil filters are not applied; Limit 0 is
// DefaultCallsLimit.
type ListCallsQuery struct {
	Principal Principal
	UserID    *string
	Server    *string
	Outcome   *domain.CallOutcome
	// Failed asks for the calls that did not work (domain.FailedOutcomes), instead of Outcome.
	Failed bool
	// From and To are the first and the last start time, both included.
	From, To *time.Time
	Before   *time.Time
	BeforeID *string
	Limit    int
}

// ListCalls is the call log, newest first, for administrators only (a member is refused with
// forbidden before the log is read). The times are cut to the millisecond, the precision the log
// stores.
func ListCalls(ctx context.Context, d Deps, q ListCallsQuery) ([]CallRecord, error) {
	if q.Principal.Role != identity.RoleAdmin {
		return nil, kernel.NewDomainError("forbidden", "administrators only")
	}
	f := CallLogFilter{UserID: q.UserID, Server: q.Server, From: toMillisecond(q.From), To: toMillisecond(q.To), Before: toMillisecond(q.Before), BeforeID: q.BeforeID, Limit: q.Limit}
	switch {
	case q.Failed:
		f.Outcomes = domain.FailedOutcomes()
	case q.Outcome != nil:
		f.Outcomes = []domain.CallOutcome{*q.Outcome}
	}
	if f.Limit == 0 {
		f.Limit = DefaultCallsLimit
	}
	rows, err := d.CallLog.List(ctx, f)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []CallRecord{}
	}
	return rows, nil
}

func toMillisecond(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cut := t.Truncate(time.Millisecond)
	return &cut
}
