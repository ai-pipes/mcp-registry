package infra_test

import (
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/infra"
)

func TestNewUUIDs(t *testing.T) {
	ids := infra.NewUUIDs()
	seen := map[string]bool{}
	for range 1000 {
		id := ids.New()
		if seen[id] {
			t.Fatalf("duplicate id %s", id)
		}
		seen[id] = true
		if !kernel.IsUserID(id) {
			t.Fatalf("%q is not a valid id", id)
		}
		if id[14] != '4' {
			t.Fatalf("%q is not a version 4 uuid", id)
		}
	}
}
