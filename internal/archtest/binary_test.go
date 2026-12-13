package archtest

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestNoBinaryLinksTestSupport pins that the server binaries never depend on test-support
// packages (the test identity provider, the Postgres test helper, the contract checker): once the identity module is
// wired into cmd/..., an import of one from non-test code would ship it.
func TestNoBinaryLinksTestSupport(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "./cmd/...")
	cmd.Dir = repoRoot
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps ./cmd/...: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.ContainsFunc(deps, func(d string) bool { return strings.HasSuffix(d, "/cmd/mcp-registry") }) {
		t.Fatal("go list did not report cmd/mcp-registry: the check would pass vacuously")
	}
	if bad := testSupportDeps(deps); len(bad) != 0 {
		t.Fatalf("a binary under cmd/ depends on test-support packages: %v", bad)
	}
}

// TestTestSupportDepsFindsThem is the failing fixture of that rule: a dependency list that has one.
func TestTestSupportDepsFindsThem(t *testing.T) {
	deps := []string{
		"fmt", "github.com/ai-pipes/mcp-registry/internal/kernel",
		"github.com/ai-pipes/mcp-registry/internal/modules/identity/infra/oidctest",
		"github.com/ai-pipes/mcp-registry/internal/platform/pgtest",
		"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest",
	}
	if bad := testSupportDeps(deps); len(bad) != 3 {
		t.Fatalf("found %v, want the three test-support packages", bad)
	}
	if bad := testSupportDeps(deps[:2]); len(bad) != 0 {
		t.Fatalf("found %v in a clean list", bad)
	}
}

func testSupportDeps(deps []string) []string {
	var bad []string
	for _, d := range deps {
		if strings.HasSuffix(d, "/oidctest") || strings.HasSuffix(d, "/pgtest") || strings.HasSuffix(d, "/schematest") {
			bad = append(bad, d)
		}
	}
	return bad
}

// TestCoreBinaryLinksNoEE: the core binary (MIT) links nothing of the enterprise edition, whatever
// its imports go through (core-imports-ee is the lint's view of the same rule).
// It is judged with the image's build tag onnx too (go list resolves it without compiling cgo).
func TestCoreBinaryLinksNoEE(t *testing.T) {
	for _, tags := range []string{"", "onnx"} {
		t.Run("tags="+tags, func(t *testing.T) {
			args := []string{"list", "-deps"}
			if tags != "" {
				args = append(args, "-tags", tags)
			}
			cmd := exec.Command("go", append(args, "./cmd/mcp-registry")...)
			cmd.Dir = repoRoot
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go %v ./cmd/mcp-registry: %v", args, err)
			}
			deps := strings.Fields(string(out))
			if !slices.ContainsFunc(deps, func(d string) bool { return strings.HasSuffix(d, "/internal/platform/app") }) {
				t.Fatal("go list did not report the composition: the check would pass vacuously")
			}
			if tags == "onnx" && !slices.Contains(deps, "github.com/yalue/onnxruntime_go") {
				t.Fatal("go list -tags onnx did not report the ONNX binding: the tag was not applied")
			}
			if bad := eeDeps(deps); len(bad) != 0 {
				t.Fatalf("the core binary links the enterprise edition: %v", bad)
			}
		})
	}
}

// TestEEDepsFindsThem is the failing fixture of that rule: a dependency list that has ee packages.
func TestEEDepsFindsThem(t *testing.T) {
	deps := []string{
		"fmt", "github.com/ai-pipes/mcp-registry/internal/platform/app",
		"github.com/ai-pipes/mcp-registry/ee/platform/eeapp",
		"github.com/ai-pipes/mcp-registry/ee/migrations",
		"github.com/someone/else/ee/thing",                        // another module's ee is not ours
		"github.com/ai-pipes/mcp-registry/internal/modules/feeds", // not a path segment ee
	}
	if bad := eeDeps(deps); len(bad) != 2 {
		t.Fatalf("found %v, want the two packages of ee/", bad)
	}
	if bad := eeDeps(deps[:2]); len(bad) != 0 {
		t.Fatalf("found %v in a clean list", bad)
	}
}

// eeDeps returns the packages of this module's ee/ tree in a dependency list.
func eeDeps(deps []string) []string {
	var bad []string
	for _, d := range deps {
		if strings.HasPrefix(d, "github.com/ai-pipes/mcp-registry/ee/") {
			bad = append(bad, d)
		}
	}
	return bad
}
