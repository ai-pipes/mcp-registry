//go:build compat

package compat_test

// The catalog sync the scheduler runs at start, seen from the outside (deviation
// scheduler-sync-audit): its audit trail and the description limit. Its own stack, restarted once:
// the scheduler syncs every active server at start, and only a restart triggers it within a test.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/compat/fakes"
	"github.com/ai-pipes/mcp-registry/compat/harness"
)

func TestCatalogSchedulerSync(t *testing.T) {
	s := harness.Start(t, harness.Options{})
	admin := s.Admin(t)

	changing := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("keep", "old")})
	failing := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("echo")})
	wordy := fakes.StartUpstream(t, fakes.UpstreamOptions{Tools: fakes.Tools("short", "wordy")})
	changingSlug, failingSlug, wordySlug := harness.Unique("sch-chg"), harness.Unique("sch-fail"), harness.Unique("sch-long")
	registered := map[string]catalogView{
		changingSlug: catalogRegister(t, admin, fakes.ServerInput(changing, changingSlug, "none")),
		failingSlug:  catalogRegister(t, admin, fakes.ServerInput(failing, failingSlug, "none")),
		wordySlug:    catalogRegister(t, admin, fakes.ServerInput(wordy, wordySlug, "none")),
	}
	_, storedTools := catalogTools(t, admin, wordySlug)
	before := map[string]string{}
	for _, tl := range storedTools {
		before[tl.Name] = tl.Description
	}

	// What upstream says by the time the scheduler runs.
	changing.SetTools(fakes.Tools("keep", "new"))
	failing.FailWith(500)
	long := strings.Repeat("d", 8001)
	tools := fakes.Tools("short", "wordy")
	tools[1].Description = long
	wordy.SetTools(tools)
	lastAudit := countSQL(t, s, `select coalesce(max(id), 0) from platform.audit_log`)

	s.SwapImage(t, harness.DefaultImage(), "") // a restart: the scheduler syncs every active server
	harness.Eventually(t, "the scheduler to have synchronised the three servers", func() bool {
		for slug, v := range registered {
			now := catalogGet(t, admin, slug)
			if now.LastSyncAt == nil || v.LastSyncAt == nil || *now.LastSyncAt == *v.LastSyncAt {
				return false
			}
		}
		return true
	})
	if _, got := catalogTools(t, admin, changingSlug); !slicesEqualNames(got, "keep", "new") {
		t.Fatalf("the scheduler did not apply the change: %v", catalogToolNames(got))
	}
	newSyncs := func() []auditEntry {
		return auditRows(t, s, "where action = 'server.sync' and id > $1 order by id", lastAudit)
	}
	_, after := catalogTools(t, admin, wordySlug)
	stored := map[string]string{}
	for _, tl := range after {
		stored[tl.Name] = tl.Description
	}

	if !s.Fixed(harness.DevSchedulerSyncAudit) {
		// 2.0.1: no audit record for a scheduled sync, and the long description is stored.
		if got := newSyncs(); len(got) != 0 {
			t.Fatalf("the reference audited a scheduled sync: %+v", got)
		}
		if stored["wordy"] != long {
			t.Fatalf("the reference did not store the long description (%d characters)", len(stored["wordy"]))
		}
		return
	}

	byTarget := map[string]auditEntry{}
	harness.Eventually(t, "a server.sync audit record for each of the three servers", func() bool {
		byTarget = map[string]auditEntry{}
		for _, e := range newSyncs() {
			if e.Target != nil {
				byTarget[*e.Target] = e
			}
		}
		return len(byTarget) == 3
	})
	if n := len(newSyncs()); n != 3 {
		t.Fatalf("server.sync records after the restart: %d, want one per server", n)
	}
	for slug, e := range byTarget {
		if e.ActorID != nil {
			t.Errorf("%s: the scheduler's record names an actor %s", slug, *e.ActorID)
		}
	}
	emptyNames := []any{}
	want := map[string]map[string]any{
		changingSlug: {
			"via": "scheduler", "added": float64(1), "changed": float64(0), "removed": float64(1),
			"tools": map[string]any{"added": []any{"new"}, "changed": emptyNames, "removed": []any{"old"}},
		},
		failingSlug: {"via": "scheduler", "error": "transport"},
		wordySlug: {
			"via": "scheduler", "added": float64(0), "changed": float64(0), "removed": float64(0),
			"tools":   map[string]any{"added": emptyNames, "changed": emptyNames, "removed": emptyNames},
			"skipped": []any{"wordy"},
		},
	}
	for slug, meta := range want {
		if got := byTarget[slug].Meta; !reflect.DeepEqual(got, meta) {
			t.Errorf("%s: meta %v, want %v", slug, got, meta)
		}
	}
	// The skipped tool keeps the version stored before; it is neither replaced nor removed.
	if !reflect.DeepEqual(stored, before) {
		t.Errorf("tools of %s after the scheduled sync: %v, want them as before %v", wordySlug, stored, before)
	}
	if v := catalogGet(t, admin, failingSlug); v.LastSyncError == nil || v.ToolCount != 1 {
		t.Errorf("the failed server: %+v", v)
	}
}

func slicesEqualNames(tools []catalogAdminTool, want ...string) bool {
	return reflect.DeepEqual(catalogToolNames(tools), want)
}
