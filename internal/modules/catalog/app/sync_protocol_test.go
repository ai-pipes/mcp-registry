package app_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func (h *syncHarness) syncRecords() []kernel.AuditEntry {
	out := []kernel.AuditEntry{}
	for _, e := range h.audit.entries {
		if e.Action == "server.sync" {
			out = append(out, e)
		}
	}
	return out
}

// seedProtocol makes the stored version of the server the given one (an admin sync), then forgets
// the journal, the events, the audit records and the log.
func (h *syncHarness) seedProtocol(t *testing.T, slug, protocol string, tools ...kernel.UpstreamTool) {
	t.Helper()
	h.upstream.protocol = protocol
	h.seedTools(t, slug, tools...)
}

func TestFirstDetectionIsSilent(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.upstream.tools = []kernel.UpstreamTool{utool("a")}
	h.upstream.protocol = "2026-07-28"
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	if m := h.syncRecords()[0].Meta; m["protocol"] != nil {
		t.Fatalf("meta = %v", m)
	}
	if len(h.logger.infos) != 0 {
		t.Fatalf("info = %v", h.logger.infos)
	}
	// stored now; the scheduler finding the same tools and the same version writes nothing
	h.audit.reset()
	if _, err := h.sync(nil, "gitea"); err != nil {
		t.Fatal(err)
	}
	if len(h.audit.entries) != 0 || len(h.logger.infos) != 0 {
		t.Fatalf("audit = %+v, info = %v", h.audit.entries, h.logger.infos)
	}
	// and a scheduled run that detects the version for the first time stays silent too
	h2 := newSyncHarness()
	h2.seed(t, authNone, "gitea", nil)
	h2.upstream.tools = []kernel.UpstreamTool{}
	h2.upstream.protocol = "2025-11-25"
	if _, err := h2.sync(nil, "gitea"); err != nil {
		t.Fatal(err)
	}
	if len(h2.audit.entries) != 0 || len(h2.logger.infos) != 0 {
		t.Fatalf("audit = %+v, info = %v", h2.audit.entries, h2.logger.infos)
	}
	if p := h2.server(t, "gitea").ProtocolVersion; p == nil || *p != "2025-11-25" {
		t.Fatalf("stored %v", p)
	}
}

func TestProtocolChangeIsAuditedAndLogged(t *testing.T) {
	wantInfo := []any{"upstream protocol changed", "server", "gitea", "from", "2025-11-25", "to", "2026-07-28"}
	t.Run("an admin run", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedProtocol(t, "gitea", "2025-11-25", utool("a"))
		h.upstream.protocol = "2026-07-28"
		if _, err := h.sync(&admin, "gitea"); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"added": 0, "changed": 0, "removed": 0, "protocol": map[string]any{"from": "2025-11-25", "to": "2026-07-28"}}
		if got := h.syncRecords(); len(got) != 1 || !reflect.DeepEqual(got[0].Meta, want) {
			t.Fatalf("audit = %+v", got)
		}
		if !reflect.DeepEqual(h.logger.infos, [][]any{wantInfo}) {
			t.Fatalf("info = %v", h.logger.infos)
		}
	})
	t.Run("a failed state write logs no change", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedProtocol(t, "gitea", "2025-11-25", utool("a"))
		h.upstream.protocol = "2026-07-28"
		h.servers.failSyncState = errBoom{}
		if _, err := h.sync(&admin, "gitea"); err == nil {
			t.Fatal("want the write error")
		}
		if len(h.logger.infos) != 0 {
			t.Fatalf("info = %v", h.logger.infos)
		}
	})
	t.Run("a scheduled run with no other change still writes its record", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedProtocol(t, "gitea", "2025-11-25", utool("a"))
		h.upstream.protocol = "2026-07-28"
		if _, err := h.sync(nil, "gitea"); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"via": "scheduler", "added": 0, "changed": 0, "removed": 0,
			"tools":    toolLists([]string{}, []string{}, []string{}),
			"protocol": map[string]any{"from": "2025-11-25", "to": "2026-07-28"},
		}
		if got := h.syncRecords(); len(got) != 1 || !reflect.DeepEqual(got[0].Meta, want) {
			t.Fatalf("audit = %+v", got)
		}
		wantInfos := [][]any{wantInfo, {"catalog sync", "server", "gitea", "added", 0, "changed", 0, "removed", 0}}
		if !reflect.DeepEqual(h.logger.infos, wantInfos) {
			t.Fatalf("info = %v", h.logger.infos)
		}
		if p := h.server(t, "gitea").ProtocolVersion; p == nil || *p != "2026-07-28" {
			t.Fatalf("stored %v", p)
		}
	})
	t.Run("an unknown version from the upstream changes nothing", func(t *testing.T) {
		h := newSyncHarness()
		h.seed(t, authNone, "gitea", nil)
		h.seedProtocol(t, "gitea", "2025-11-25", utool("a"))
		h.upstream.protocol = ""
		if _, err := h.sync(nil, "gitea"); err != nil {
			t.Fatal(err)
		}
		if len(h.audit.entries) != 0 || len(h.logger.infos) != 0 {
			t.Fatalf("audit = %+v, info = %v", h.audit.entries, h.logger.infos)
		}
	})
}

func TestDroppedToolIsSkipped(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.seedTools(t, "gitea", utool("kept"), utool("long"))
	before, _ := h.tools.row("gitea", "kept")
	long := strings.Repeat("x", domain.MaxDescriptionUnits+1)
	withLong := func(u *kernel.UpstreamTool) { u.Description = &long }
	h.upstream.tools = []kernel.UpstreamTool{utool("fresh"), utool("long", withLong)}
	h.upstream.dropped = []kernel.UpstreamDroppedTool{{Name: "kept", Reason: "duplicate"}, {Name: "new", Reason: "empty"}, {Name: "kept", Reason: "type"}}
	counts, err := h.sync(&admin, "gitea")
	if err != nil || counts != (app.SyncCounts{Added: 1}) {
		t.Fatalf("counts = %+v, err = %v", counts, err)
	}
	after, ok := h.tools.row("gitea", "kept")
	if !ok || !reflect.DeepEqual(after, before) {
		t.Fatalf("the stored tool was not kept: %+v", after)
	}
	if _, ok := h.tools.row("gitea", "new"); ok {
		t.Fatal("a new dropped tool was stored")
	}
	if got := h.syncRecords()[0].Meta["skipped"]; !reflect.DeepEqual(got, []string{"long", "kept", "new"}) {
		t.Fatalf("skipped = %v", got)
	}
	want := [][]any{
		{"upstream tool dropped: invalid x-mcp-header", "server", "gitea", "tool", "kept", "reason", "duplicate"},
		{"upstream tool dropped: invalid x-mcp-header", "server", "gitea", "tool", "new", "reason", "empty"},
		{"upstream tool dropped: invalid x-mcp-header", "server", "gitea", "tool", "kept", "reason", "type"},
	}
	if !reflect.DeepEqual(h.logger.warns, want) {
		t.Fatalf("warns = %v", h.logger.warns)
	}
}

func TestUnsupportedProtocolFailure(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.seedProtocol(t, "gitea", "2025-11-25", utool("a"))
	h.upstream.failure = kernel.UnsupportedProtocolError([]string{"2027-01-01", "bogus", "2028-02-02"})
	text := "the server supports no MCP version the gateway knows (server: 2027-01-01, 2028-02-02)"
	_, err := h.sync(&admin, "gitea")
	wantError(t, err, "sync_failed", text)
	if got := h.syncRecords(); len(got) != 1 || !reflect.DeepEqual(got[0].Meta, map[string]any{"error": "unsupported_protocol"}) {
		t.Fatalf("audit = %+v", got)
	}
	st := h.server(t, "gitea")
	if st.LastSyncError == nil || *st.LastSyncError != text || st.ProtocolVersion == nil || *st.ProtocolVersion != "2025-11-25" {
		t.Fatalf("state = %+v", st)
	}
	// the scheduler repeating it writes nothing; another version list is news
	h.audit.reset()
	_, _ = h.sync(nil, "gitea")
	if len(h.audit.entries) != 0 {
		t.Fatalf("audit = %+v", h.audit.entries)
	}
	h.upstream.failure = kernel.UnsupportedProtocolError([]string{"2029-03-03"})
	_, _ = h.sync(nil, "gitea")
	if got := h.syncRecords(); len(got) != 1 || got[0].Meta["via"] != "scheduler" {
		t.Fatalf("audit = %+v", got)
	}
	// an empty offer reads "(server: )"
	h.upstream.failure = kernel.UnsupportedProtocolError(nil)
	_, err = h.sync(&admin, "gitea")
	wantError(t, err, "sync_failed", "the server supports no MCP version the gateway knows (server: )")
}

// A sync stores whether the upstream announced tool-list changes (design Part H); a failure keeps it.
func TestSyncStoresListChanged(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.upstream.tools = []kernel.UpstreamTool{utool("a")}
	h.upstream.protocol, h.upstream.listChg = "2026-07-28", true
	if _, err := h.sync(nil, "gitea"); err != nil {
		t.Fatal(err)
	}
	if !listChangedOf(h.server(t, "gitea")) {
		t.Fatal("stored true")
	}
	h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout)
	_, _ = h.sync(nil, "gitea")
	if !listChangedOf(h.server(t, "gitea")) {
		t.Fatal("a failure keeps it")
	}
	h.upstream.failure, h.upstream.listChg = nil, false
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	if listChangedOf(h.server(t, "gitea")) {
		t.Fatal("an admin's sync stores false")
	}
	// the change of the capability alone writes no audit record
	h.audit.reset()
	h.upstream.listChg = true
	if _, err := h.sync(nil, "gitea"); err != nil {
		t.Fatal(err)
	}
	if len(h.audit.entries) != 0 || !listChangedOf(h.server(t, "gitea")) {
		t.Fatalf("audit %+v", h.audit.entries)
	}
}

func listChangedOf(st domain.ServerState) bool {
	return st.ToolsListChanged != nil && *st.ToolsListChanged
}
