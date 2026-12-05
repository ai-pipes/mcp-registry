package archtest

import (
	"slices"
	"testing"
)

// TestEveryComponentMatchesADirectory: with allow.ignoreNotFoundComponents on (for the enterprise
// module template), a component whose path matches nothing would be skipped silently; this keeps
// every other component honest.
func TestEveryComponentMatchesADirectory(t *testing.T) {
	v, err := UnmatchedComponents(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range v {
		t.Errorf("component %s matches no directory", c)
	}
}

func TestUnmatchedComponentsNamesTheGlob(t *testing.T) {
	v, err := UnmatchedComponents("testdata/component-unmatched")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(v, []string{"missing: missing/**"}) {
		t.Fatalf("got %v", v)
	}
}
