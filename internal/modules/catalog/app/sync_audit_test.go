package app_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// seedTools makes the server's stored tools the given upstream list (an admin sync), then forgets
// the journal, the events, the audit records and the log.
func (h *syncHarness) seedTools(t *testing.T, slug string, tools ...kernel.UpstreamTool) {
	t.Helper()
	h.upstream.tools = tools
	if _, err := h.sync(&admin, slug); err != nil {
		t.Fatal(err)
	}
	h.clean()
	h.audit.reset()
	h.logger.infos, h.logger.records = nil, nil
}

func syncAudit(slug string, meta map[string]any) []kernel.AuditEntry {
	return []kernel.AuditEntry{{ActorID: nil, Action: "server.sync", Target: ptr(slug), Meta: meta}}
}

func toolLists(added, changed, removed []string) map[string]any {
	return map[string]any{"added": added, "changed": changed, "removed": removed}
}

func TestSchedulerSyncAuditsWhenToolsChanged(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.seedTools(t, "gitea", utool("keep"), utool("old"))

	h.upstream.tools = []kernel.UpstreamTool{utool("keep"), utool("new")}
	counts, err := h.sync(nil, "gitea")
	if err != nil || counts != (app.SyncCounts{Added: 1, Removed: 1}) {
		t.Fatalf("counts = %+v, err = %v", counts, err)
	}
	want := syncAudit("gitea", map[string]any{
		"via": "scheduler", "added": 1, "changed": 0, "removed": 1,
		"tools": toolLists([]string{"new"}, []string{}, []string{"old"}),
	})
	if !reflect.DeepEqual(h.audit.entries, want) {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
	wantLog := [][]any{{"catalog sync", "server", "gitea", "added", 1, "changed", 0, "removed", 1}}
	if !reflect.DeepEqual(h.logger.infos, wantLog) {
		t.Fatalf("info = %v", h.logger.infos)
	}

	t.Run("a changed tool is listed as changed, not added", func(t *testing.T) {
		h.audit.reset()
		text := "now different"
		h.upstream.tools = []kernel.UpstreamTool{utool("keep", func(u *kernel.UpstreamTool) { u.Description = &text }), utool("new")}
		if _, err := h.sync(nil, "gitea"); err != nil {
			t.Fatal(err)
		}
		want := syncAudit("gitea", map[string]any{
			"via": "scheduler", "added": 0, "changed": 1, "removed": 0,
			"tools": toolLists([]string{}, []string{"keep"}, []string{}),
		})
		if !reflect.DeepEqual(h.audit.entries, want) {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
	})

	t.Run("the name lists hold at most fifty names; the counts are whole", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "big", nil)
		h.upstream.tools = nil
		for i := range 60 {
			h.upstream.tools = append(h.upstream.tools, utool(fmt.Sprintf("t%02d", i)))
		}
		if _, err := h.sync(nil, "big"); err != nil {
			t.Fatal(err)
		}
		meta := h.audit.entries[0].Meta
		names := meta["tools"].(map[string]any)["added"].([]string)
		if meta["added"] != 60 || len(names) != 50 || names[0] != "t00" || names[49] != "t49" {
			t.Fatalf("meta = %+v", meta)
		}
	})
}

func TestSchedulerSyncWritesNothingWhenNothingChanged(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.seedTools(t, "gitea", utool("a"), utool("b"))
	counts, err := h.sync(nil, "gitea")
	if err != nil || counts != (app.SyncCounts{}) {
		t.Fatalf("counts = %+v, err = %v", counts, err)
	}
	if len(h.audit.entries) != 0 || len(h.logger.infos) != 0 {
		t.Fatalf("audit = %+v, info = %v", h.audit.entries, h.logger.infos)
	}
}

func TestSchedulerSyncFailureIsAudited(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout)
	_, err := h.sync(nil, "gitea")
	wantCode(t, err, "sync_failed")
	if want := syncAudit("gitea", map[string]any{"via": "scheduler", "error": "timeout"}); !reflect.DeepEqual(h.audit.entries, want) {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
	if len(h.logger.infos) != 0 {
		t.Fatalf("info = %v", h.logger.infos)
	}

	t.Run("needs_connection too", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authOAuth, "hub", nil)
		_, err := h.sync(nil, "hub")
		wantCode(t, err, "needs_connection")
		if want := syncAudit("hub", map[string]any{"via": "scheduler", "error": "needs_connection"}); !reflect.DeepEqual(h.audit.entries, want) {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
	})
}

func TestAdminSyncKeepsItsAuditShape(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.seedTools(t, "gitea", utool("old"))
	h.upstream.tools = []kernel.UpstreamTool{utool("new")}
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.sync", Target: ptr("gitea"), Meta: map[string]any{"added": 1, "changed": 0, "removed": 1}}}
	if !reflect.DeepEqual(h.audit.entries, want) {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
	if len(h.logger.infos) != 0 {
		t.Fatalf("an admin's sync logs nothing: %v", h.logger.infos)
	}
	t.Run("and a failure keeps its shape", func(t *testing.T) {
		h.audit.reset()
		h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout)
		_, _ = h.sync(&admin, "gitea")
		want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.sync", Target: ptr("gitea"), Meta: map[string]any{"error": "timeout"}}}
		if !reflect.DeepEqual(h.audit.entries, want) {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
	})
}

func TestSyncRefusesTooManyTools(t *testing.T) {
	for _, p := range []*app.Principal{&admin, nil} {
		h := newSyncHarness()
		h.deps.MaxTools = 2
		h.seed(t, authNone, "gitea", nil)
		h.seedTools(t, "gitea", utool("a"))
		h.upstream.tools = []kernel.UpstreamTool{utool("a"), utool("b"), utool("c")}
		_, err := h.sync(p, "gitea")
		wantError(t, err, "sync_failed", domain.SyncFailureText(domain.FailureTooManyTools))
		if got := h.server(t, "gitea").LastSyncError; got == nil || *got != "Upstream lists more tools than SYNC_MAX_TOOLS allows" {
			t.Fatalf("stored = %v", got)
		}
		for _, call := range h.journal.all() {
			if strings.HasPrefix(call, "tools.apply") {
				t.Fatalf("the snapshot was applied: %v", h.journal.all())
			}
		}
		if len(*h.outbox) != 0 {
			t.Fatalf("events = %v", h.eventTypes())
		}
		if len(h.audit.entries) != 1 || h.audit.entries[0].Meta["error"] != "too_many_tools" {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
		if a, _ := h.tools.row("gitea", "a"); a.RemovedAt != nil {
			t.Fatal("the stored tool was touched")
		}
	}
}

func TestSyncSkipsALongDescription(t *testing.T) {
	long := strings.Repeat("d", domain.MaxDescriptionUnits+1)
	withLong := func(u *kernel.UpstreamTool) { u.Description = &long }

	t.Run("a stored tool keeps its previous version and is not removed", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedTools(t, "gitea", utool("long"), utool("other"))
		before, _ := h.tools.row("gitea", "long")
		h.clock.set(t1)
		h.upstream.tools = []kernel.UpstreamTool{utool("long", withLong), utool("other"), utool("fresh")}
		counts, err := h.sync(&admin, "gitea")
		if err != nil || counts != (app.SyncCounts{Added: 1}) {
			t.Fatalf("counts = %+v, err = %v", counts, err)
		}
		after, _ := h.tools.row("gitea", "long")
		if !reflect.DeepEqual(after, before) {
			t.Fatalf("the stored tool changed: %+v, was %+v", after, before)
		}
		if _, ok := h.tools.row("gitea", "fresh"); !ok {
			t.Fatal("the other tools were not synchronised")
		}
		want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.sync", Target: ptr("gitea"), Meta: map[string]any{
			"added": 1, "changed": 0, "removed": 0, "skipped": []string{"long"},
		}}}
		if !reflect.DeepEqual(h.audit.entries, want) {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
		for _, e := range *h.outbox {
			if e.Type == "catalog.tools_removed" {
				t.Fatalf("a skipped tool was removed: %+v", e)
			}
		}
	})

	t.Run("a new tool is simply not added", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.upstream.tools = []kernel.UpstreamTool{utool("long", withLong), utool("ok")}
		counts, err := h.sync(&admin, "gitea")
		if err != nil || counts != (app.SyncCounts{Added: 1}) {
			t.Fatalf("counts = %+v, err = %v", counts, err)
		}
		if _, ok := h.tools.row("gitea", "long"); ok {
			t.Fatal("the long tool was stored")
		}
	})

	t.Run("a removed tool that comes back too long stays removed", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedTools(t, "gitea", utool("long"), utool("ok"))
		h.upstream.tools = []kernel.UpstreamTool{utool("ok")}
		if _, err := h.sync(&admin, "gitea"); err != nil {
			t.Fatal(err)
		}
		h.upstream.tools = []kernel.UpstreamTool{utool("long", withLong), utool("ok")}
		counts, err := h.sync(&admin, "gitea")
		if err != nil || counts != (app.SyncCounts{}) {
			t.Fatalf("counts = %+v, err = %v", counts, err)
		}
		if row, _ := h.tools.row("gitea", "long"); row.RemovedAt == nil {
			t.Fatal("the removed tool came back with a description over the limit")
		}
	})

	t.Run("the scheduler audits a skip even when nothing else changed, and names it", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedTools(t, "gitea", utool("long"), utool("ok"))
		h.upstream.tools = []kernel.UpstreamTool{utool("long", withLong), utool("ok")}
		if _, err := h.sync(nil, "gitea"); err != nil {
			t.Fatal(err)
		}
		want := syncAudit("gitea", map[string]any{
			"via": "scheduler", "added": 0, "changed": 0, "removed": 0,
			"tools": toolLists([]string{}, []string{}, []string{}), "skipped": []string{"long"},
		})
		if !reflect.DeepEqual(h.audit.entries, want) {
			t.Fatalf("audit = %+v", h.audit.entries)
		}
		wantLog := [][]any{{"catalog sync", "server", "gitea", "added", 0, "changed", 0, "removed", 0, "skipped", 1}}
		if !reflect.DeepEqual(h.logger.infos, wantLog) {
			t.Fatalf("info = %v", h.logger.infos)
		}
	})

	t.Run("a failure to read the stored tools is an unexpected error", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.deps.Tools = listFails{h.tools}
		h.upstream.tools = []kernel.UpstreamTool{utool("long", withLong)}
		if _, err := h.sync(&admin, "gitea"); err == nil || code(err) == "sync_failed" {
			t.Fatalf("err = %v", err)
		}
	})
}

// listFails is the tool repository whose ListByServer fails.
type listFails struct{ *fakeTools }

func (listFails) ListByServer(context.Context, string) ([]*domain.Tool, error) {
	return nil, errors.New("db down")
}

// A scheduled run cannot tell an administrator about a failed audit write, so the write failing
// is logged (by label, never the error text) and the sync's result stands.
func TestSchedulerSyncSurvivesAFailedAuditWrite(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.audit.fail = errors.New("audit down secret-xyz")

	h.upstream.tools = []kernel.UpstreamTool{utool("new")}
	counts, err := h.sync(nil, "gitea")
	if err != nil || counts != (app.SyncCounts{Added: 1}) {
		t.Fatalf("counts = %+v, err = %v", counts, err)
	}
	if len(h.logger.records) != 1 || h.logger.records[0][0] != "scheduled sync audit not written" {
		t.Fatalf("error records = %v", h.logger.records)
	}
	if strings.Contains(fmt.Sprint(h.logger.records), "secret-xyz") {
		t.Fatalf("the audit error text was logged: %v", h.logger.records)
	}

	t.Run("a failed run still answers its refusal", func(t *testing.T) {
		h.logger.records = nil
		h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTransport)
		_, err := h.sync(nil, "gitea")
		wantError(t, err, "sync_failed", "Could not reach the upstream")
		if len(h.logger.records) != 1 || h.logger.records[0][0] != "scheduled sync audit not written" {
			t.Fatalf("error records = %v", h.logger.records)
		}
	})
}
