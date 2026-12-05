//go:build integration

package metrics

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/pgtest"
)

func TestOutboxAndPoolGaugesAreReadAtScrape(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.StartMigrated(t)
	r, _ := New("v", pool)

	before := scrape(t, r)
	if !strings.Contains(before, NameOutboxPending+" 0\n") || !strings.Contains(before, NameOutboxOldestPending+" 0\n") {
		t.Fatalf("an empty outbox is not 0 pending:\n%s", before)
	}
	for range 2 {
		if _, err := pool.Exec(ctx, `insert into platform.outbox (type, payload) values ('t', '{}'::jsonb)`); err != nil {
			t.Fatal(err)
		}
	}
	after := scrape(t, r)
	if !strings.Contains(after, NameOutboxPending+" 2\n") {
		t.Fatalf("two pending rows are not read at scrape time:\n%s", after)
	}
	maxConns := pool.Stat().MaxConns()
	for _, state := range []string{"acquired", "idle", "total"} {
		if !strings.Contains(after, NameDBPoolConns+`{state="`+state+`"} `) {
			t.Fatalf("no pool series for %s:\n%s", state, after)
		}
	}
	if !strings.Contains(after, NameDBPoolConns+`{state="max"} `+strconv.Itoa(int(maxConns))+"\n") {
		t.Fatalf("the pool's max (%d) is not served:\n%s", maxConns, after)
	}
}

// A failing outbox query leaves both outbox series out of the scrape; the rest is still served.
func TestAFailingOutboxQueryLeavesOnlyItsSeriesOut(t *testing.T) {
	pool := pgtest.StartMigrated(t)
	r, _ := New("v", pool)
	if _, err := pool.Exec(context.Background(), `alter table platform.outbox rename to outbox_gone`); err != nil {
		t.Fatal(err)
	}
	body := scrape(t, r)
	if strings.Contains(body, NameOutboxPending) || strings.Contains(body, NameOutboxOldestPending) {
		t.Fatalf("outbox series served although the query failed:\n%s", body)
	}
	if !strings.Contains(body, NameBuildInfo) || !strings.Contains(body, NameDBPoolConns) {
		t.Fatalf("the other series are gone too:\n%s", body)
	}
}
