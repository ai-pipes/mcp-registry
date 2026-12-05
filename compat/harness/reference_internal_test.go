//go:build compat

package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestReferenceImageFollowsItsVariable(t *testing.T) {
	t.Setenv(referenceImageVar, "")
	t.Setenv("COMPAT_IMAGE", "")
	if got := ReferenceImage(); got != defaultReferenceImage {
		t.Fatalf("default reference %q, want %q", got, defaultReferenceImage)
	}
	if ReferenceImage() == DefaultImage() {
		t.Fatalf("the default reference %q is the default image under test", ReferenceImage())
	}
	if got := ReferenceCLI(); got != "mcp-registry" {
		t.Fatalf("reference CLI %q", got)
	}
	t.Setenv(referenceImageVar, "ref:custom")
	t.Setenv("COMPAT_IMAGE", "under:test")
	if got := ReferenceImage(); got != "ref:custom" {
		t.Fatalf("reference %q, want the value of %s and not the image under test", got, referenceImageVar)
	}
	t.Setenv("COMPAT_CLI", "under-test-cli")
	if got := ReferenceCLI(); got != "mcp-registry" {
		t.Fatalf("reference CLI %q follows the image under test", got)
	}
}

// The reference is the published 2.4.0, pinned by the digest of its multi-arch index, and every
// place that names it names the same pin: the Makefile (compat-reference, compat-reference-run, the
// upgrade source, the self-check base, the release rehearsal) and the default base of
// compat/selfcheck/Dockerfile.
func TestTheReferenceIsPinnedByDigestTheSameEverywhere(t *testing.T) {
	pinned := regexp.MustCompile(`^ghcr\.io/ai-pipes/mcp-registry:2\.4\.0@sha256:[0-9a-f]{64}$`)
	if !pinned.MatchString(defaultReferenceImage) {
		t.Fatalf("defaultReferenceImage %q is not the published 2.4.0 pinned by digest", defaultReferenceImage)
	}
	for _, c := range []struct{ file, prefix, want string }{
		{filepath.Join("..", "..", "Makefile"), "REFERENCE_IMAGE := ", defaultReferenceImage},
		{filepath.Join("..", "..", "Makefile"), "REFERENCE_CLI := ", referenceCLI},
		{filepath.Join("..", "selfcheck", "Dockerfile"), "ARG BASE=", defaultReferenceImage},
	} {
		raw, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for line := range strings.Lines(string(raw)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), c.prefix); ok {
				found = append(found, v)
			}
		}
		if len(found) != 1 || found[0] != c.want {
			t.Errorf("%s: %q lines %q, want exactly one with %q", c.file, c.prefix, found, c.want)
		}
	}
}
