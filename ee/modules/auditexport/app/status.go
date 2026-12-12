// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"slices"
	"time"
)

// SinkNames are the sinks in the order audit-export-status lists them.
var SinkNames = []string{"webhook", "syslog", "stdout"}

// ChainState is the chain's end as the state row holds it: the last seq and the segment it is in
// (SegmentFrom nil before the first seal; Keyed when that segment was sealed with a key).
type ChainState struct {
	LastSeq     int64
	SegmentFrom *int64
	Keyed       bool
}

// SinkState is a stored row of ee_auditexport.sinks.
type SinkState struct {
	Name         string
	Position     int64
	LastSuccess  *time.Time
	FailingSince *time.Time
	LastError    *string
}

// StatusSource reads what audit-export-status reports; every read is bounded by an index.
type StatusSource interface {
	ChainState(ctx context.Context) (ChainState, error)
	// UnsealedCount counts the records the sealer looks at (Journal.Unsealed's window and margin)
	// that have no chain entry yet.
	UnsealedCount(ctx context.Context, window time.Duration, margin int64) (int64, error)
	SinkStates(ctx context.Context) ([]SinkState, error)
}

// SinkStatus is one sink's line: configured now (in this process's environment), Known when it
// has a stored row (a sink never configured, or not yet run, has none), its position and how
// many sealed records it is behind the head, its last success, the start of its failing streak
// and the label of its last failure ("" when none).
type SinkStatus struct {
	Name         string
	Configured   bool
	Known        bool
	Position     int64
	Behind       int64
	LastSuccess  *time.Time
	FailingSince *time.Time
	LastError    string
}

// Status is audit-export-status's report: the chain's last seq, the records not sealed yet, the
// current segment and every sink in SinkNames' order.
type Status struct {
	LastSeq     int64
	Unsealed    int64
	SegmentFrom *int64
	Keyed       bool
	Sinks       []SinkStatus
}

// ExportStatus reads the chain and the sinks; d.Configured names the sinks configured now.
func ExportStatus(ctx context.Context, d Deps) (Status, error) {
	chain, err := d.Status.ChainState(ctx)
	if err != nil {
		return Status{}, err
	}
	unsealed, err := d.Status.UnsealedCount(ctx, SealWindow, SealMargin)
	if err != nil {
		return Status{}, err
	}
	stored, err := d.Status.SinkStates(ctx)
	if err != nil {
		return Status{}, err
	}
	byName := map[string]SinkState{}
	for _, s := range stored {
		byName[s.Name] = s
	}
	out := Status{LastSeq: chain.LastSeq, Unsealed: unsealed, SegmentFrom: chain.SegmentFrom, Keyed: chain.Keyed}
	for _, name := range SinkNames {
		st := SinkStatus{Name: name, Configured: slices.Contains(d.Configured, name)}
		if row, ok := byName[name]; ok {
			st.Known, st.Position, st.LastSuccess, st.FailingSince = true, row.Position, row.LastSuccess, row.FailingSince
			st.Behind = max(chain.LastSeq-row.Position, 0)
			if row.LastError != nil {
				st.LastError = *row.LastError
			}
		}
		out.Sinks = append(out.Sinks, st)
	}
	return out, nil
}
