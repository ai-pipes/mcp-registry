//go:build compat

package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestReferenceImageFollowsItsVariable(t *testing.T) {
	t.Setenv(referenceImageVar, "")
	t.Setenv(referenceCLIVar, "")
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
	t.Setenv(referenceCLIVar, "node dist/cli.js")
	if got := ReferenceCLI(); got != "node dist/cli.js" {
		t.Fatalf("reference CLI %q, want the value of %s", got, referenceCLIVar)
	}
}

func TestVectorReferenceImageFollowsItsVariable(t *testing.T) {
	t.Setenv(vectorReferenceImageVar, "")
	t.Setenv(referenceImageVar, "ref:custom")
	t.Setenv("COMPAT_IMAGE", "under:test")
	if got := VectorReferenceImage(); got != defaultVectorReferenceImage {
		t.Fatalf("default vector reference %q, want %q (not the reference, not the image under test)", got, defaultVectorReferenceImage)
	}
	t.Setenv(vectorReferenceImageVar, "vec:custom")
	if got := VectorReferenceImage(); got != "vec:custom" {
		t.Fatalf("vector reference %q, want the value of %s", got, vectorReferenceImageVar)
	}
}

func TestReferenceRunArgvHasNoNetworkAndReadOnlyMounts(t *testing.T) {
	argv := referenceRunArgv("ref:img", ReferenceRun{Mounts: []string{"/a:/b"}, Args: []string{"node", "x.mjs"}})
	for _, want := range [][]string{{"--network", "none"}, {"-v", "/a:/b:ro"}, {"--entrypoint", "node", "ref:img"}} {
		if i := slices.Index(argv, want[0]); i < 0 || !slices.Equal(argv[i:i+len(want)], want) {
			t.Fatalf("%v is missing %v", argv, want)
		}
	}
	if argv[len(argv)-1] != "ref:img" {
		t.Fatalf("the image must come last before the arguments: %v", argv)
	}
}

// The reference is the published 2.0.0 and the vector reference the published 1.0.1, each pinned by
// the digest of its multi-arch index, and every place that names one names the same pin: the
// Makefile (compat-reference, compat-reference-run, the parity run, the self-check base) and the
// default base of compat/selfcheck/Dockerfile.
func TestTheReferenceIsPinnedByDigestTheSameEverywhere(t *testing.T) {
	pinned := regexp.MustCompile(`^ghcr\.io/ai-pipes/mcp-registry:2\.0\.0@sha256:[0-9a-f]{64}$`)
	if !pinned.MatchString(defaultReferenceImage) {
		t.Fatalf("defaultReferenceImage %q is not the published 2.0.0 pinned by digest", defaultReferenceImage)
	}
	vector := regexp.MustCompile(`^ghcr\.io/ai-pipes/mcp-registry:1\.0\.1@sha256:[0-9a-f]{64}$`)
	if !vector.MatchString(defaultVectorReferenceImage) {
		t.Fatalf("defaultVectorReferenceImage %q is not the published 1.0.1 pinned by digest", defaultVectorReferenceImage)
	}
	for _, c := range []struct{ file, prefix, want string }{
		{filepath.Join("..", "..", "Makefile"), "REFERENCE_IMAGE := ", defaultReferenceImage},
		{filepath.Join("..", "..", "Makefile"), "REFERENCE_CLI := ", referenceCLI},
		{filepath.Join("..", "..", "Makefile"), "VECTOR_REFERENCE_IMAGE := ", defaultVectorReferenceImage},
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
