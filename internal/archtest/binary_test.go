package archtest

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestNoBinaryLinksTestSupport pins that the binaries never depend on test-support packages (the
// test identity provider, the Postgres test helper, the contract checker, the client CLI's fakes):
// an import of one from non-test code would ship it. It judges the main packages under cmd/ (a
// new binary is covered by itself), not every package there: the CLI's test support lives under
// cmd/ too.
func TestNoBinaryLinksTestSupport(t *testing.T) {
	list := exec.Command("go", "list", "-f", "{{if eq .Name \"main\"}}{{.ImportPath}}{{end}}", "./cmd/...")
	list.Dir = repoRoot
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list ./cmd/...: %v", err)
	}
	mains := strings.Fields(string(out))
	cmd := exec.Command("go", append([]string{"list", "-deps"}, mains...)...)
	cmd.Dir = repoRoot
	out, err = cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %v: %v", mains, err)
	}
	deps := strings.Fields(string(out))
	for _, want := range []string{"/cmd/mcp-registry", "/cmd/skills-registry/internal/cli"} {
		if !slices.ContainsFunc(deps, func(d string) bool { return strings.HasSuffix(d, want) }) {
			t.Fatalf("go list did not report %s: the check would pass vacuously", want)
		}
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
		"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest",
	}
	if bad := testSupportDeps(deps); len(bad) != 4 {
		t.Fatalf("found %v, want the four test-support packages", bad)
	}
	if bad := testSupportDeps(deps[:2]); len(bad) != 0 {
		t.Fatalf("found %v in a clean list", bad)
	}
}

func testSupportDeps(deps []string) []string {
	var bad []string
	for _, d := range deps {
		for _, suffix := range []string{"/oidctest", "/pgtest", "/schematest", "/clitest"} {
			if strings.HasSuffix(d, suffix) {
				bad = append(bad, d)
			}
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

// TestCLIBinaryLinksNoServer: the client CLI (cmd/skills-registry) links nothing of the server or
// the enterprise edition, whatever its imports go through (cli-no-server is the lint's view of the
// same rule; the lint cannot forbid internal/kernel, a common component, so this test is what
// catches it).
// It is judged for the host and for Windows and macOS, which the CLI is shipped for too (a file
// with a build constraint could import something only there).
func TestCLIBinaryLinksNoServer(t *testing.T) {
	for _, goos := range []string{"", "windows", "darwin"} {
		t.Run("GOOS="+goos, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", "./cmd/skills-registry")
			cmd.Dir = repoRoot
			if goos != "" {
				cmd.Env = append(os.Environ(), "GOOS="+goos)
			}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list -deps ./cmd/skills-registry: %v", err)
			}
			deps := strings.Fields(string(out))
			if !slices.Contains(deps, "github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/cli") {
				t.Fatal("go list did not report cmd/skills-registry/internal/cli: the check would pass vacuously")
			}
			if goos == "windows" && !slices.Contains(deps, "golang.org/x/sys/windows") {
				t.Fatal("go list did not report golang.org/x/sys/windows: GOOS was not applied")
			}
			if bad := serverDeps(deps); len(bad) != 0 {
				t.Fatalf("the client CLI links the server: %v", bad)
			}
		})
	}
}

// TestServerDepsFindsThem is the failing fixture of that rule: a dependency list that has server
// and enterprise packages.
func TestServerDepsFindsThem(t *testing.T) {
	deps := []string{
		"fmt", "github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/cli",
		"github.com/ai-pipes/mcp-registry/internal/kernel",
		"github.com/ai-pipes/mcp-registry/ee/platform/eeapp",
		"github.com/someone/else/internal/thing", // another module's internal is not ours
	}
	if bad := serverDeps(deps); len(bad) != 2 {
		t.Fatalf("found %v, want the kernel and the ee package", bad)
	}
	if bad := serverDeps(deps[:2]); len(bad) != 0 {
		t.Fatalf("found %v in a clean list", bad)
	}
}

// serverDeps returns the packages of this module's internal/ and ee/ trees in a dependency list.
func serverDeps(deps []string) []string {
	var bad []string
	for _, d := range deps {
		if strings.HasPrefix(d, "github.com/ai-pipes/mcp-registry/internal/") || strings.HasPrefix(d, "github.com/ai-pipes/mcp-registry/ee/") {
			bad = append(bad, d)
		}
	}
	return bad
}

// TestServerBinariesDoNotLinkGRPC: the traces are exported over HTTP with our own client, because
// OpenTelemetry's ready exporters link gRPC (internal/platform/tracing).
func TestServerBinariesDoNotLinkGRPC(t *testing.T) {
	for _, binary := range []string{"./cmd/mcp-registry", "./cmd/mcp-registry-ee"} {
		t.Run(binary, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", binary)
			cmd.Dir = repoRoot
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("go list -deps %s: %v", binary, err)
			}
			deps := strings.Fields(string(out))
			if !slices.ContainsFunc(deps, func(d string) bool { return strings.HasSuffix(d, "/internal/platform/app") }) {
				t.Fatal("go list did not report the composition: the check would pass vacuously")
			}
			if bad := grpcDeps(deps); len(bad) != 0 {
				t.Fatalf("%s links gRPC: %v", binary, bad)
			}
		})
	}
}

// TestGRPCDepsFindsThem is the failing fixture of that rule: a dependency list that has gRPC.
func TestGRPCDepsFindsThem(t *testing.T) {
	deps := []string{
		"google.golang.org/protobuf/proto", "google.golang.org/grpcx",
		"google.golang.org/grpc", "google.golang.org/grpc/codes",
	}
	if bad := grpcDeps(deps); len(bad) != 2 {
		t.Fatalf("found %v, want the two packages of gRPC", bad)
	}
	if bad := grpcDeps(deps[:2]); len(bad) != 0 {
		t.Fatalf("found %v in a clean list", bad)
	}
}

// grpcDeps returns the packages of google.golang.org/grpc in a dependency list.
func grpcDeps(deps []string) []string {
	var bad []string
	for _, d := range deps {
		if d == "google.golang.org/grpc" || strings.HasPrefix(d, "google.golang.org/grpc/") {
			bad = append(bad, d)
		}
	}
	return bad
}
