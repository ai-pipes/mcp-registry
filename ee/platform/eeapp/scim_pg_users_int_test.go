// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

//go:build integration

package eeapp

import (
	"context"
	"testing"

	scimapp "github.com/ai-pipes/mcp-registry/ee/modules/scim/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/scim/domain"
	sciminfra "github.com/ai-pipes/mcp-registry/ee/modules/scim/infra"
)

// The User store over ee_scim.users (the infra package cannot apply the ee set itself).
func TestSCIMPgUsers(t *testing.T) {
	pool := eeDatabase(t)
	ctx := context.Background()
	s := sciminfra.NewPgUsers(pool)
	const (
		a = "00000000-0000-4000-8000-00000000000a"
		b = "00000000-0000-4000-8000-00000000000b"
		c = "00000000-0000-4000-8000-00000000000c"
	)

	put := func(rec scimapp.UserRecord) *scimapp.UserRecord {
		t.Helper()
		got, err := s.Put(ctx, rec)
		if err != nil {
			t.Fatalf("Put %+v: %v", rec, err)
		}
		return got
	}
	first := put(scimapp.UserRecord{UserID: a, UserName: "Alice", ExternalID: "alice-oid"})
	if first == nil || first.UserID != a || first.ExternalID != "alice-oid" || first.CreatedAt.IsZero() {
		t.Fatalf("stored %+v", first)
	}
	// No externalId is stored as null and read back as "".
	if got := put(scimapp.UserRecord{UserID: b, UserName: "bob"}); got == nil || got.ExternalID != "" {
		t.Fatalf("bob %+v", got)
	}
	var nulls int
	if err := pool.QueryRow(ctx, `select count(*) from ee_scim.users where external_id is null`).Scan(&nulls); err != nil || nulls != 1 {
		t.Fatalf("null externalIds %d %v", nulls, err)
	}
	// Another user's userName in another case: the unique index answers (nil, nil).
	if got := put(scimapp.UserRecord{UserID: c, UserName: "ALICE"}); got != nil {
		t.Fatalf("a taken userName was stored: %+v", got)
	}
	// The same user again replaces its record, keeping created_at.
	again := put(scimapp.UserRecord{UserID: a, UserName: "alice2", ExternalID: "alice-oid"})
	if again == nil || again.UserName != "alice2" || !again.CreatedAt.Equal(first.CreatedAt) || again.UpdatedAt.Before(first.UpdatedAt) {
		t.Fatalf("replaced %+v (first %+v)", again, first)
	}
	put(scimapp.UserRecord{UserID: c, UserName: "carol", ExternalID: "carol-oid"})

	// Lookups.
	if r, err := s.ByUserName(ctx, "ALICE2"); err != nil || r == nil || r.UserID != a {
		t.Errorf("ByUserName %+v %v", r, err)
	}
	if r, err := s.ByID(ctx, b); err != nil || r == nil || r.UserName != "bob" {
		t.Errorf("ByID %+v %v", r, err)
	}
	if r, err := s.ByID(ctx, "00000000-0000-4000-8000-0000000000ff"); err != nil || r != nil {
		t.Errorf("ByID unknown %+v %v", r, err)
	}

	// Order: created_at, then user_id. c is made the oldest, a and b share a time.
	if _, err := pool.Exec(ctx, `update ee_scim.users set created_at = case user_id
		when $1::uuid then '2026-01-02T00:00:00Z'::timestamptz when $2::uuid then '2026-01-02T00:00:00Z'::timestamptz
		else '2026-01-01T00:00:00Z'::timestamptz end`, a, b); err != nil {
		t.Fatal(err)
	}
	ids := func(recs []scimapp.UserRecord) string {
		out := ""
		for _, r := range recs {
			out += r.UserID[len(r.UserID)-1:]
		}
		return out
	}
	list := func(f *domain.Filter, offset, limit int) (string, int) {
		t.Helper()
		recs, total, err := s.List(ctx, f, offset, limit)
		if err != nil {
			t.Fatal(err)
		}
		return ids(recs), total
	}
	if got, total := list(nil, 0, 10); got != "cab" || total != 3 {
		t.Errorf("all: %q %d", got, total)
	}
	if got, total := list(nil, 1, 1); got != "a" || total != 3 {
		t.Errorf("window: %q %d", got, total)
	}
	if got, total := list(nil, 0, 0); got != "" || total != 3 {
		t.Errorf("count 0: %q %d", got, total)
	}
	if got, total := list(nil, 5, 10); got != "" || total != 3 {
		t.Errorf("past the end: %q %d", got, total)
	}
	if got, total := list(&domain.Filter{Attr: "userName", Value: "BOB"}, 0, 10); got != "b" || total != 1 {
		t.Errorf("userName without case: %q %d", got, total)
	}
	if got, total := list(&domain.Filter{Attr: "externalId", Value: "carol-oid"}, 0, 10); got != "c" || total != 1 {
		t.Errorf("externalId: %q %d", got, total)
	}
	if got, total := list(&domain.Filter{Attr: "externalId", Value: "CAROL-OID"}, 0, 10); got != "" || total != 0 {
		t.Errorf("externalId is exact: %q %d", got, total)
	}

	// Delete, also of an id without a record.
	if err := s.Delete(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got, total := list(nil, 0, 10); got != "ca" || total != 2 {
		t.Errorf("after delete: %q %d", got, total)
	}
}
