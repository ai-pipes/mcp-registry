// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The sealer's bounds: at most SealBatch records per pass; it looks at ids above the largest
// sealed one minus SealMargin and at records written in the last SealWindow, so a record committed
// late is sealed on a later pass; the daily catch-up scans CatchUpScan ids per read.
const (
	SealBatch   = 1000
	SealMargin  = int64(10000)
	SealWindow  = time.Hour
	CatchUpScan = 10000
)

// Audit actions of the chain.
const (
	ActionChainStarted = "audit.chain_started"
	ActionChainSegment = "audit.chain_segment"
	ActionPruned       = "audit.pruned"
)

// ErrHeadUnverified and ErrHeadKeyNotHeld are the sealer's refusals of a head it cannot trust
// (domain.HeadView.Judge with the held keys): one that does not verify, one whose segment was
// sealed with a key it does not hold. Nothing is sealed, and the retention hold keeps every
// record, until the chain is repaired or the key is configured.
var (
	ErrHeadUnverified = errors.New("audit export: the chain head does not verify")
	ErrHeadKeyNotHeld = errors.New("audit export: the chain head was sealed with a key that is not configured")
)

// headFingerprint is the head segment's fingerprint (nil before the first seal or unkeyed).
func headFingerprint(h Head) *string {
	if h.Segment == nil {
		return nil
	}
	return h.Segment.Fingerprint
}

// headRefusal is the error of a verdict (nil for a trusted head).
func headRefusal(v domain.HeadVerdict) error {
	switch v {
	case domain.HeadTrusted:
		return nil
	case domain.HeadKeyNotHeld:
		return ErrHeadKeyNotHeld
	default:
		return ErrHeadUnverified
	}
}

// SealPass seals the records the window shows unsealed (at most SealBatch) in the order read,
// after the chain's head: the number sealed. The sealing is a trace of its own; a pass that finds
// nothing is none.
func SealPass(ctx context.Context, d Deps) (sealed int, err error) {
	recs, err := d.Journal.Unsealed(ctx, SealWindow, SealMargin, SealBatch)
	if err != nil || len(recs) == 0 {
		return 0, err
	}
	ctx, span := kernel.TracerOr(d.Tracer).StartRoot(ctx, "audit_export.seal", kernel.SpanInternal, kernel.TraceContext{},
		kernel.AttrInt("mcp_registry.records", int64(len(recs))))
	failure := failurePanic
	defer func() { endSpan(ctx, span, failure, err) }()
	sealed, err = d.Chain.Append(ctx, recs, d.plan)
	failure = ""
	return sealed, err
}

// CatchUp seals every record still without a chain entry anywhere in the log, in passes of at
// most SealBatch records over reads of CatchUpScan ids: the number sealed.
func CatchUp(ctx context.Context, d Deps) (int, error) {
	return catchUp(ctx, d, CatchUpScan, SealBatch)
}

func catchUp(ctx context.Context, d Deps, scan, batch int) (int, error) {
	total := 0
	var after int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		recs, next, err := d.Journal.UnsealedAnywhere(ctx, after, scan)
		if err != nil {
			return total, err
		}
		for len(recs) > 0 {
			chunk := recs[:min(batch, len(recs))]
			recs = recs[len(chunk):]
			n, err := d.Chain.Append(ctx, chunk, d.plan)
			total += n
			if err != nil {
				return total, err
			}
		}
		if next == after {
			return total, nil
		}
		after = next
	}
}

// plan seals fresh after head: a segment first when the key changed (or on the very first seal),
// audit.chain_started on the first seal ever, audit.chain_segment on a later segment.
func (d Deps) plan(head Head, fresh []domain.Record) (Plan, error) {
	fp := d.fingerprint()
	if err := headRefusal(head.Judge(d.held())); err != nil {
		return Plan{}, err
	}
	at := d.Clock.Now().UTC().Truncate(time.Microsecond)
	p := Plan{At: at, NewSegment: domain.NeedsSegment(head.Segment != nil, headFingerprint(head), fp), Fingerprint: fp}
	prev := head.Hash
	if p.NewSegment {
		prev = domain.SegmentStart(d.MAC)
	}
	seq := head.Seq + 1
	if p.NewSegment && d.MAC != nil {
		mac := d.MAC
		p.SegmentMAC = func(id int64) []byte { return domain.KeyedMAC(mac, domain.CanonicalSegment(id, seq, fp, at)) }
	}
	p.Rows = domain.Seal(d.MAC, prev, seq, fresh, at)
	last := p.Rows[len(p.Rows)-1]
	p.HeadMAC = domain.KeyedMAC(d.MAC, domain.CanonicalHead(last.Seq, last.Hash))
	switch {
	case head.Seq == 0:
		p.Audit = []kernel.AuditEntry{{Action: ActionChainStarted, Meta: map[string]any{"fromId": fresh[0].ID}}}
	case p.NewSegment:
		p.Audit = []kernel.AuditEntry{{Action: ActionChainSegment, Meta: map[string]any{"fromSeq": seq}}}
	}
	return p, nil
}
