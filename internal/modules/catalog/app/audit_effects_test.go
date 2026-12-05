package app_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

// A use case that writes hands its audit records to the repository together with the change, so
// both commit (or roll back) in one transaction. These tests read what each write carried.

func auditActions(entries []kernel.AuditEntry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Action)
	}
	return out
}

func (r *fakeServers) lastWrite(t *testing.T) serverWrite {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.writes) == 0 {
		t.Fatal("no server write")
	}
	return r.writes[len(r.writes)-1]
}

func TestCreateServerHandsItsAuditToTheRepository(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "shared", ptr("s3cret"), func(f *app.ServerFields) { f.Auth = authShared })
	w := h.servers.lastWrite(t)
	if w.Op != "create" {
		t.Fatalf("write = %+v", w)
	}
	want := []kernel.AuditEntry{
		{ActorID: ptr("admin-1"), Action: "server.create", Target: ptr("shared"), Meta: map[string]any{"auth": "shared_secret"}},
		{ActorID: ptr("admin-1"), Action: "server.secret_set", Target: ptr("shared")},
	}
	if !reflect.DeepEqual(w.Audit, want) {
		t.Fatalf("audit = %+v", w.Audit)
	}
	t.Run("without a secret only server.create", func(t *testing.T) {
		h.mustCreate(t, "plain", nil)
		equalStrings(t, auditActions(h.servers.lastWrite(t).Audit), []string{"server.create"})
	})
}

func TestUpdateServerHandsItsAuditToTheRepository(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "shared", ptr("s3cret"), func(f *app.ServerFields) { f.Auth = authShared })
	h.clean()
	// A new upstream URL of a shared_secret server clears the secret.
	if _, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin2, Slug: "shared", Fields: fields(func(f *app.ServerFields) {
		f.Auth, f.URL = authShared, "https://elsewhere.example.com/mcp"
	})}); err != nil {
		t.Fatal(err)
	}
	w := h.servers.lastWrite(t)
	want := []kernel.AuditEntry{
		{ActorID: ptr("admin-2"), Action: "server.update", Target: ptr("shared"), Meta: map[string]any{"fields": []string{"name", "description", "url", "access", "timeoutMs", "dailyLimit", "auth"}}},
		{ActorID: ptr("admin-2"), Action: "server.secret_clear", Target: ptr("shared")},
	}
	if w.Op != "save" || !reflect.DeepEqual(w.Audit, want) {
		t.Fatalf("write = %+v", w)
	}
}

func TestSetSecretHandsItsAuditToTheRepository(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "shared", nil, func(f *app.ServerFields) { f.Auth = authShared })
	if err := app.SetSecret(ctx, h.deps, app.SetSecretCommand{Principal: admin, Slug: "shared", Secret: secretOf("k")}); err != nil {
		t.Fatal(err)
	}
	equalStrings(t, auditActions(h.servers.lastWrite(t).Audit), []string{"server.secret_set"})
	if err := app.SetSecret(ctx, h.deps, app.SetSecretCommand{Principal: admin, Slug: "shared"}); err != nil {
		t.Fatal(err)
	}
	equalStrings(t, auditActions(h.servers.lastWrite(t).Audit), []string{"server.secret_clear"})
}

func TestSetStatusHandsItsAuditToTheRepository(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "gitea", nil)
	if err := app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "gitea", Status: domain.StatusDisabled}); err != nil {
		t.Fatal(err)
	}
	want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.status", Target: ptr("gitea"), Meta: map[string]any{"status": "disabled"}}}
	if w := h.servers.lastWrite(t); !reflect.DeepEqual(w.Audit, want) {
		t.Fatalf("audit = %+v", w.Audit)
	}
}

func TestSetToolHiddenHandsItsAuditToTheRepository(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "gitea", nil)
	h.mustApply(t, "gitea", snap("list_repos"))
	h.clean()
	if err := app.SetToolHidden(ctx, h.deps, app.SetToolHiddenCommand{Principal: admin, Ref: "gitea.list_repos", Hidden: true}); err != nil {
		t.Fatal(err)
	}
	h.tools.mu.Lock()
	writes := append([]toolWrite{}, h.tools.writes...)
	h.tools.mu.Unlock()
	want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "tool.hide", Target: ptr("gitea.list_repos")}}
	if len(writes) != 1 || writes[0].Op != "save" || !reflect.DeepEqual(writes[0].Audit, want) {
		t.Fatalf("writes = %+v", writes)
	}
}

func TestSyncHandsItsAuditToTheSyncStateWrite(t *testing.T) {
	h := newSyncHarness()
	h.seed(t, authNone, "gitea", nil)
	h.upstream.tools = []kernel.UpstreamTool{utool("new")}
	if _, err := h.sync(&admin, "gitea"); err != nil {
		t.Fatal(err)
	}
	want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.sync", Target: ptr("gitea"), Meta: map[string]any{"added": 1, "changed": 0, "removed": 0}}}
	if got := h.servers.syncStates(); len(got) != 1 || !reflect.DeepEqual(got[0].Audit, want) {
		t.Fatalf("sync state writes = %+v", got)
	}

	t.Run("a failure goes with last_sync_error", func(t *testing.T) {
		h.clean()
		h.upstream.failure = kernel.NewUpstreamError(kernel.UpstreamTimeout)
		_, _ = h.sync(&admin, "gitea")
		got := h.servers.syncStates()
		want := []kernel.AuditEntry{{ActorID: ptr("admin-1"), Action: "server.sync", Target: ptr("gitea"), Meta: map[string]any{"error": "timeout"}}}
		if len(got) != 1 || got[0].Record.Error == nil || !reflect.DeepEqual(got[0].Audit, want) {
			t.Fatalf("sync state writes = %+v", got)
		}
	})

	t.Run("a scheduled repeat of the same failure carries none", func(t *testing.T) {
		h.clean()
		_, _ = h.sync(nil, "gitea")
		got := h.servers.syncStates()
		if len(got) != 1 || len(got[0].Audit) != 0 {
			t.Fatalf("sync state writes = %+v", got)
		}
	})
}

// A failed audit insert rolls the change back: nothing of the write stays, the error is the answer.
func TestAFailedAuditWriteLeavesTheChangeUnwritten(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "gitea", nil)
	h.clean()
	h.audit.fail = errors.New("audit insert failed")
	before := h.servers.row(t, "gitea")
	err := app.SetStatus(ctx, h.deps, app.SetStatusCommand{Principal: admin, Slug: "gitea", Status: domain.StatusDisabled})
	if err == nil {
		t.Fatal("the failed audit write was not the answer")
	}
	if after := h.servers.row(t, "gitea"); after.Version != before.Version || after.Status != domain.StatusActive {
		t.Fatalf("the change stayed: %+v", after)
	}
	if len(*h.outbox) != 0 || len(h.audit.entries) != 0 {
		t.Fatalf("outbox %v, audit %v", *h.outbox, h.audit.entries)
	}
	t.Run("and a creation", func(t *testing.T) {
		if _, err := app.CreateServer(ctx, h.deps, createCmd("other", nil)); err == nil {
			t.Fatal("created without its audit")
		}
		if got, _ := h.servers.FindBySlug(ctx, "other"); got != nil {
			t.Fatal("the server was stored")
		}
	})
}
