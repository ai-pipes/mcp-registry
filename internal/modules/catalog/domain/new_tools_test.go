package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestReconcileHidesOnlyNamesTheServerNeverHad(t *testing.T) {
	state := func(hidden, removed bool) func(*domain.ToolState) {
		return func(s *domain.ToolState) {
			s.Hidden = hidden
			if removed {
				s.RemovedAt = &t0
			}
		}
	}
	existing := []*domain.Tool{
		stored("changed", state(false, false)),
		stored("returned", state(false, true)),
		stored("returned_hidden", state(true, true)),
		stored("going", state(false, false)),
	}
	changed := snap("changed", func(s *domain.ToolSnapshot) { s.Description = "other" })
	r := domain.ReconcileTools("gitea", domain.HideNewTools, existing,
		[]domain.ToolSnapshot{snap("new"), changed, snap("returned"), snap("returned_hidden")}, t1)
	got := map[string]bool{}
	for _, tool := range r.Upserts {
		got[tool.Name()] = tool.Hidden()
	}
	want := map[string]bool{"new": true, "changed": false, "returned": false, "returned_hidden": true, "going": false}
	for name, hidden := range want {
		if h, ok := got[name]; !ok || h != hidden {
			t.Errorf("%s: written %v, hidden %v, want %v", name, ok, h, hidden)
		}
	}
	// The index learns of the hidden tool as of any other: it reads the visible ones itself.
	if len(r.AddedRefs) != 3 || r.AddedRefs[0] != "gitea.new" {
		t.Fatalf("added %v", r.AddedRefs)
	}
}

func TestNewToolsOfAServer(t *testing.T) {
	s := make1(t)
	if s.NewTools() != domain.ShowNewTools {
		t.Fatalf("default %q", s.NewTools())
	}
	s.PullEvents()
	if _, err := s.Update(domain.Changes{NewTools: domain.Some(domain.HideNewTools)}, t1); err != nil || s.NewTools() != domain.HideNewTools {
		t.Fatalf("%q %v", s.NewTools(), err)
	}
	if len(s.PullEvents()) != 0 {
		t.Fatal("the setting changes nothing in the search index")
	}
	if _, err := s.Update(domain.Changes{Name: domain.Some("Other")}, t1); err != nil || s.NewTools() != domain.HideNewTools {
		t.Fatalf("an edit of the name: %q %v", s.NewTools(), err)
	}
	_, err := s.Update(domain.Changes{NewTools: domain.Some(domain.NewTools("ask"))}, t1)
	wantMsg(t, err, "invalid_server", "new tools must be show or hide")
	if s := make1(t, func(p *domain.NewServerParams) { p.NewTools = domain.HideNewTools }); s.NewTools() != domain.HideNewTools {
		t.Fatalf("created with %q", s.NewTools())
	}
	if s := domain.RehydrateServer(domain.ServerState{Slug: "x"}); s.NewTools() != domain.ShowNewTools {
		t.Fatalf("not set: %q", s.NewTools())
	}
}
