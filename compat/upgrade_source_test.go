//go:build compat

package compat_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The upgrade scenario's source under make compat and make compat-reference-run (CI's jobs compat and
// compat-reference) is a published 2.x release pinned by digest (UPGRADE_FROM_IMAGE, with the CLI
// REFERENCE_CLI), not the reference: UPGRADING.md promises an upgrade from any 2.x, so the source
// does not move with the reference. The Makefile names it once, make compat-reference pulls it, and
// CI takes it from there. Docker-free.
func TestUpgradeSourceIsAPinned2xRelease(t *testing.T) {
	raw, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		prefix string
		want   *regexp.Regexp
	}{
		{"UPGRADE_FROM_IMAGE := ", regexp.MustCompile(`^ghcr\.io/ai-pipes/mcp-registry:2\.\d+\.\d+@sha256:[0-9a-f]{64}$`)},
		{"COMPAT_UPGRADE_FROM := ", regexp.MustCompile(`^\$\(UPGRADE_FROM_IMAGE\)$`)},
		{"UPGRADE_FROM_CLI := ", regexp.MustCompile(`^\$\(REFERENCE_CLI\)$`)},
		{"docker pull -q $(UPGRADE_FROM_IMAGE", regexp.MustCompile(`^\)$`)},
	} {
		var found []string
		for line := range strings.Lines(string(raw)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), c.prefix); ok {
				found = append(found, v)
			}
		}
		if len(found) != 1 || !c.want.MatchString(found[0]) {
			t.Errorf("Makefile: %q lines %q, want exactly one matching %s", c.prefix, found, c.want)
		}
	}
	ci, err := os.ReadFile("../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ci), "compat-upgrade-from") || strings.Contains(string(ci), "COMPAT_UPGRADE_FROM") {
		t.Error("ci.yml names an upgrade source: make compat and make compat-reference-run take it from the Makefile")
	}
}
