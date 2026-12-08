// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// fakeStatus is a StatusSource answering fixed values (or failing at one call).
type fakeStatus struct {
	chain    ChainState
	unsealed int64
	sinks    []SinkState
	fail     string
	window   time.Duration
	margin   int64
}

func (f *fakeStatus) err(call string) error {
	if f.fail == call {
		return errStore
	}
	return nil
}

func (f *fakeStatus) ChainState(context.Context) (ChainState, error) {
	return f.chain, f.err("chain")
}

func (f *fakeStatus) UnsealedCount(_ context.Context, window time.Duration, margin int64) (int64, error) {
	f.window, f.margin = window, margin
	return f.unsealed, f.err("unsealed")
}

func (f *fakeStatus) SinkStates(context.Context) ([]SinkState, error) {
	return f.sinks, f.err("sinks")
}

func TestExportStatusListsEverySinkInItsOrder(t *testing.T) {
	from := int64(3)
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	reason := "http_500"
	src := &fakeStatus{
		chain:    ChainState{LastSeq: 10, SegmentFrom: &from, Keyed: true},
		unsealed: 2,
		sinks: []SinkState{
			{Name: "stdout", Position: 4, LastSuccess: &at, FailingSince: &at, LastError: &reason},
			{Name: "syslog", Position: 12}, // a position past the head is never negative behind
		},
	}
	got, err := ExportStatus(context.Background(), Deps{Status: src, Configured: []string{"stdout", "webhook"}})
	if err != nil {
		t.Fatal(err)
	}
	want := Status{
		LastSeq: 10, Unsealed: 2, SegmentFrom: &from, Keyed: true,
		Sinks: []SinkStatus{
			{Name: "webhook", Configured: true},
			{Name: "syslog", Known: true, Position: 12},
			{Name: "stdout", Configured: true, Known: true, Position: 4, Behind: 6, LastSuccess: &at, FailingSince: &at, LastError: "http_500"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\nwant %+v", got, want)
	}
	if src.window != SealWindow || src.margin != SealMargin {
		t.Fatalf("counted over %v / %d, not the sealer's window", src.window, src.margin)
	}
}

func TestExportStatusPassesStoreErrorsOn(t *testing.T) {
	for _, call := range []string{"chain", "unsealed", "sinks"} {
		_, err := ExportStatus(context.Background(), Deps{Status: &fakeStatus{fail: call}})
		if !errors.Is(err, errStore) {
			t.Errorf("%s: %v", call, err)
		}
	}
}
