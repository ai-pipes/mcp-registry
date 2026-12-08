// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// ActionVerified is the record a verification writes (meta: its counts).
const ActionVerified = "audit.verified"

// VerifyBatch is how many chain rows verification reads at a time; MaxProblems how many problems a
// report lists (the rest are counted in More).
const (
	VerifyBatch = 5000
	MaxProblems = 100
)

// ProblemKind is what is wrong.
type ProblemKind string

// The problems: a record that differs from its seal, a sealed record gone without a recorded
// pruning covering it, a missing chain entry, a record never sealed, a recorded pruning whose MAC
// does not verify.
const (
	ProblemChanged        ProblemKind = "changed"
	ProblemDeleted        ProblemKind = "deleted"
	ProblemChainBroken    ProblemKind = "chain_broken"
	ProblemUnsealed       ProblemKind = "unsealed"
	ProblemChangedPruning ProblemKind = "changed_pruning"
)

// Problem is one finding: Seq and AuditID of a chain row (Seq alone for a broken chain, AuditID
// alone for an unsealed record), PruningID of a changed pruning.
type Problem struct {
	Kind      ProblemKind
	Seq       int64
	AuditID   int64
	PruningID int64
}

// SegmentStatus is a segment the verification walked through.
type SegmentStatus struct {
	FromSeq int64
	Check   domain.SegmentCheck
}

// Report is what a verification found: the chain rows read from the anchor on (Sealed), those
// whose record matched its seal (Verified), those whose record a recorded pruning removed
// (Pruned), the records without a chain row (Unsealed), the segments in chain order, the first
// MaxProblems problems in the order found and the number of the others (More). Failures counts
// every changed, deleted, broken and changed-pruning problem, listed or not.
type Report struct {
	Sealed, Verified, Pruned, Unsealed int64
	Segments                           []SegmentStatus
	Problems                           []Problem
	More                               int64
	Failures                           int64
}

// Failed says whether the chain does not verify: something was changed, deleted or broken.
// Unsealed records and segments that could not be verified alone do not fail it.
func (r Report) Failed() bool { return r.Failures > 0 }

func (r *Report) add(p Problem) {
	if p.Kind != ProblemUnsealed {
		r.Failures++
	}
	if len(r.Problems) < MaxProblems {
		r.Problems = append(r.Problems, p)
		return
	}
	r.More++
}

// Verify walks the chain from the anchor within one snapshot, judging each row with the keys
// given (by their fingerprint): a record present is verified against its seal after its
// predecessor's stored hash (a keyed segment starts from ZeroHash) when its segment's key is given;
// a record gone is pruned when an accepted recorded pruning covers it, else deleted; a missing
// seq is a broken chain. Then it lists the records without a chain row. It writes audit.verified
// with the counts.
func Verify(ctx context.Context, d Deps, keys map[string]domain.MAC) (Report, error) {
	return verify(ctx, d, keys, VerifyBatch, CatchUpScan)
}

func verify(ctx context.Context, d Deps, keys map[string]domain.MAC, batch, scan int) (Report, error) {
	var r Report
	err := d.Verify.InSnapshot(ctx, func(rd ChainReader) error {
		w, err := newWalk(ctx, rd, keys, &r)
		if err != nil {
			return err
		}
		if err := w.chain(ctx, rd, batch); err != nil {
			return err
		}
		return unsealed(ctx, rd, scan, &r)
	})
	if err != nil {
		return Report{}, err
	}
	if err := d.Audit.Record(ctx, kernel.AuditEntry{Action: ActionVerified, Meta: map[string]any{
		"sealed": r.Sealed, "verified": r.Verified, "pruned": r.Pruned, "unsealed": r.Unsealed,
		"problems": int64(len(r.Problems)) + r.More,
	}}); err != nil {
		return Report{}, err
	}
	return r, nil
}

// walk is the state of the chain walk.
type walk struct {
	r          *Report
	keys       map[string]domain.MAC
	segs       []domain.Segment
	runs       []domain.PruningRun
	anchor     int64
	anchorHash []byte
	last       int64
}

func newWalk(ctx context.Context, rd ChainReader, keys map[string]domain.MAC, r *Report) (*walk, error) {
	w := &walk{r: r, keys: keys}
	var err error
	if w.anchor, w.anchorHash, err = rd.Anchor(ctx); err != nil {
		return nil, err
	}
	if w.last, err = rd.LastSeq(ctx); err != nil {
		return nil, err
	}
	if w.segs, err = rd.Segments(ctx); err != nil {
		return nil, err
	}
	prs, err := rd.Prunings(ctx)
	if err != nil {
		return nil, err
	}
	var accepted []domain.PruningRecord
	for _, p := range prs {
		if domain.PruningAccepted(p.Pruning, p.MAC, w.judges(p.Pruning)) {
			accepted = append(accepted, p.Pruning)
			continue
		}
		r.add(Problem{Kind: ProblemChangedPruning, PruningID: p.ID})
	}
	w.runs = domain.RunsOf(accepted)
	return w, nil
}

// judges are the segments that may have keyed p, with their keys when given.
func (w *walk) judges(p domain.PruningRecord) []domain.PruningJudge {
	var out []domain.PruningJudge
	for _, i := range domain.SegmentsAround(w.segs, p.RunAt) {
		fp := w.segs[i].Fingerprint
		j := domain.PruningJudge{Keyed: fp != nil}
		if fp != nil {
			j.MAC = w.keys[*fp]
		}
		out = append(out, j)
	}
	return out
}

// chain reads the rows after the anchor in batches and judges each.
func (w *walk) chain(ctx context.Context, rd ChainReader, batch int) error {
	expected := w.anchor + 1
	prev, prevKnown := w.anchorHash, w.anchor > 0
	seg := -1
	after := w.anchor
	for {
		rows, err := rd.ChainAfter(ctx, after, batch)
		if err != nil {
			return err
		}
		for _, e := range rows {
			if e.Seq != expected {
				w.r.add(Problem{Kind: ProblemChainBroken, Seq: expected})
				prevKnown = false
			}
			var mac domain.MAC
			keyed := false
			if i := domain.SegmentHolding(w.segs, e.Seq); i >= 0 {
				s := w.segs[i]
				if s.Fingerprint != nil {
					keyed, mac = true, w.keys[*s.Fingerprint]
				}
				if i != seg {
					seg = i
					w.r.Segments = append(w.r.Segments, SegmentStatus{FromSeq: s.FromSeq, Check: domain.SegmentCheckOf(s.Fingerprint, mac != nil)})
				}
				if e.Seq == s.FromSeq {
					prev, prevKnown = domain.SegmentStart(mac), true
				}
			}
			w.judge(e, keyed, mac, prev, prevKnown)
			// A keyed row without a hash leaves its successor without a predecessor to check by.
			prev, prevKnown, expected = e.Hash, !keyed || e.Hash != nil, e.Seq+1
		}
		if len(rows) < batch {
			break
		}
		after = rows[len(rows)-1].Seq
	}
	if w.last >= expected {
		w.r.add(Problem{Kind: ProblemChainBroken, Seq: expected})
	}
	return nil
}

// judge is one row's verdict: a record gone is pruned or deleted; a present one in a keyed
// segment whose key was given is verified or changed (unless its predecessor is unknown).
func (w *walk) judge(e ChainEntry, keyed bool, mac domain.MAC, prev []byte, prevKnown bool) {
	w.r.Sealed++
	switch {
	case e.Record == nil:
		if domain.JudgeMissing(e.AuditID, e.At, e.Action, w.runs) == domain.VerdictPruned {
			w.r.Pruned++
			return
		}
		w.r.add(Problem{Kind: ProblemDeleted, Seq: e.Seq, AuditID: e.AuditID})
	case !keyed || mac == nil || !prevKnown:
	case domain.HashMatches(mac, prev, *e.Record, e.Hash):
		w.r.Verified++
	default:
		w.r.add(Problem{Kind: ProblemChanged, Seq: e.Seq, AuditID: e.AuditID})
	}
}

// unsealed lists the records without a chain row, in id order.
func unsealed(ctx context.Context, rd ChainReader, scan int, r *Report) error {
	var after int64
	for {
		ids, next, err := rd.UnsealedIDs(ctx, after, scan)
		if err != nil {
			return err
		}
		for _, id := range ids {
			r.Unsealed++
			r.add(Problem{Kind: ProblemUnsealed, AuditID: id})
		}
		if next == after {
			return nil
		}
		after = next
	}
}
