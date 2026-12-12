// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strings"
	"time"
)

// Verdict is what verification says about one record.
type Verdict string

// The verdicts: the record matches its seal, differs from it, was removed by retention, was removed
// otherwise, was never sealed, or could not be checked (no key).
const (
	VerdictVerified    Verdict = "verified"
	VerdictChanged     Verdict = "changed"
	VerdictPruned      Verdict = "pruned"
	VerdictDeleted     Verdict = "deleted"
	VerdictUnsealed    Verdict = "unsealed"
	VerdictNotVerified Verdict = "not_verified"
)

// Pruning is one item of a retention run: the records whose action starts with Prefix ("" = the
// rest, AUDIT_RETENTION_DAYS) older than Cutoff were deleted.
type Pruning struct {
	Prefix string
	Cutoff time.Time
}

// PruningRun is the items of one run, which share At; the run deleted only records with an id
// below BeforeID.
type PruningRun struct {
	At       time.Time
	BeforeID int64
	Items    []Pruning
}

// Capped is the run excusing only records whose id is at most sealedThrough (the largest audit id
// sealed at or before the run): no run removed a record sealed after it.
func (r PruningRun) Capped(sealedThrough int64) PruningRun {
	r.BeforeID = min(r.BeforeID, sealedThrough+1)
	return r
}

// JudgeMissing says why a sealed record is gone: pruned when some run deleted it by the rule in
// force for it in that run (the item with the longest prefix of its action among that run's
// prefixes, or the "" item when none matches), its cutoff after the record's time, the record
// below the run's BeforeID, and the run not before the record was sealed (sealedAt: retention
// waits for the seal, so no run removed a record sealed after it); otherwise deleted.
func JudgeMissing(auditID int64, at time.Time, action string, sealedAt time.Time, runs []PruningRun) Verdict {
	for _, run := range runs {
		if auditID >= run.BeforeID || run.At.Before(sealedAt) {
			continue
		}
		if item, ok := governing(run, action); ok && item.Cutoff.After(at) {
			return VerdictPruned
		}
	}
	return VerdictDeleted
}

func governing(run PruningRun, action string) (Pruning, bool) {
	var best Pruning
	found := false
	for _, it := range run.Items {
		if it.Prefix != "" && strings.HasPrefix(action, it.Prefix) && (!found || len(it.Prefix) > len(best.Prefix)) {
			best, found = it, true
		}
	}
	if found {
		return best, true
	}
	for _, it := range run.Items {
		if it.Prefix == "" {
			return it, true
		}
	}
	return Pruning{}, false
}
