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
