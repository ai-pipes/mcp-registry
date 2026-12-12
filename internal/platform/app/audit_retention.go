package app

import (
	"context"
	"time"

	"github.com/ai-pipes/mcp-registry/internal/platform/audit"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// appliedBound bounds the Applied callback of a run.
const appliedBound = 30 * time.Second

// AuditRetentionRule keeps the audit records whose action starts with Prefix for Days days (the
// longest matching prefix wins; matched literally).
type AuditRetentionRule struct {
	Prefix string
	Days   int
}

// AuditPruned is what one rule removed in a run. Prefix "" is the rest: the records no rule
// matches, kept for AUDIT_RETENTION_DAYS.
type AuditPruned struct {
	Prefix  string
	Cutoff  time.Time
	Deleted int64
}

// AuditPrunedRun is one run of the audit-retention job that removed at least one record: the run's
// clock time, the id the run held back at (no record from it on was removed) and one item per rule
// of the policy (Deleted may be 0), then the rest item when AUDIT_RETENTION_DAYS is set.
type AuditPrunedRun struct {
	RunAt    time.Time
	BeforeID int64
	Items    []AuditPruned
}

// AuditRetentionPolicy is what an extension supplies to retain audit records by action prefix
// (Module.AuditRetention; at most one across all modules). Without a policy the job is the
// AUDIT_RETENTION_DAYS pruning alone.
type AuditRetentionPolicy struct {
	Rules []AuditRetentionRule
	// Hold returns the id from which no record may be removed in this run; nil holds nothing. Its
	// error fails the run before anything is deleted. The run's time (RunAt, the cutoffs) is read
	// after Hold returns.
	Hold func(ctx context.Context) (beforeID int64, err error)
	// Applied is called once per run that removed records, after the deletes (they are
	// committed: its error is logged as a failed run, nothing is undone); nil does nothing.
	Applied func(ctx context.Context, run AuditPrunedRun) error
}

// auditRetentionJobs is the audit-retention job: none without AUDIT_RETENTION_DAYS and without a
// policy that has rules; with only the days it is the plain pruning, as always.
func auditRetentionJobs(rt Runtime, policy *AuditRetentionPolicy) []scheduler.Job {
	days := rt.Config.AuditRetentionDays
	if days <= 0 && (policy == nil || len(policy.Rules) == 0) {
		return nil
	}
	return []scheduler.Job{{Name: "audit-retention", Every: retentionEvery, Run: auditRetentionJob(rt, policy)}}
}

func auditRetentionJob(rt Runtime, policy *AuditRetentionPolicy) func(context.Context) error {
	days := rt.Config.AuditRetentionDays
	if policy == nil {
		return pruneJob(rt, "audit retention", func(ctx context.Context, now time.Time) (int64, error) {
			return audit.Prune(ctx, rt.Pool, now.AddDate(0, 0, -days))
		})
	}
	// The job's own clock read is not used: the run's time is read after the hold.
	return pruneJob(rt, "audit retention", func(ctx context.Context, _ time.Time) (int64, error) {
		beforeID := audit.NoHold
		if policy.Hold != nil {
			id, err := policy.Hold(ctx)
			if err != nil {
				return 0, err
			}
			beforeID = id
		}
		// The run's time is read once the hold is known: every record the run may remove was
		// sealed (or held) before it, so a verifier never sees a run older than a seal it covers.
		// The cutoffs follow it, so none lies after the run's time.
		now := rt.Clock.Now()
		rules := make([]audit.Rule, len(policy.Rules))
		for i, r := range policy.Rules {
			rules[i] = audit.Rule{Prefix: r.Prefix, Days: r.Days}
		}
		var rest *time.Time
		if days > 0 {
			c := now.AddDate(0, 0, -days)
			rest = &c
		}
		pruned, err := audit.PruneByRules(ctx, rt.Pool, rules, rest, now, beforeID)
		var total int64
		items := make([]AuditPruned, len(pruned))
		for i, p := range pruned {
			total += p.Deleted
			items[i] = AuditPruned{Prefix: p.Prefix, Cutoff: p.Cutoff, Deleted: p.Deleted}
		}
		if total > 0 && policy.Applied != nil {
			// The rows are gone whatever failed after them: the consumer is told, on a context the
			// shutdown does not cancel.
			actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), appliedBound)
			defer cancel()
			if aerr := policy.Applied(actx, AuditPrunedRun{RunAt: now, BeforeID: beforeID, Items: items}); aerr != nil && err == nil {
				err = aerr
			}
		}
		if err != nil {
			return total, err
		}
		return total, nil
	})
}
