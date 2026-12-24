package app_test

import (
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func hideNew(f *app.ServerFields) { f.NewTools = ptr(domain.HideNewTools) }

func TestNewToolsSetting(t *testing.T) {
	h := newHarness()
	h.mustCreate(t, "gitea", nil)
	if got := h.servers.row(t, "gitea").NewTools; got != domain.ShowNewTools {
		t.Fatalf("default %q", got)
	}
	h.clean()
	update := func(mut ...func(*app.ServerFields)) (app.ServerView, error) {
		return app.UpdateServer(ctx, h.deps, app.UpdateServerCommand{Principal: admin, Slug: "gitea", Fields: fields(mut...)})
	}
	v, err := update(hideNew)
	if err != nil || v.NewTools != domain.HideNewTools {
		t.Fatalf("%+v %v", v, err)
	}
	want := kernel.AuditEntry{ActorID: ptr("admin-1"), Action: "server.new_tools", Target: ptr("gitea"), Meta: map[string]any{"from": "show", "to": "hide"}}
	if len(h.audit.entries) != 2 || h.audit.entries[0].Action != "server.update" || !reflect.DeepEqual(h.audit.entries[1], want) {
		t.Fatalf("audit %+v", h.audit.entries)
	}
	h.clean()
	// A client that does not send the field keeps it; the same value is no change.
	for _, mut := range [][]func(*app.ServerFields){nil, {hideNew}} {
		if v, err = update(mut...); err != nil || v.NewTools != domain.HideNewTools {
			t.Fatalf("%+v %v", v, err)
		}
	}
	equalStrings(t, h.audit.actions(), []string{"server.update", "server.update"})
	h.clean()
	_, err = update(func(f *app.ServerFields) { f.NewTools = ptr(domain.NewTools("")) })
	wantError(t, err, "invalid_request", "newTools: must be one of show, hide")
	if len(h.audit.entries) != 0 {
		t.Fatal("a refused edit is audited")
	}
}

// The first synchronisation, one an administrator starts and one without a person (the schedule and
// a list_changed notification) all hide a new tool, and nothing else.
func TestEverySynchronisationHidesNewTools(t *testing.T) {
	h := newSyncHarness()
	h.mustCreate(t, "gitea", nil, hideNew)
	hidden := func(name string) bool {
		t.Helper()
		st, ok := h.tools.row("gitea", name)
		if !ok {
			t.Fatalf("%s is not stored", name)
		}
		return st.Hidden
	}
	sync := func(p *app.Principal, tools ...kernel.UpstreamTool) {
		t.Helper()
		h.upstream.tools = tools
		if _, err := h.sync(p, "gitea"); err != nil {
			t.Fatal(err)
		}
	}
	sync(&admin, utool("first"))
	if !hidden("first") {
		t.Fatal("the first synchronisation shows a tool")
	}
	if err := app.SetToolsHidden(ctx, h.deps, app.SetToolsHiddenCommand{Principal: admin, Server: "gitea", Tools: []string{"first"}}); err != nil {
		t.Fatal(err)
	}
	other := utool("first", func(u *kernel.UpstreamTool) { u.Description = ptr("changed") })
	sync(nil, other, utool("second"))
	if hidden("first") || !hidden("second") {
		t.Fatalf("first hidden %v, second hidden %v", hidden("first"), hidden("second"))
	}
	sync(nil, utool("second"))
	sync(nil, utool("first"), utool("second"))
	if hidden("first") {
		t.Fatal("a tool that came back lost its state")
	}
}
