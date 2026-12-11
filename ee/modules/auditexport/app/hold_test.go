// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package app

import (
	"context"
	"errors"
	"testing"
)

func TestHoldBound(t *testing.T) {
	ctx := context.Background()
	f := &fakeLog{}
	d := depsOver(f, true, "fp")
	if b, err := HoldBound(ctx, d); err != nil || b != 1 {
		t.Fatalf("empty: %d %v", b, err)
	}
	f.add(1, 2, 3)
	if b, err := HoldBound(ctx, d); err != nil || b != 1 {
		t.Fatalf("nothing sealed: %d %v", b, err)
	}
	if _, err := SealPass(ctx, d); err != nil {
		t.Fatal(err)
	}
	if b, err := HoldBound(ctx, d); err != nil || b != 4 {
		t.Fatalf("all sealed: %d %v", b, err)
	}
	f.add(7, 5)
	if b, err := HoldBound(ctx, d); err != nil || b != 5 {
		t.Fatalf("lowest unsealed: %d %v", b, err)
	}
	if f.lastScan.limit != 1 {
		t.Fatalf("one row is enough: %+v", f.lastScan)
	}
	// A head the sealer cannot trust holds every record: retention deletes nothing.
	f.headMAC = []byte("x")
	if b, err := HoldBound(ctx, d); err != nil || b != 1 {
		t.Fatalf("untrusted head: %d %v", b, err)
	}
	f.err = errStore
	if _, err := HoldBound(ctx, d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}

type newestFails struct{ *fakeLog }

func (newestFails) Newest(context.Context) (int64, error) { return 0, errStore }

func TestHoldBoundNewestFails(t *testing.T) {
	f := &fakeLog{}
	d := depsOver(f, true, "fp")
	d.Journal = newestFails{f}
	if _, err := HoldBound(context.Background(), d); !errors.Is(err, errStore) {
		t.Fatal(err)
	}
}
