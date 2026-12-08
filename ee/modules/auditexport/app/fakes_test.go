// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
)

// fakeLog is platform.audit_log and the module's tables in memory: the journal and the chain store
// over one state.
type fakeLog struct {
	mu        sync.Mutex
	records   []domain.Record // committed, any id order
	chain     []domain.Sealed
	segments  []fakeSegment
	head      Head  // the state's seq and hash
	stateSeg  int64 // the state's segment id (0: none)
	prunings  []domain.PruningRecord
	macs      [][]byte
	audit     []kernel.AuditEntry
	anchor    *domain.Sealed
	anchorMAC []byte
	headMAC   []byte
	// failOn names the one reader call that fails (with errStore) when set.
	failOn   string
	err      error // returned by every call when set
	sinks    map[string]*fakeSink
	sinkFail string // the one sink store call that fails (with errStore) when set
	lastScan struct {
		window time.Duration
		margin int64
		limit  int
	}
}

type fakeSegment struct {
	id          int64
	mac         []byte
	fromSeq     int64
	fingerprint *string
	createdAt   time.Time
}

func (f *fakeLog) add(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		f.records = append(f.records, domain.Record{ID: id, At: time.Unix(id, 0).UTC(), Action: "x"})
	}
}

func (f *fakeLog) sealed(id int64) bool {
	for _, s := range f.chain {
		if s.Record.ID == id {
			return true
		}
	}
	return false
}

func (f *fakeLog) maxSealed() int64 {
	var m int64
	for _, s := range f.chain {
		m = max(m, s.Record.ID)
	}
	return m
}

func (f *fakeLog) Unsealed(_ context.Context, window time.Duration, margin int64, limit int) ([]domain.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.lastScan.window, f.lastScan.margin, f.lastScan.limit = window, margin, limit
	from := f.maxSealed() - margin
	var out []domain.Record
	for _, r := range f.records {
		if r.ID > from && !f.sealed(r.ID) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b domain.Record) int { return int(a.ID - b.ID) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeLog) UnsealedAnywhere(_ context.Context, afterID int64, scan int) ([]domain.Record, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, 0, f.err
	}
	all := slices.Clone(f.records)
	slices.SortFunc(all, func(a, b domain.Record) int { return int(a.ID - b.ID) })
	next := afterID
	var out []domain.Record
	n := 0
	for _, r := range all {
		if r.ID <= afterID {
			continue
		}
		if n == scan {
			break
		}
		n++
		next = r.ID
		if !f.sealed(r.ID) {
			out = append(out, r)
		}
	}
	return out, next, nil
}

func (f *fakeLog) Newest(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	var m int64
	for _, r := range f.records {
		m = max(m, r.ID)
	}
	return m, nil
}

func (f *fakeLog) Append(_ context.Context, candidates []domain.Record, build func(Head, []domain.Record) (Plan, error)) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	var fresh []domain.Record
	for _, r := range candidates {
		if !f.sealed(r.ID) {
			fresh = append(fresh, r)
		}
	}
	if len(fresh) == 0 {
		return 0, nil
	}
	p, err := build(f.view(), fresh)
	if err != nil {
		return 0, err
	}
	if p.NewSegment {
		id := int64(len(f.segments) + 1)
		seg := fakeSegment{id: id, fromSeq: f.head.Seq + 1, fingerprint: p.Fingerprint, createdAt: p.At}
		if p.SegmentMAC != nil {
			seg.mac = p.SegmentMAC(id)
		}
		f.segments = append(f.segments, seg)
		f.stateSeg = id
	}
	f.chain = append(f.chain, p.Rows...)
	last := p.Rows[len(p.Rows)-1]
	f.head.Seq, f.head.Hash = last.Seq, last.Hash
	f.head.MAC, f.headMAC = nil, p.HeadMAC
	f.audit = append(f.audit, p.Audit...)
	return len(p.Rows), nil
}

func (f *fakeLog) RecordPruned(_ context.Context, rows []domain.PruningRecord, macs [][]byte, audit []kernel.AuditEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.prunings = append(f.prunings, rows...)
	f.macs = append(f.macs, macs...)
	f.audit = append(f.audit, audit...)
	return nil
}

func (f *fakeLog) HeadView(context.Context) (Head, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Head{}, f.err
	}
	return f.view(), nil
}

// view is the head as the real store reads it: the state (f.head with f.headMAC), the last row
// with its segment, the anchor, and whether any segment is keyed.
func (f *fakeLog) view() Head {
	h := Head{Seq: f.head.Seq, Hash: f.head.Hash, MAC: f.headMAC}
	for _, g := range f.segments {
		if g.id == f.stateSeg {
			h.Segment = &domain.Segment{ID: g.id, FromSeq: g.fromSeq, Fingerprint: g.fingerprint, CreatedAt: g.createdAt, MAC: g.mac}
		}
	}
	h.AnySegment = len(f.segments) > 0
	if n := len(f.chain); n > 0 {
		s := f.chain[n-1]
		last := &domain.LastRow{Seq: s.Seq, AuditID: s.Record.ID, At: s.Record.At, Action: s.Record.Action, Hash: s.Hash, SealedAt: s.SealedAt, RowMAC: s.RowMAC}
		for _, g := range f.segments {
			if g.fromSeq <= s.Seq {
				last.SegmentID = g.id
			}
		}
		h.Last = last
	}
	if f.anchor != nil {
		h.AnchorSeq, h.AnchorHash, h.AnchorMAC = f.anchor.Seq, f.anchor.Hash, f.anchorMAC
	}
	h.AnyKeyed = slices.ContainsFunc(f.segments, func(g fakeSegment) bool { return g.fingerprint != nil })
	return h
}

func (f *fakeLog) DropThrough(_ context.Context, seq int64, hash, mac []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	var keep []domain.Sealed
	for _, s := range f.chain {
		if s.Seq > seq {
			keep = append(keep, s)
		}
	}
	f.chain = keep
	f.anchor = &domain.Sealed{Seq: seq, Hash: hash}
	f.anchorMAC = mac
	return nil
}

func (f *fakeLog) remove(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = slices.DeleteFunc(f.records, func(r domain.Record) bool { return slices.Contains(ids, r.ID) })
}

var errStore = errors.New("store down")

// testMAC is a plain concatenation (enough to see what a hash depends on).
type testMAC struct{}

func (testMAC) Sum(prev, data []byte) []byte {
	return append(append([]byte("mac:"), prev...), data...)
}

// testKeys are the test keys by fingerprint.
var testKeys = map[string]domain.MAC{"k1": testMAC{}, "k2": newMAC{}, "fp": testMAC{}, "fp1": testMAC{}}

func depsOver(f *fakeLog, keyed bool, fingerprint string) Deps {
	d := Deps{Journal: f, Chain: f, Verify: f, Clock: kernel.FixedClock{T: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}}
	if keyed {
		d.MAC, d.KeyFingerprint = testMAC{}, fingerprint
	}
	return d
}

func fixedAt(t time.Time) kernel.Clock { return kernel.FixedClock{T: t} }
