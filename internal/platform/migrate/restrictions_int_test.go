//go:build integration

package migrate_test

import (
	"context"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/migrate"
	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

// restrictionsDDL is the definition the enterprise edition's first migration carries.
const restrictionsDDL = `create schema ee_platform;
create table ee_platform.restrictions (id boolean primary key default true check (id), active boolean not null default false);
insert into ee_platform.restrictions default values;`

func TestRestrictionsAreInactiveWithoutTheTable(t *testing.T) {
	pool := pgtest.Start(t)
	active, err := migrate.EERestrictionsActive(context.Background(), pool)
	if err != nil || active {
		t.Fatalf("active %v, err %v", active, err)
	}
}

func TestRestrictionsFollowTheRow(t *testing.T) {
	pool := pgtest.Start(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, restrictionsDDL); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		set  string
		want bool
	}{{"", false}, {"update ee_platform.restrictions set active = true", true}, {"update ee_platform.restrictions set active = false", false}} {
		if c.set != "" {
			if _, err := pool.Exec(ctx, c.set); err != nil {
				t.Fatal(err)
			}
		}
		active, err := migrate.EERestrictionsActive(ctx, pool)
		if err != nil || active != c.want {
			t.Fatalf("%q: active %v, err %v; want %v", c.set, active, err, c.want)
		}
	}
}
