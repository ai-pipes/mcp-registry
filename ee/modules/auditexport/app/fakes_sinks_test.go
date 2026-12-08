// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"slices"
	"time"

	"github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
)

// fakeSink is a row of ee_auditexport.sinks.
type fakeSink struct {
	position     int64
	lastError    string
	lastSuccess  time.Time
	failingSince *time.Time
}

func (f *fakeLog) sinkErr(call string) error {
	if f.sinkFail == call {
		return errStore
	}
	return nil
}

func (f *fakeLog) Ensure(_ context.Context, name string, fromStart bool) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sinkErr("ensure"); err != nil {
		return 0, err
	}
	if f.sinks == nil {
		f.sinks = map[string]*fakeSink{}
	}
	s, ok := f.sinks[name]
	if !ok {
		s = &fakeSink{position: f.head.Seq}
		if fromStart {
			s.position = 0
			if f.anchor != nil {
				s.position = f.anchor.Seq
			}
		}
		f.sinks[name] = s
	}
	return s.position, nil
}

func (f *fakeLog) Pending(_ context.Context, after int64, limit int) ([]ExportItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sinkErr("pending"); err != nil {
		return nil, err
	}
	var out []ExportItem
	for _, c := range f.chain {
		if c.Seq <= after || c.Seq > f.head.Seq {
			continue
		}
		it := ExportItem{Seq: c.Seq, AuditID: c.Record.ID, Hash: c.Hash}
		if i := slices.IndexFunc(f.records, func(r domain.Record) bool { return r.ID == c.Record.ID }); i >= 0 {
			r := f.records[i]
			it.Record = &r
		}
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b ExportItem) int { return int(a.Seq - b.Seq) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeLog) Advance(_ context.Context, name string, from, to int64, at time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sinkErr("advance"); err != nil {
		return false, err
	}
	s := f.sinks[name]
	if s == nil || s.position != from {
		return false, nil
	}
	was := s.failingSince != nil
	s.position, s.lastSuccess, s.lastError, s.failingSince = to, at, "", nil
	return was, nil
}

func (f *fakeLog) Failing(_ context.Context, name, reason string, at time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sinkErr("failing"); err != nil {
		return false, err
	}
	s := f.sinks[name]
	s.lastError = reason
	if s.failingSince != nil {
		return false, nil
	}
	s.failingSince = &at
	return true, nil
}

func (f *fakeLog) LowestAuditIDAfter(_ context.Context, seq int64) (*int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.sinkErr("lowest"); err != nil {
		return nil, err
	}
	var low *int64
	for _, c := range f.chain {
		if c.Seq > seq && (low == nil || c.Record.ID < *low) {
			id := c.Record.ID
			low = &id
		}
	}
	return low, nil
}
