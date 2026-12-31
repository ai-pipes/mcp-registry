package domain_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/catalog/domain"
)

func TestAnA2AServerIsNotWatched(t *testing.T) {
	st := domain.ServerState{Slug: "x", Status: domain.StatusActive, ToolsListChanged: new(bool)}
	*st.ToolsListChanged = true
	if !domain.Watchable(domain.RehydrateServer(st)) {
		t.Fatal("an mcp server that announced changes is watched")
	}
	st.Kind = domain.KindA2A
	if domain.Watchable(domain.RehydrateServer(st)) {
		t.Fatal("watched")
	}
}
