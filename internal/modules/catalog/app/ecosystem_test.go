package app_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/app"
	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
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

type recordingPublisher struct{ calls [][]app.EcosystemSection }

func (p *recordingPublisher) PublishSections(_ context.Context, sections []app.EcosystemSection) error {
	p.calls = append(p.calls, sections)
	return nil
}

type failingPublisher struct{ err error }

func (p failingPublisher) PublishSections(context.Context, []app.EcosystemSection) error {
	return p.err
}

func server(slug, name string, open bool, status domain.ServerStatus) domain.ServerState {
	return domain.ServerState{Slug: slug, Name: name, OpenToEcosystem: open, Status: status, Auth: domain.AuthMode{Kind: domain.AuthNone}}
}

// personal is an open server whose stored row has personal credentials: a replica of an older
// release, which does not know the flag, can switch an open server to them.
func personal(slug string, kind domain.AuthKind) domain.ServerState {
	s := server(slug, slug, true, domain.StatusActive)
	s.Auth = domain.AuthMode{Kind: kind}
	return s
}

func depsWithServers(t *testing.T, servers ...domain.ServerState) (app.Deps, *recordingPublisher) {
	t.Helper()
	h := newHarness()
	for _, s := range servers {
		h.servers.rows[s.Slug] = s
	}
	pub := &recordingPublisher{}
	deps := h.deps
	deps.Ecosystem = pub
	return deps, pub
}

func TestPublishEcosystemSectionsSendsOpenServersBySlug(t *testing.T) {
	deps, pub := depsWithServers(t,
		server("jira", "Jira", true, domain.StatusActive),
		server("git", "Git", true, domain.StatusDisabled),
		server("wiki", "Wiki", false, domain.StatusActive))
	if err := app.PublishEcosystemSections(ctx, deps); err != nil {
		t.Fatal(err)
	}
	want := [][]app.EcosystemSection{{{Name: "git", Title: "Git"}, {Name: "jira", Title: "Jira"}}}
	if !reflect.DeepEqual(pub.calls, want) {
		t.Fatalf("published %#v", pub.calls)
	}
}

func TestPublishEcosystemSectionsSkipsPersonalCredentials(t *testing.T) {
	deps, pub := depsWithServers(t,
		server("git", "Git", true, domain.StatusActive),
		personal("mail", domain.AuthPATUser),
		personal("drive", domain.AuthOAuthUser))
	if err := app.PublishEcosystemSections(ctx, deps); err != nil {
		t.Fatal(err)
	}
	want := [][]app.EcosystemSection{{{Name: "git", Title: "Git"}}}
	if !reflect.DeepEqual(pub.calls, want) {
		t.Fatalf("published %#v", pub.calls)
	}
}

// The list is the whole list: closing the last open server has to reach the registry too.
func TestPublishEcosystemSectionsSendsAnEmptyList(t *testing.T) {
	deps, pub := depsWithServers(t, server("wiki", "Wiki", false, domain.StatusActive))
	if err := app.PublishEcosystemSections(ctx, deps); err != nil {
		t.Fatal(err)
	}
	if want := [][]app.EcosystemSection{{}}; !reflect.DeepEqual(pub.calls, want) {
		t.Fatalf("published %#v", pub.calls)
	}
}

func TestPublishEcosystemSectionsOffAndFailing(t *testing.T) {
	deps, _ := depsWithServers(t, server("git", "Git", true, domain.StatusActive))
	deps.Ecosystem = nil
	if err := app.PublishEcosystemSections(ctx, deps); err != nil {
		t.Fatalf("off: %v", err)
	}
	deps.Ecosystem = failingPublisher{err: errors.New("unreachable")}
	if err := app.PublishEcosystemSections(ctx, deps); err == nil {
		t.Fatal("a failure must reach the outbox for a retry")
	}
}
