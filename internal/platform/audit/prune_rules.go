package audit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// NoHold is the beforeID of PruneByRules that holds nothing back.
const NoHold int64 = math.MaxInt64

// Rule keeps the records whose action starts with Prefix for Days days.
type Rule struct {
	Prefix string
	Days   int
}

// Pruned is what one rule (Prefix "" is the rest) removed.
type Pruned struct {
	Prefix  string
	Cutoff  time.Time
	Deleted int64
}

// PruneByRules deletes audit records older than their rule allows and returns one entry per rule
// in the order given, then the rest when restOlderThan is set; on an error the entries are all
// there too, with what was deleted before it (Deleted 0 for what did not run). A record belongs to the rule with
// the longest prefix that matches its action (matched literally, never as a pattern) and is
// removed when it is older than now minus that rule's days. The rest is every record no prefix
// matches, removed when older than *restOlderThan; with it nil, unmatched records are kept. No
// record with an id at or above beforeID is ever removed (NoHold: none held back). A repeated
// prefix counts once (the first rule); an empty prefix is an error (it would match everything).
// Batches as Prune does; a cancelled context stops between batches.
func PruneByRules(ctx context.Context, pool *pgxpool.Pool, rules []Rule, restOlderThan *time.Time, now time.Time, beforeID int64) ([]Pruned, error) {
	var prefixes []string
	seen := map[string]bool{}
	var uniq []Rule
	for _, r := range rules {
		if r.Prefix == "" {
			return nil, errors.New("audit retention rule with an empty prefix")
		}
		if seen[r.Prefix] {
			continue
		}
		seen[r.Prefix] = true
		prefixes = append(prefixes, r.Prefix)
		uniq = append(uniq, r)
	}
	// Every item is listed up front, so a failed run still reports the prefixes it covered.
	out := make([]Pruned, 0, len(uniq)+1)
	for _, r := range uniq {
		out = append(out, Pruned{Prefix: r.Prefix, Cutoff: now.AddDate(0, 0, -r.Days)})
	}
	if restOlderThan != nil {
		out = append(out, Pruned{Cutoff: *restOlderThan})
	}
	for i, r := range uniq {
		var longer []string
		for _, p := range prefixes {
			if len(p) > len(r.Prefix) && strings.HasPrefix(p, r.Prefix) {
				longer = append(longer, p)
			}
		}
		n, err := kernel.InBatches(ctx, pruneBatch, func(ctx context.Context, limit int) (int64, error) {
			tag, err := pool.Exec(ctx, `delete from platform.audit_log where id in (
				select id from platform.audit_log
				where at < $1 and id < $2 and starts_with(action, $3)
				  and not exists (select 1 from unnest($4::text[]) p where starts_with(action, p))
				order by id limit $5)`, out[i].Cutoff, beforeID, r.Prefix, longer, limit)
			if err != nil {
				return 0, err
			}
			return tag.RowsAffected(), nil
		})
		out[i].Deleted = n
		if err != nil {
			return out, fmt.Errorf("audit retention for %q: %w", r.Prefix, err)
		}
	}
	if restOlderThan != nil {
		i := len(out) - 1
		n, err := kernel.InBatches(ctx, pruneBatch, func(ctx context.Context, limit int) (int64, error) {
			tag, err := pool.Exec(ctx, `delete from platform.audit_log where id in (
				select id from platform.audit_log
				where at < $1 and id < $2
				  and not exists (select 1 from unnest($3::text[]) p where starts_with(action, p))
				order by id limit $4)`, out[i].Cutoff, beforeID, prefixes, limit)
			if err != nil {
				return 0, err
			}
			return tag.RowsAffected(), nil
		})
		out[i].Deleted = n
		if err != nil {
			return out, fmt.Errorf("audit retention rest: %w", err)
		}
	}
	return out, nil
}
