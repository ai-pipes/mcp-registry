// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"time"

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

// The problems: a record that differs from its seal (or a chain row whose own metadata does not
// verify, or one outside every segment), a sealed record gone without a recorded pruning covering
// it, a missing chain entry or a head that does not match the chain's end, a record never sealed,
// a recorded pruning whose MAC does not verify, a segment whose row does not verify or that no
// audit.chain_segment record announces, an anchor whose MAC does not verify.
const (
	ProblemChanged        ProblemKind = "changed"
	ProblemDeleted        ProblemKind = "deleted"
	ProblemChainBroken    ProblemKind = "chain_broken"
	ProblemUnsealed       ProblemKind = "unsealed"
	ProblemChangedPruning ProblemKind = "changed_pruning"
	ProblemChangedSegment ProblemKind = "changed_segment"
	ProblemChangedAnchor  ProblemKind = "changed_anchor"
)

// Problem is one finding: Seq and AuditID of a chain row (Seq alone for a broken chain, the
// segment's from_seq for a changed segment, AuditID alone for an unsealed record), PruningID of a
// changed pruning.
type Problem struct {
	Kind      ProblemKind
	Seq       int64
	AuditID   int64
	PruningID int64
}

// SegmentStatus is a segment the verification walked through (or the anchor's, when its key was
// needed and not given).
type SegmentStatus struct {
	FromSeq int64
	Check   domain.SegmentCheck
}

// Report is what a verification found: the chain rows read from the anchor on (Sealed), those
// whose record matched its seal (Verified), those whose record a recorded pruning removed
// (Pruned), the records without a chain row (Unsealed), the segments in chain order, the first
// MaxProblems problems in the order found and the number of the others (More). Failures counts
// every problem but an unsealed record, listed or not.
type Report struct {
	Sealed, Verified, Pruned, Unsealed int64
	Segments                           []SegmentStatus
	Problems                           []Problem
	More                               int64
	Failures                           int64
}

// Failed says whether the chain does not verify: a problem other than an unsealed record, or a
// segment that could not be verified (its key not given, or sealed without a key), so a stretch
// nobody could check never passes silently. Unsealed records alone do not fail it.
func (r Report) Failed() bool {
	if r.Failures > 0 {
		return true
	}
	for _, s := range r.Segments {
		if s.Check != domain.SegmentVerified {
			return true
		}
	}
	return false
}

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

// Verify walks the chain from the anchor within one snapshot, judging it with the keys given (by
// their fingerprint). Before the walk: the anchor's MAC, each keyed segment's row (seg_mac) and
// each recorded pruning's MAC. Each row: its metadata (row_mac; a row that fails it is changed,
// and a gone record behind it deleted, never excused); a record present is checked against its
// seal after its predecessor's stored hash (a keyed segment starts from ZeroHash); a record gone
// is pruned when an accepted recorded pruning covers it, else deleted; a missing seq is a broken
// chain. After it: the state's head (seq, hash, head_mac) must be the chain's end, and every
// keyed segment after the first, and an unkeyed one after a keyed one, must be announced by an
// audit.chain_segment record. Then it lists the records without a chain row. It writes
// audit.verified with the counts.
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
		if err := w.capRuns(ctx, rd, batch); err != nil {
			return err
		}
		if err := w.chain(ctx, rd, batch); err != nil {
			return err
		}
		ids, extra, err := w.unsealed(ctx, rd, scan)
		if err != nil {
			return err
		}
		w.announcements()
		for _, id := range ids {
			r.add(Problem{Kind: ProblemUnsealed, AuditID: id})
		}
		r.More += extra
		return nil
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
	r      *Report
	keys   map[string]domain.MAC
	segs   []domain.Segment
	runs   []domain.PruningRun
	anchor Mark
	// prune, when set, is the chain prune's scan: the walk stops once it closes.
	prune *pruneScan
	// anyKeyed: some segment was sealed with a key, so nothing unkeyed vouches for anything.
	anyKeyed bool
	// anchorTrusted is false when the anchor's MAC did not verify: its hash proves nothing.
	anchorTrusted bool
	// anchorVerified: no anchor, or its MAC verified under a given key; anchorUnheld is the
	// segment whose key was missing when the anchor was taken unverified.
	anchorVerified bool
	anchorUnheld   *int64
	// verifiedRuns are the accepted runs whose MAC verified under a given key (the chain prune
	// moves only over records these excuse); unheldJudge is the first segment that took a pruning
	// without its key.
	verifiedRuns []domain.PruningRun
	unheldJudge  *int64
	head         Mark
	listed       map[int64]bool // segments listed, by from_seq
	reported     map[int64]bool // segments reported changed, by from_seq
	announced    map[int64]bool // from_seq named by an audit.chain_segment record
	// prunedAnnouncements are the seqs of authenticated chain rows of audit.chain_segment records
	// that retention removed (their fromSeq can no longer be read).
	prunedAnnouncements []int64
}

func newWalk(ctx context.Context, rd ChainReader, keys map[string]domain.MAC, r *Report) (*walk, error) {
	w := &walk{r: r, keys: keys, listed: map[int64]bool{}, reported: map[int64]bool{}, announced: map[int64]bool{}}
	var err error
	if w.anchor, err = rd.Anchor(ctx); err != nil {
		return nil, err
	}
	if w.head, err = rd.Head(ctx); err != nil {
		return nil, err
	}
	if w.segs, err = rd.Segments(ctx); err != nil {
		return nil, err
	}
	prs, err := rd.Prunings(ctx)
	if err != nil {
		return nil, err
	}
	w.anyKeyed = slices.ContainsFunc(w.segs, func(s domain.Segment) bool { return s.Fingerprint != nil })
	w.anchorTrusted = w.judgeAnchor()
	for _, s := range w.segs {
		if m := w.keyOf(s.Fingerprint); m != nil && !domain.SegmentAuthentic(s, m) {
			w.changedSegment(s.FromSeq)
		}
	}
	var accepted, verified []domain.PruningRecord
	for _, p := range prs {
		if taken, checked := w.takePruning(p); taken {
			accepted = append(accepted, p.Pruning)
			if checked {
				verified = append(verified, p.Pruning)
			}
			continue
		}
		r.add(Problem{Kind: ProblemChangedPruning, PruningID: p.ID})
	}
	w.runs, w.verifiedRuns = domain.RunsOf(accepted), domain.RunsOf(verified)
	return w, nil
}

// capRuns caps each accepted run's BeforeID one above the largest audit id sealed at or before it,
// counting only the rows after the anchor whose metadata (row_mac, sealed_at included) verified
// under a given key, or that lie in a segment nobody can check (listed as not verified, so the run
// fails anyway, without a line per pruned record): no run removed a record sealed after it. A pass over the chain of its own,
// since a run must be capped before the first missing record is judged.
func (w *walk) capRuns(ctx context.Context, rd ChainReader, batch int) error {
	if len(w.runs) == 0 {
		return nil
	}
	through := make([]int64, len(w.runs))
	at := map[int64]int{}
	for i, run := range w.runs {
		at[run.At.UnixNano()] = i
	}
	after := w.anchor.Seq
	for {
		rows, err := rd.ChainAfter(ctx, after, batch)
		if err != nil {
			return err
		}
		for _, e := range rows {
			if c := w.rowCheck(e); c != rowVerified && c != rowUnchecked {
				continue
			}
			for i, run := range w.runs {
				if !run.At.Before(e.SealedAt) {
					through[i] = max(through[i], e.AuditID)
				}
			}
		}
		if len(rows) < batch {
			break
		}
		after = rows[len(rows)-1].Seq
	}
	for i := range w.runs {
		w.runs[i] = w.runs[i].Capped(through[i])
	}
	for i, run := range w.verifiedRuns {
		w.verifiedRuns[i] = run.Capped(through[at[run.At.UnixNano()]])
	}
	return nil
}

// rowState is what a chain row's own metadata says.
type rowState int

const (
	rowOutside    rowState = iota // in no segment
	rowUnchecked                  // in a segment nobody can check (unkeyed, or its key not given)
	rowVerified                   // its row_mac verified
	rowChangedRow                 // its row_mac did not verify
)

// rowCheck judges a chain row's metadata by its segment's key.
func (w *walk) rowCheck(e ChainEntry) rowState {
	i := domain.SegmentHolding(w.segs, e.Seq)
	if i < 0 {
		return rowOutside
	}
	mac := w.keyOf(w.segs[i].Fingerprint)
	switch {
	case mac == nil:
		return rowUnchecked
	case domain.MACMatches(mac, domain.CanonicalRow(e.Seq, e.AuditID, e.At, e.Action, e.Hash, e.SealedAt), e.RowMAC):
		return rowVerified
	default:
		return rowChangedRow
	}
}

// takePruning judges a recorded pruning by the segments around its run (chosen by created_at,
// which seg_mac covers for a keyed segment): taken when one of them accepts it, and a segment that
// took it without verifying its MAC (its key not given, or unkeyed while no segment is keyed) is
// listed as not verified, behind the anchor or not, so the run fails. checked says its MAC verified.
func (w *walk) takePruning(p StoredPruning) (taken, checked bool) {
	around := domain.SegmentsAround(w.segs, p.Pruning.RunAt)
	judges := make([]domain.PruningJudge, len(around))
	for k, i := range around {
		fp := w.segs[i].Fingerprint
		judges[k] = domain.PruningJudge{Keyed: fp != nil, MAC: w.keyOf(fp)}
	}
	j := domain.JudgePruning(p.Pruning, p.MAC, judges, w.anyKeyed)
	if j < 0 {
		return false, false
	}
	s := w.segs[around[j]]
	if judges[j].MAC != nil {
		return true, true
	}
	w.list(s, domain.SegmentCheckOf(s.Fingerprint, false))
	if s.Fingerprint != nil && w.unheldJudge == nil {
		w.unheldJudge = &s.FromSeq
	}
	return true, false
}

// pruneScan is the chain prune's use of the walk (with the held keys): the contiguous rows from a
// verified anchor that the walk judged with no problem, whose metadata verified under a held key,
// whose record is gone and judged pruned by a run whose MAC verified under a held key, and that
// are older than the cutoff. It closes at the first row that is not such: failed when that row (or
// the chain before the first row) has a problem; stopAt the segment whose key is not held (or that
// was sealed without a key, stopUnkeyed) when that is what stopped it (the row's own segment, the judge of the run that excused it, or the
// segment that took the anchor).
type pruneScan struct {
	cutoff time.Time
	limit  *int64 // rows after this seq stay (the slowest configured sink's position); nil: none
	open   bool
	failed bool
	stopAt *int64
	// stopUnkeyed: the segment of stopAt was sealed without a key.
	stopUnkeyed bool
	seq         int64
	hash        []byte
}

func (p *pruneScan) judge(w *walk, e ChainEntry, failures, pruned int64) {
	if p.limit != nil && e.Seq > *p.limit {
		p.open = false
		return
	}
	c := w.rowCheck(e)
	switch {
	case w.r.Failures != failures:
		p.open, p.failed = false, true
	case c == rowUnchecked:
		i := domain.SegmentHolding(w.segs, e.Seq)
		p.open, p.stopAt, p.stopUnkeyed = false, &w.segs[i].FromSeq, w.segs[i].Fingerprint == nil
	case c != rowVerified || w.r.Pruned != pruned+1 || !domain.ChainRowPrunable(e.At, true, p.cutoff):
		p.open = false
	case domain.JudgeMissing(e.AuditID, e.At, e.Action, e.SealedAt, w.verifiedRuns) != domain.VerdictPruned:
		p.open, p.stopAt = false, w.unheldJudge
	default:
		p.seq, p.hash = e.Seq, e.Hash
	}
}

// keyOf is the given key of a fingerprint (nil: unkeyed or not given).
func (w *walk) keyOf(fp *string) domain.MAC {
	if fp == nil {
		return nil
	}
	return w.keys[*fp]
}

func (w *walk) changedSegment(fromSeq int64) {
	if w.reported[fromSeq] {
		return
	}
	w.reported[fromSeq] = true
	w.r.add(Problem{Kind: ProblemChangedSegment, Seq: fromSeq})
}

func (w *walk) list(s domain.Segment, check domain.SegmentCheck) {
	if w.listed[s.FromSeq] {
		return
	}
	w.listed[s.FromSeq] = true
	w.r.Segments = append(w.r.Segments, SegmentStatus{FromSeq: s.FromSeq, Check: check})
}

// judgeAnchor judges the anchor's MAC by the keys of the segments from the anchor's on (the chain
// prune ran with the key of one of them): one verifies it; with none of their keys given it is
// taken unverified and the first such segment is listed as not verified; without a MAC it is taken
// only while no segment anywhere was sealed with a key (that unkeyed segment listed). Otherwise it
// is changed and its hash is not used.
func (w *walk) judgeAnchor() bool {
	a := w.anchor
	if a.Seq == 0 {
		w.anchorVerified = true
		return true
	}
	from := domain.SegmentHolding(w.segs, a.Seq)
	if from >= 0 {
		data := domain.CanonicalAnchor(a.Seq, a.Hash)
		unkeyed, missing := -1, -1
		for i := from; i < len(w.segs); i++ {
			fp := w.segs[i].Fingerprint
			m := w.keyOf(fp)
			switch {
			case fp == nil:
				if unkeyed < 0 {
					unkeyed = i
				}
			case m == nil:
				if missing < 0 {
					missing = i
				}
			case domain.MACMatches(m, data, a.MAC):
				w.anchorVerified = true
				return true
			}
		}
		if a.MAC == nil && unkeyed >= 0 && !w.anyKeyed {
			w.list(w.segs[unkeyed], domain.SegmentNoHash)
			return true
		}
		if a.MAC != nil && missing >= 0 {
			w.list(w.segs[missing], domain.SegmentKeyNotGiven)
			w.anchorUnheld = &w.segs[missing].FromSeq
			return true
		}
	}
	w.r.add(Problem{Kind: ProblemChangedAnchor})
	return false
}

// chain reads the rows after the anchor in batches and judges each, then the head.
func (w *walk) chain(ctx context.Context, rd ChainReader, batch int) error {
	expected := w.anchor.Seq + 1
	prev, prevKnown := w.anchor.Hash, w.anchor.Seq > 0 && w.anchorTrusted
	lastSeq, lastHash := w.anchor.Seq, w.anchor.Hash
	after := w.anchor.Seq
	if err := w.behindAnchor(ctx, rd, batch); err != nil {
		return err
	}
	if w.prune != nil {
		// The chain prune moves nothing over a chain that already fails before its first row, nor
		// from an anchor no held key verifies.
		switch {
		case w.r.Failures > 0:
			w.prune.open, w.prune.failed = false, true
			return nil
		case !w.anchorVerified:
			w.prune.open, w.prune.stopAt = false, w.anchorUnheld
			return nil
		}
	}
	for {
		rows, err := rd.ChainAfter(ctx, after, batch)
		if err != nil {
			return err
		}
		for _, e := range rows {
			failures, pruned := w.r.Failures, w.r.Pruned
			if e.Seq != expected {
				w.r.add(Problem{Kind: ProblemChainBroken, Seq: expected})
				prevKnown = false
			}
			keyed, hashed := w.row(e, &prev, &prevKnown)
			// A keyed row without a hash leaves its successor without a predecessor to check by.
			prev, prevKnown = e.Hash, hashed && (!keyed || e.Hash != nil)
			expected, lastSeq, lastHash = e.Seq+1, e.Seq, e.Hash
			if w.prune != nil {
				w.prune.judge(w, e, failures, pruned)
				if !w.prune.open {
					return nil
				}
			}
		}
		if len(rows) < batch {
			break
		}
		after = rows[len(rows)-1].Seq
	}
	if w.prune != nil {
		return nil
	}
	slices.SortFunc(w.r.Segments, func(a, b SegmentStatus) int { return cmp.Compare(a.FromSeq, b.FromSeq) })
	switch {
	case w.head.Seq >= expected:
		w.r.add(Problem{Kind: ProblemChainBroken, Seq: expected})
	case w.head.Seq != lastSeq || !bytes.Equal(w.head.Hash, lastHash) || !w.headAuthentic():
		w.r.add(Problem{Kind: ProblemChainBroken, Seq: lastSeq + 1})
	}
	return nil
}

// headAuthentic judges head_mac by the key of the head's segment (unkeyed or not given: nothing to
// judge by; the segment's line says so).
func (w *walk) headAuthentic() bool {
	if w.head.Seq == 0 {
		return true
	}
	i := domain.SegmentHolding(w.segs, w.head.Seq)
	if i < 0 {
		return false
	}
	m := w.keyOf(w.segs[i].Fingerprint)
	return m == nil || domain.MACMatches(m, domain.CanonicalHead(w.head.Seq, w.head.Hash), w.head.MAC)
}

// behindAnchor judges the rows the chain prune left at or behind the anchor (normally none): each
// one's metadata must verify (else changed; one in no segment is changed too), and the one at the
// anchor must carry the anchor's hash (else a broken chain).
func (w *walk) behindAnchor(ctx context.Context, rd ChainReader, batch int) error {
	var after int64
	for after < w.anchor.Seq {
		rows, err := rd.ChainAfter(ctx, after, batch)
		if err != nil {
			return err
		}
		for _, e := range rows {
			if e.Seq > w.anchor.Seq {
				return nil
			}
			if c := w.rowCheck(e); c == rowOutside || c == rowChangedRow {
				w.r.add(Problem{Kind: ProblemChanged, Seq: e.Seq, AuditID: e.AuditID})
			}
			if e.Seq == w.anchor.Seq && !bytes.Equal(e.Hash, w.anchor.Hash) {
				w.r.add(Problem{Kind: ProblemChainBroken, Seq: e.Seq})
			}
		}
		if len(rows) < batch {
			return nil
		}
		after = rows[len(rows)-1].Seq
	}
	return nil
}

// row judges one chain row; it reports whether the row is in a keyed segment and whether its
// stored hash may serve its successor (false when the row lies outside every segment).
func (w *walk) row(e ChainEntry, prev *[]byte, prevKnown *bool) (keyed, ok bool) {
	w.r.Sealed++
	i := domain.SegmentHolding(w.segs, e.Seq)
	if i < 0 {
		w.r.add(Problem{Kind: ProblemChanged, Seq: e.Seq, AuditID: e.AuditID})
		return false, false
	}
	s := w.segs[i]
	mac := w.keyOf(s.Fingerprint)
	keyed = s.Fingerprint != nil
	w.list(s, domain.SegmentCheckOf(s.Fingerprint, mac != nil))
	if e.Seq == s.FromSeq {
		*prev, *prevKnown = domain.SegmentStart(mac), true
	}
	checkable := keyed && mac != nil
	if w.rowCheck(e) == rowChangedRow {
		kind := ProblemChanged
		if e.Record == nil {
			kind = ProblemDeleted
		}
		w.r.add(Problem{Kind: kind, Seq: e.Seq, AuditID: e.AuditID})
		return keyed, true
	}
	announcement := e.Action == ActionChainSegment
	switch {
	case e.Record == nil:
		if domain.JudgeMissing(e.AuditID, e.At, e.Action, e.SealedAt, w.runs) != domain.VerdictPruned {
			w.r.add(Problem{Kind: ProblemDeleted, Seq: e.Seq, AuditID: e.AuditID})
			return keyed, true
		}
		w.r.Pruned++
		if announcement && checkable {
			w.prunedAnnouncements = append(w.prunedAnnouncements, e.Seq)
		}
	case !checkable, !*prevKnown:
	case domain.HashMatches(mac, *prev, *e.Record, e.Hash):
		w.r.Verified++
		w.announce(announcement, e.Record)
	default:
		w.r.add(Problem{Kind: ProblemChanged, Seq: e.Seq, AuditID: e.AuditID})
	}
	return keyed, true
}

func (w *walk) announce(announcement bool, r *domain.Record) {
	if !announcement || r.Action != ActionChainSegment {
		return
	}
	if from, ok := domain.ChainSegmentFrom(r.MetaText); ok {
		w.announced[from] = true
	}
}

// announcements reports, as changed, every unkeyed segment after a keyed one (behind the anchor or
// not), and every keyed segment after the first, not wholly behind the anchor, that no
// authenticated audit.chain_segment names: none sealed and verified under a given key, and no
// authenticated row of one that retention removed sealed at or after its start. An unsealed
// record, or one in a segment nobody can check, announces nothing.
func (w *walk) announcements() {
	keyedBefore := false
	for i, s := range w.segs {
		if s.Fingerprint == nil {
			if keyedBefore {
				w.changedSegment(s.FromSeq)
			}
			continue
		}
		keyedBefore = true
		if i == 0 || s.FromSeq <= w.anchor.Seq || w.announced[s.FromSeq] {
			continue
		}
		if slices.ContainsFunc(w.prunedAnnouncements, func(seq int64) bool { return seq >= s.FromSeq }) {
			continue
		}
		w.changedSegment(s.FromSeq)
	}
}

// unsealed counts the records without a chain row, keeping the first MaxProblems ids (the others
// counted in extra).
func (w *walk) unsealed(ctx context.Context, rd ChainReader, scan int) (ids []int64, extra int64, err error) {
	var after int64
	for {
		recs, next, err := rd.UnsealedRecords(ctx, after, scan)
		if err != nil {
			return nil, 0, err
		}
		for i := range recs {
			w.r.Unsealed++
			if len(ids) < MaxProblems {
				ids = append(ids, recs[i].ID)
				continue
			}
			extra++
		}
		if next == after {
			return ids, extra, nil
		}
		after = next
	}
}
