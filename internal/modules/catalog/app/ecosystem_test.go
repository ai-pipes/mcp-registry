package app_test

import (
	"testing"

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
