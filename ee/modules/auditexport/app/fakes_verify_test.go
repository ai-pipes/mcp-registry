// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"slices"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// The fake log is also the verifier's snapshot: it reads the same state.

func (f *fakeLog) InSnapshot(_ context.Context, fn func(ChainReader) error) error {
	if f.failOn == "snapshot" {
		return errStore
	}
	return fn(f)
}

func (f *fakeLog) fail(call string) error {
	if f.failOn == call {
		return errStore
	}
	return nil
}

func (f *fakeLog) Anchor(context.Context) (int64, []byte, error) {
	if err := f.fail("anchor"); err != nil {
		return 0, nil, err
	}
	if f.anchor == nil {
		return 0, nil, nil
	}
	return f.anchor.Seq, f.anchor.Hash, nil
}

func (f *fakeLog) LastSeq(context.Context) (int64, error) {
	return f.head.Seq, f.fail("last")
}

func (f *fakeLog) Segments(context.Context) ([]domain.Segment, error) {
	if err := f.fail("segments"); err != nil {
		return nil, err
	}
	out := make([]domain.Segment, len(f.segments))
	for i, s := range f.segments {
		out[i] = domain.Segment{FromSeq: s.fromSeq, Fingerprint: s.fingerprint, CreatedAt: s.createdAt}
	}
	return out, nil
}

func (f *fakeLog) Prunings(context.Context) ([]StoredPruning, error) {
	if err := f.fail("prunings"); err != nil {
		return nil, err
	}
	out := make([]StoredPruning, len(f.prunings))
	for i, p := range f.prunings {
		out[i] = StoredPruning{ID: int64(i + 1), Pruning: p, MAC: f.macs[i]}
	}
	return out, nil
}

func (f *fakeLog) ChainAfter(_ context.Context, afterSeq int64, limit int) ([]ChainEntry, error) {
	if err := f.fail("chain"); err != nil {
		return nil, err
	}
	var out []ChainEntry
	for _, s := range f.chain {
		if s.Seq <= afterSeq {
			continue
		}
		if len(out) == limit {
			break
		}
		e := ChainEntry{Seq: s.Seq, AuditID: s.Record.ID, At: s.Record.At, Action: s.Record.Action, Hash: s.Hash}
		if i := slices.IndexFunc(f.records, func(r domain.Record) bool { return r.ID == s.Record.ID }); i >= 0 {
			r := f.records[i]
			e.Record = &r
		}
		out = append(out, e)
	}
	return out, nil
}

func (f *fakeLog) UnsealedIDs(ctx context.Context, afterID int64, scan int) ([]int64, int64, error) {
	if err := f.fail("unsealed"); err != nil {
		return nil, 0, err
	}
	recs, next, err := f.UnsealedAnywhere(ctx, afterID, scan)
	ids := make([]int64, len(recs))
	for i, r := range recs {
		ids[i] = r.ID
	}
	return ids, next, err
}

// fakeAudit records what Verify writes.
type fakeAudit struct {
	entries []kernel.AuditEntry
	err     error
}

func (a *fakeAudit) Record(_ context.Context, e kernel.AuditEntry) error {
	if a.err != nil {
		return a.err
	}
	a.entries = append(a.entries, e)
	return nil
}
