//go:build integration

package infra

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/search/domain"
)

// More tools than the limit match better but are closed to the person: the one that is not is found,
// by text and by vector.
func TestDeniedRefsAreLeftOutBeforeTheLimit(t *testing.T) {
	_, idx := setupIndex(t)
	f := domain.ToolFilter{Servers: []string{"s"}}
	for i := range 60 {
		ref := fmt.Sprintf("s.a%02d", i)
		put(t, idx, ref, "s", atCosine(0.99))
		f.DeniedRefs = append(f.DeniedRefs, ref)
	}
	put(t, idx, "s.z", "s", atCosine(0.9))
	want := []string{"s.z"}
	if got := refsOf(must(idx.VectorCandidates(t.Context(), unit(0), 50, 0.5, f))); !reflect.DeepEqual(got, want) {
		t.Fatalf("vector: %v", got)
	}
	// Every document of put matches its server's name.
	if got := refsOf(must(idx.FTSCandidates(t.Context(), "s", 50, f))); !reflect.DeepEqual(got, want) {
		t.Fatalf("text: %v", got)
	}
	f.DeniedRefs = nil
	if got := must(idx.FTSCandidates(t.Context(), "s", 50, f)); len(got) != 50 {
		t.Fatalf("control: %d", len(got))
	}
}
