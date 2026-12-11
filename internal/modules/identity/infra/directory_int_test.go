//go:build integration

package infra

import (
	"context"
	"testing"
)

// A person nobody linked to a directory reads with the column defaults.
func TestUserReadsItsDirectoryColumns(t *testing.T) {
	ctx := context.Background()
	pool, a := setup(t)
	ann := newUser(t, a, "ann")
	if ann.DirectoryManaged || ann.Blocked || !ann.DirectoryActive {
		t.Fatalf("defaults: %+v", ann)
	}
	if _, err := pool.Exec(ctx, `update identity.users set directory_managed = true, blocked = true, directory_active = false where id = $1`, ann.ID); err != nil {
		t.Fatal(err)
	}
	u, err := a.Users.FindByID(ctx, ann.ID)
	if err != nil || u == nil {
		t.Fatalf("%v %v", u, err)
	}
	if !u.DirectoryManaged || !u.Blocked || u.DirectoryActive {
		t.Fatalf("stored: %+v", u)
	}
}

// FindByIDs reads several people in one statement: unknown ids and ids that are not UUIDs are
// left out, a repeated id is read once.
func TestFindByIDsReadsSeveralPeopleAtOnce(t *testing.T) {
	ctx := context.Background()
	_, a := setup(t)
	ann, bob := newUser(t, a, "ann"), newUser(t, a, "bob")
	newUser(t, a, "carl")
	got, err := a.Users.FindByIDs(ctx, []string{bob.ID, "0b8f9c1e-1d2a-4c3b-9e8f-7a6b5c4d3e2f", ann.ID, "not-a-uuid", bob.ID})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	seen := map[string]string{}
	for _, u := range got {
		seen[u.ID] = u.OIDCSub
	}
	if seen[ann.ID] != "ann" || seen[bob.ID] != "bob" {
		t.Fatalf("%v", seen)
	}
	if got, err := a.Users.FindByIDs(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("none: %+v %v", got, err)
	}
}
