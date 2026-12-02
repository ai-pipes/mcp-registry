//go:build compat

package compat_test

import (
	"os"
	"strings"
	"testing"
)

// The upgrade scenario's source under make compat and make compat-reference-run (CI's jobs compat and
// compat-reference) is the reference itself (REFERENCE_IMAGE, the published release pinned by
// digest, and its CLI REFERENCE_CLI): every migration a new 2.x adds is judged on the data the last
// release wrote. The Makefile names no other image for it, and CI takes it from there (make
// compat-reference pulls it). Docker-free.
func TestUpgradeSourceIsTheReference(t *testing.T) {
	raw, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ prefix, want string }{
		{"COMPAT_UPGRADE_FROM := ", "$(REFERENCE_IMAGE)"},
		{"UPGRADE_FROM_CLI := ", "$(REFERENCE_CLI)"},
	} {
		var found []string
		for line := range strings.Lines(string(raw)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), c.prefix); ok {
				found = append(found, v)
			}
		}
		if len(found) != 1 || found[0] != c.want {
			t.Errorf("Makefile: %q lines %q, want exactly one with %q", c.prefix, found, c.want)
		}
	}
	if strings.Contains(string(raw), "UPGRADE_FROM_IMAGE") {
		t.Error("the Makefile names an upgrade source of its own (UPGRADE_FROM_IMAGE): the source is the reference")
	}
	ci, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ci), "compat-upgrade-from") || strings.Contains(string(ci), "COMPAT_UPGRADE_FROM") {
		t.Error("ci.yml names an upgrade source: make compat and make compat-reference-run take the reference from the Makefile")
	}
}
