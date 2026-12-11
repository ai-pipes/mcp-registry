// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package domain

import (
	"strconv"
	"time"
)

// pruningTag opens a pruning's canonical encoding, so it never reads as a record's.
const pruningTag = "audit.pruning.v1"

// chainRowGrace is how long past the longest retention a chain row whose record is gone is kept.
const chainRowGrace = 30

// PruningRecord is one row of ee_auditexport.prunings: one item of a retention run.
type PruningRecord struct {
	RunAt    time.Time
	Prefix   string // "" is the rest (AUDIT_RETENTION_DAYS)
	Cutoff   time.Time
	BeforeID int64
	Deleted  int64
}

// CanonicalPruning is the v1 encoding the pruning's MAC covers; it is stable surface. As Canonical:
// each field an 8-byte big-endian length and the UTF-8 bytes, in the order the tag
// "audit.pruning.v1", run_at, prefix, cutoff, before_id, deleted (times as Canonical writes them,
// numbers in decimal).
func CanonicalPruning(p PruningRecord) []byte {
	tag := pruningTag
	runAt := p.RunAt.UTC().Format(atLayout)
	cutoff := p.Cutoff.UTC().Format(atLayout)
	before := strconv.FormatInt(p.BeforeID, 10)
	deleted := strconv.FormatInt(p.Deleted, 10)
	var b []byte
	for _, f := range []*string{&tag, &runAt, &p.Prefix, &cutoff, &before, &deleted} {
		b = appendField(b, f)
	}
	return b
}

// PruningMAC is the keyed hash of a pruning (no predecessor); nil without a key.
func PruningMAC(m MAC, p PruningRecord) []byte {
	if m == nil {
		return nil
	}
	return m.Sum(nil, CanonicalPruning(p))
}

// LongestRetention is the longest number of days any record is kept: the longest rule, or the
// rest's restDays (AUDIT_RETENTION_DAYS, 0 = unset) when longer. Without either nothing is pruned
// (false).
func LongestRetention(rules []Rule, restDays int) (int, bool) {
	longest := restDays
	for _, r := range rules {
		longest = max(longest, r.Days)
	}
	return longest, longest > 0
}

// ChainPruneCutoff is the time before which a chain row whose record is gone may be removed: the
// longest retention plus 30 days before now; false when nothing is pruned by retention (a gone
// record is then evidence, never removed).
func ChainPruneCutoff(now time.Time, rules []Rule, restDays int) (time.Time, bool) {
	days, ok := LongestRetention(rules, restDays)
	if !ok {
		return time.Time{}, false
	}
	return now.AddDate(0, 0, -(days + chainRowGrace)), true
}

// ChainRowPrunable says whether a chain row sealed for a record at at may be removed: its record is
// gone and at is before cutoff.
func ChainRowPrunable(at time.Time, recordGone bool, cutoff time.Time) bool {
	return recordGone && at.Before(cutoff)
}
