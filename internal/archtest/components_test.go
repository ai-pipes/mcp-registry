package archtest

import (
	"slices"
	"testing"
)

// TestEveryComponentMatchesADirectory: a component whose path matches nothing would be skipped
// silently were allow.ignoreNotFoundComponents on; this keeps every component honest either way.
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
