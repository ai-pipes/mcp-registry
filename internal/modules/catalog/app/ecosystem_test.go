package app_test

import (
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
)

func TestOpenToEcosystemSetting(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "gitea", nil, func(f *app.ServerFields) { f.OpenToEcosystem = ptr(true) })
	if !h.servers.row(t, "gitea").OpenToEcosystem {
		t.Fatal("not open")
	}
	update := func(mut ...func(*app.ServerFields)) app.ServerView {
		t.Helper()
		v, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields(mut...)})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// A client that does not send the field keeps it.
	if !update().OpenToEcosystem {
		t.Fatal("an edit without the field closed the server")
	}
	if update(func(f *app.ServerFields) { f.OpenToEcosystem = ptr(false) }).OpenToEcosystem {
		t.Fatal("still open")
	}
}

// Opening a server to the agents publishes it, so who did it and which way is on record.
func TestEcosystemAudit(t *testing.T) {
	entry := func(from, to bool) kernel.AuditEntry {
		return kernel.AuditEntry{ActorID: ptr("admin-1"), Action: "server.ecosystem", Target: ptr("gitea"), Meta: map[string]any{"from": from, "to": to}}
	}
	open := func(v bool) func(*app.ServerFields) {
		return func(f *app.ServerFields) { f.OpenToEcosystem = ptr(v) }
	}

	for name, mut := range map[string][]func(*app.ServerFields){"created without the field": nil, "created closed": {open(false)}} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			h.mustCreate(t, "gitea", nil, mut...)
			equalStrings(t, h.audit.actions(), []string{"server.create"})
		})
	}

	t.Run("created open, closed and opened again", func(t *testing.T) {
		h := newHarness()
		h.mustCreate(t, "gitea", nil, open(true))
		if len(h.audit.entries) != 2 || h.audit.entries[0].Action != "server.create" || !reflect.DeepEqual(h.audit.entries[1], entry(false, true)) {
			t.Fatalf("audit %+v", h.audit.entries)
		}
		update := func(mut ...func(*app.ServerFields)) {
			t.Helper()
			h.clean()
			if _, err := app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields(mut...)}); err != nil {
				t.Fatal(err)
			}
		}
		changed := func(from, to bool) {
			t.Helper()
			if len(h.audit.entries) != 2 || h.audit.entries[0].Action != "server.update" || !reflect.DeepEqual(h.audit.entries[1], entry(from, to)) {
				t.Fatalf("audit %+v", h.audit.entries)
			}
		}
		update(open(false))
		changed(true, false)
		// The same value and a client that does not send the field change nothing.
		for _, mut := range [][]func(*app.ServerFields){nil, {open(false)}} {
			update(mut...)
			equalStrings(t, h.audit.actions(), []string{"server.update"})
		}
		update(open(true))
		changed(false, true)
	})
}
