package infra

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/jackc/pgx/v5"
)

// The parts of the summary of everyone's calls: grouping(day, outcome, server, user_id) of the set
// that is grouped by that one column.
const (
	partDays     = 0b0111
	partOutcomes = 0b1011
	partServers  = 0b1101
	partCallers  = 0b1110
)

// summaryStatement reads all parts in one pass over the week, so they agree with each other
// without a transaction. A row is one group: its part, its key as text, its calls and failures.
func summaryStatement(f app.SummaryFilter) statement {
	bounds := make([]time.Time, domain.UsageDays) // the starts of the days
	copy(bounds, f.Bounds[:])
	return statement{`select part, key, calls, failed from (
      select part, key, calls, failed, row_number() over (partition by part order by calls desc, key collate "C") as place from (
        select grouping(day, outcome, server, user_id) as part, coalesce(day::text, outcome, server, user_id::text) as key,
          count(*) as calls, count(*) filter (where outcome = any($4::text[])) as failed
        from (select width_bucket(started_at, $1::timestamptz[]) - 1 as day, outcome, server, user_id
          from gateway.calls
          where started_at >= ($1::timestamptz[])[1] and started_at < $2::timestamptz and outcome = any($3::text[])) c
        group by grouping sets ((day), (outcome), (server), (user_id))) g) p
    where not (part = $5 and place > $6) and not (part = $7 and place > $8)
    order by part, place`, []any{
		bounds, f.Bounds[domain.UsageDays], outcomeTexts(domain.CountedOutcomes()), outcomeTexts(domain.FailedOutcomes()),
		partServers, f.MaxServers, partCallers, f.MaxCallers,
	}}
}

// Summary counts everyone's calls.
func (l *pgCallLog) Summary(ctx context.Context, f app.SummaryFilter) (app.SummaryCounts, error) {
	var s app.SummaryCounts
	st := summaryStatement(f)
	rows, err := l.pool.Query(ctx, st.sql, st.args...)
	if err != nil {
		return app.SummaryCounts{}, err
	}
	var (
		part, calls, failed int
		key                 string
	)
	_, err = pgx.ForEachRow(rows, []any{&part, &key, &calls, &failed}, func() error {
		switch part {
		case partDays:
			day, err := strconv.Atoi(key)
			if err != nil {
				return err
			}
			s.Days[day] = app.DayCount{Calls: calls, Failed: failed}
		case partOutcomes:
			if failed > 0 {
				s.Outcomes = append(s.Outcomes, app.OutcomeCount{Outcome: domain.CallOutcome(key), Calls: calls})
			}
		case partServers:
			s.Servers = append(s.Servers, app.ServerCount{Server: key, Calls: calls, Failed: failed})
		case partCallers:
			s.Callers = append(s.Callers, app.CallerCount{UserID: key, Calls: calls, Failed: failed})
		default:
			return fmt.Errorf("gateway: unknown part %d of the summary", part)
		}
		return nil
	})
	if err != nil {
		return app.SummaryCounts{}, err
	}
	return s, nil
}

// reachedStatement has no limit on the servers: a name an agent made up is denied, not reached,
// unless the gateway itself failed on that call (transport_error), so their number is close to that
// of the catalog.
func reachedStatement(since time.Time) statement {
	return statement{`select server, count(*), count(*) filter (where outcome = $3), count(*) filter (where outcome = $4), count(*) filter (where outcome = $5)
    from gateway.calls
    where started_at >= $1::timestamptz and outcome = any($2::text[])
    group by server`, []any{
		since, outcomeTexts(domain.ReachedOutcomes()),
		string(domain.OutcomeTimeout), string(domain.OutcomeTransportError), string(domain.OutcomeUpstreamError),
	}}
}

// ReachedSince counts what reached each server.
func (l *pgCallLog) ReachedSince(ctx context.Context, since time.Time) ([]domain.ServerDay, error) {
	st := reachedStatement(since)
	rows, err := l.pool.Query(ctx, st.sql, st.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[domain.ServerDay])
}
