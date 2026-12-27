package infra

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/gateway/domain"
	"github.com/jackc/pgx/v5"
)

// statement is one query of the call log with its arguments.
type statement struct {
	sql  string
	args []any
}

// The queries of the summary.
const (
	usageAny     = "any"
	usageDays    = "days"
	usageServers = "servers"
)

// usageStatements are the summary's queries. What an outcome counts as is the domain's decision;
// the days are instants, so Postgres never interprets a time zone.
func usageStatements(f app.UsageFilter) map[string]statement {
	bounds := make([]time.Time, domain.UsageDays) // the starts of the days
	copy(bounds, f.Bounds[:])
	counted, failed := outcomeTexts(domain.CountedOutcomes()), outcomeTexts(domain.FailedOutcomes())
	return map[string]statement{
		usageAny: {`select exists (select 1 from gateway.calls where user_id = $1::uuid)`, []any{f.UserID}},
		usageDays: {`select width_bucket(started_at, $3::timestamptz[]) - 1, count(*), count(*) filter (where outcome = any($5::text[]))
    from gateway.calls
    where user_id = $1::uuid and started_at >= ($3::timestamptz[])[1] and started_at < $2::timestamptz and outcome = any($4::text[])
    group by 1`, []any{f.UserID, f.Bounds[domain.UsageDays], bounds, counted, failed}},
		usageServers: {`select server, count(*), count(*) filter (where outcome = any($5::text[])),
      count(*) filter (where outcome = any($6::text[])), count(*) filter (where outcome = any($7::text[]))
    from gateway.calls
    where user_id = $1::uuid and started_at >= $2::timestamptz and started_at < $3::timestamptz and outcome = any($4::text[])
    group by server
    order by count(*) desc, server collate "C"
    limit $8`, []any{
			f.UserID, f.Bounds[0], f.Bounds[domain.UsageDays], counted, failed,
			outcomeTexts(domain.OutcomesOfKind(domain.KindSignIn)), outcomeTexts(domain.OutcomesOfKind(domain.KindTimeout)), f.MaxServers,
		}},
	}
}

func outcomeTexts(outcomes []domain.CallOutcome) []string {
	out := make([]string, len(outcomes))
	for i, o := range outcomes {
		out[i] = string(o)
	}
	return out
}

// Usage reads the summary from one snapshot, so its parts agree with each other.
func (l *pgCallLog) Usage(ctx context.Context, f app.UsageFilter) (app.UsageCounts, error) {
	u := app.UsageCounts{Servers: []app.ServerUsage{}}
	st := usageStatements(f)
	err := pgx.BeginTxFunc(ctx, l.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Not a named prepared statement: its generic plan does not know whose calls are asked for.
		// Where a few people make all the calls it expects a hit at once and scans the table, which
		// for a new person means the whole log.
		query := func(name string) (pgx.Rows, error) {
			return tx.Query(ctx, st[name].sql, append([]any{pgx.QueryExecModeCacheDescribe}, st[name].args...)...)
		}
		rows, err := query(usageAny)
		if err != nil {
			return err
		}
		if u.HasCalls, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[bool]); err != nil || !u.HasCalls {
			return err
		}
		if rows, err = query(usageDays); err != nil {
			return err
		}
		var day int
		var c app.DayCount
		if _, err = pgx.ForEachRow(rows, []any{&day, &c.Calls, &c.Failed}, func() error {
			u.Days[day] = c
			return nil
		}); err != nil {
			return err
		}
		if rows, err = query(usageServers); err != nil {
			return err
		}
		u.Servers, err = pgx.AppendRows(u.Servers, rows, pgx.RowToStructByPos[app.ServerUsage])
		return err
	})
	if err != nil {
		return app.UsageCounts{}, err
	}
	return u, nil
}
