package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const repoRoot = "../.."

// pinnedTool returns the module@version reference the Makefile pins for a tool target.
func pinnedTool(t *testing.T, target string) string {
	t.Helper()
	out, err := exec.Command("make", "-s", "-C", repoRoot, target).Output()
	if err != nil {
		t.Fatalf("make %s: %v", target, err)
	}
	return strings.TrimSpace(string(out))
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyTree copies every file below src into dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		writeFile(t, filepath.Join(dst, rel), readFile(t, path))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// skeletonRoots are the trees of the repository that .go-arch-lint.yml classifies (its workdir is
// the repository root; compat, tools and node_modules are excluded there).
var skeletonRoots = []string{"cmd", "ee", "internal", "migrations"}

// skeleton writes an empty package (doc.go, with the package's own name) for every directory of
// the repository's classified trees that holds Go code, except this package, so the real
// .go-arch-lint.yml finds every component. A fixture is overlaid on it and adds its single
// violation.
func skeleton(t *testing.T, dst string) {
	t.Helper()
	for _, root := range skeletonRoots {
		err := filepath.WalkDir(filepath.Join(repoRoot, root), func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) && path == filepath.Join(repoRoot, root) {
				return filepath.SkipDir // a tree that does not exist yet
			}
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "archtest" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(repoRoot, filepath.Dir(path))
			writeFile(t, filepath.Join(dst, rel, "doc.go"), []byte("package "+packageName(t, path)+"\n"))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// packageName reads the package clause of a Go file.
func packageName(t *testing.T, path string) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	return f.Name.Name
}

type archReport struct {
	Payload struct {
		ExecutionWarnings      []json.RawMessage
		ArchWarningsDeps       []struct{ ComponentName, ResolvedImportName string }
		ArchWarningsNotMatched []json.RawMessage
		ArchWarningsDeepScan   []json.RawMessage
	}
}

// archLint runs the pinned go-arch-lint with the repository's real .go-arch-lint.yml against
// project, a directory holding go.mod and the classified trees. It returns the parsed report and the exit
// code (0 = clean).
func archLint(t *testing.T, project string) (archReport, int) {
	t.Helper()
	writeFile(t, filepath.Join(project, ".go-arch-lint.yml"), readFile(t, filepath.Join(repoRoot, ".go-arch-lint.yml")))
	cmd := exec.Command("go", "run", pinnedTool(t, "print-go-arch-lint"), "check", "--project-path", project, "--json", "--output-json-one-line")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("go-arch-lint did not run: %v\n%s", err, stderr.String())
		}
		code = exit.ExitCode()
	}
	var rep archReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("go-arch-lint output is not the expected JSON (%v):\n%s\n%s", err, stdout.String(), stderr.String())
	}
	return rep, code
}

// fixtureProject builds a temp project from the repo's go.mod, the skeleton and the fixture.
func fixtureProject(t *testing.T, fixture string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), readFile(t, filepath.Join(repoRoot, "go.mod")))
	skeleton(t, dir)
	copyTree(t, filepath.Join("testdata", fixture), dir)
	return dir
}

const modPath = "github.com/ai-pipes/mcp-registry/internal/"

// archFixtures maps each rule enforced by go-arch-lint to its fixture and the single import the
// fixture violates. go-arch-lint names components and import paths, not our rule names, so the
// import is what proves the fixture fails for the intended reason.
var archFixtures = []struct{ rule, fixture, component, badImport string }{
	{"domain-is-pure", "domain-is-pure", "catalog-domain", modPath + "modules/identity/domain"},
	{"application-only-domain", "application-only-domain", "catalog-app", modPath + "modules/search/app"},
	{"no-inward-infra", "no-inward-infra", "catalog-app", modPath + "modules/catalog/http"},
	{"deps-only-in-infra (vendors)", "deps-only-in-infra", "catalog-app", "github.com/jackc/pgx/v5"},
	{"deps-only-in-infra (x/oauth2 root package)", "deps-only-in-infra-oauth2", "catalog-app", "golang.org/x/oauth2"},
	{"deps-only-in-infra (ONNX binding)", "deps-only-in-infra-onnx", "catalog-app", "github.com/yalue/onnxruntime_go"},
	{"deps-only-in-infra (tokenizer)", "deps-only-in-infra-tokenizers", "catalog-app", "github.com/daulet/tokenizers"},
	{"deps-only-in-infra (x/text)", "deps-only-in-infra-xtext", "catalog-app", "golang.org/x/text/unicode/norm"},
	// The embedder's libraries are search/infra's alone: another module's infra may not use them.
	{"deps-only-in-infra (ONNX binding in another module's infra)", "embedder-libs-other-infra-onnx", "catalog-infra", "github.com/yalue/onnxruntime_go"},
	{"deps-only-in-infra (tokenizer in another module's infra)", "embedder-libs-other-infra-tokenizers", "catalog-infra", "github.com/daulet/tokenizers"},
	{"deps-only-in-infra (x/text in another module's infra)", "embedder-libs-other-infra-xtext", "catalog-infra", "golang.org/x/text/unicode/norm"},
	{"deps-only-in-infra (x/term is the composition's, not even infra's)", "deps-only-in-infra-term", "catalog-infra", "golang.org/x/term"},
	// The JSON Schema library is gateway/infra's alone: not an app layer, not another module's infra.
	{"deps-only-in-infra (YAML library)", "deps-only-in-infra-yaml", "catalog-app", "go.yaml.in/yaml/v3"},
	{"deps-only-in-infra (YAML library in another module's infra)", "yaml-other-infra", "catalog-infra", "go.yaml.in/yaml/v3"},
	{"deps-only-in-infra (JSON Schema library)", "deps-only-in-infra-jsonschema", "catalog-app", "github.com/santhosh-tekuri/jsonschema/v6"},
	{"deps-only-in-infra (JSON Schema library in another module's infra)", "jsonschema-other-infra", "catalog-infra", "github.com/santhosh-tekuri/jsonschema/v6"},
	{"modules-via-index", "modules-via-index", "gateway-infra", modPath + "modules/catalog/domain"},
	{"migrations-only-platform", "migrations-only-platform", "catalog-infra", "github.com/ai-pipes/mcp-registry/migrations"},
	// platform-leaves: modules reach platform only through the leaves, and only from http and infra.
	{"platform-leaves (app imports a leaf)", "app-imports-leaf", "catalog-app", modPath + "platform/logging"},
	{"platform-leaves (domain imports a leaf)", "domain-imports-leaf", "catalog-domain", modPath + "platform/db"},
	{"platform-leaves (a leaf imports a module)", "leaf-imports-module", "platform-httpx", modPath + "modules/catalog"},
	{"platform-leaves (a leaf imports the composition)", "leaf-imports-composition", "platform-db", modPath + "platform/config"},
	{"platform-leaves (a leaf imports a leaf it does not need)", "leaf-imports-leaf", "platform-db", modPath + "platform/httpx"},
	{"platform-leaves (http imports the composition)", "http-imports-composition", "catalog-http", modPath + "platform/app"},
	{"platform-leaves (http imports a storage leaf)", "http-imports-db", "catalog-http", modPath + "platform/db"},
	{"platform-leaves (infra imports the composition)", "infra-imports-composition", "catalog-infra", modPath + "platform/crypto"},
	{"platform-leaves (infra imports httpx)", "infra-imports-httpx", "catalog-infra", modPath + "platform/httpx"},
	{"platform-leaves (module root imports a leaf other than httpx)", "root-imports-leaf-other-than-httpx", "catalog-root", modPath + "platform/db"},
	{"no-inward-infra (module root imports infra)", "root-imports-infra", "catalog-root", modPath + "modules/catalog/infra"},
	{"platform-leaves (app imports pgtest)", "app-imports-pgtest", "catalog-app", modPath + "platform/pgtest"},
	{"platform-leaves (infra imports migrate)", "infra-imports-migrate", "catalog-infra", modPath + "platform/migrate"},
	{"platform-leaves (a leaf imports migrate)", "leaf-imports-migrate", "platform-outbox", modPath + "platform/migrate"},
	{"platform-leaves (http imports config)", "http-imports-config", "catalog-http", modPath + "platform/config"},
	{"no-inward-infra (module root imports its http)", "root-imports-http", "catalog-root", modPath + "modules/catalog/http"},
	{"modules-via-index (http imports another module's app)", "http-imports-other-module-internals", "catalog-http", modPath + "modules/identity/app"},
	// artifacts-http reaches neither the gateway (the MCP extension contract is structural) nor
	// search (it goes through the artifacts root), not even their roots.
	{"artifacts-http (imports the gateway)", "artifacts-http-imports-gateway", "artifacts-http", modPath + "modules/gateway"},
	{"artifacts-http (imports search)", "artifacts-http-imports-search", "artifacts-http", modPath + "modules/search"},
	{"no-inward-infra (domain imports its own infra)", "domain-imports-own-infra", "catalog-domain", modPath + "modules/catalog/infra"},
	// netguard-leaf: the address check of UPSTREAM_DENY_PRIVATE is for the infra layers and the
	// upstream client only, and imports nothing of the project.
	{"netguard-leaf (app imports netguard)", "app-imports-netguard", "catalog-app", modPath + "platform/netguard"},
	{"netguard-leaf (domain imports netguard)", "domain-imports-netguard", "catalog-domain", modPath + "platform/netguard"},
	{"netguard-leaf (http imports netguard)", "http-imports-netguard", "catalog-http", modPath + "platform/netguard"},
	{"netguard-leaf (module root imports netguard)", "root-imports-netguard", "catalog-root", modPath + "platform/netguard"},
	{"netguard-leaf (netguard imports a leaf)", "netguard-imports-leaf", "platform-netguard", modPath + "platform/logging"},
	// auditlog-leaf: the transactional audit writer is for the infra layers (next to outbox.Append)
	// and the composition; it imports nothing of the project but kernel.
	{"auditlog-leaf (the writer imports a module)", "auditlog-imports-module", "platform-auditlog", modPath + "modules/catalog"},
	{"auditlog-leaf (app imports the writer)", "app-imports-auditlog", "catalog-app", modPath + "platform/auditlog"},
	// upstream-client-injected: the upstream client is imported by no module layer (the composition
	// injects it as kernel.UpstreamClient) and imports no module.
	{"upstream-client-injected (infra imports the client)", "infra-imports-upstream", "catalog-infra", modPath + "platform/upstream"},
	{"upstream-client-injected (http imports the client)", "http-imports-upstream", "catalog-http", modPath + "platform/upstream"},
	{"upstream-client-injected (the client imports a module)", "upstream-imports-module", "platform-upstream", modPath + "modules/catalog"},
	// prometheus-outside-metrics: the Prometheus client is internal/platform/metrics' alone (depguard
	// holds the composition to it too, TestDepguardKeepsPrometheusInMetrics).
	{"prometheus-outside-metrics", "prometheus-outside-metrics", "gateway-infra", "github.com/prometheus/client_golang/prometheus"},
	{"prometheus-outside-metrics (infra imports the metrics package)", "infra-imports-metrics", "catalog-infra", modPath + "platform/metrics"},
	// otel-outside-tracing: OpenTelemetry is internal/platform/tracing's alone (depguard holds the
	// composition to it too, TestDepguardKeepsOTelInTracing).
	{"otel-outside-tracing", "otel-outside-tracing", "gateway-infra", "go.opentelemetry.io/otel/trace"},
	{"otel-outside-tracing (infra imports the tracing package)", "infra-imports-tracing", "catalog-infra", modPath + "platform/tracing"},
	// layer-self-dependency: a layer may import itself, nothing else follows from it.
	{"layer-self-dependency (domain still may not import its own app)", "domain-imports-own-app", "catalog-domain", modPath + "modules/catalog/app"},
	{"layer-self-dependency (an external test package is still checked)", "external-test-imports-app", "catalog-domain", modPath + "modules/catalog/app"},
	// core-imports-ee: nothing of internal/** or of the core binary depends on the enterprise
	// edition (ee/**, another licence).
	{"core-imports-ee (the composition imports ee)", "core-imports-ee", "platform", eePath + "platform/eeapp"},
	{"core-imports-ee (the core binary imports ee)", "core-imports-ee-cmd", "cmd-core", eePath + "platform/eeapp"},
	// cli-no-server: the client CLI (cmd/skills-registry) depends on nothing of internal/** or
	// ee/**; it talks to the server over REST.
	{"cli-no-server (the client CLI imports the server)", "cli-imports-server", "cmd-cli", modPath + "platform/httpx"},
	// The enterprise modules hold the core's layer rules.
	{"ee module layers (no-inward-infra: domain imports its own infra)", "ee-module-layers", "ee-scim-domain", eePath + "modules/scim/infra"},
}

const eePath = "github.com/ai-pipes/mcp-registry/ee/"

func TestEveryRuleHasAFailingFixture(t *testing.T) {
	for _, tc := range archFixtures {
		t.Run(tc.rule, func(t *testing.T) {
			// Each subtest builds its own temp project (t.TempDir) and runs the pinned tool on it;
			// nothing is shared but the read-only repository and the concurrency-safe Go caches.
			t.Parallel()
			rep, code := archLint(t, fixtureProject(t, tc.fixture))
			if code == 0 {
				t.Fatalf("fixture %s passed; a rule without a failing fixture does not count", tc.fixture)
			}
			deps := rep.Payload.ArchWarningsDeps
			if len(deps) != 1 || deps[0].ResolvedImportName != tc.badImport || deps[0].ComponentName != tc.component {
				t.Fatalf("want exactly one violation, %s importing %s; got %+v", tc.component, tc.badImport, deps)
			}
			if n := len(rep.Payload.ArchWarningsNotMatched) + len(rep.Payload.ArchWarningsDeepScan) + len(rep.Payload.ExecutionWarnings); n != 0 {
				t.Fatalf("fixture %s raises %d unrelated warnings: %+v", tc.fixture, n, rep.Payload)
			}
		})
	}
}

// TestInjectingAnAdapterIntoAPortIsAllowed pins allow.deepScan: false in .go-arch-lint.yml. The
// deep scan reads a concrete argument passed to an interface parameter as a dependency of the
// callee's package, which forbids dependency inversion itself. The fixture does exactly that
// (platform -> app.Use(infra adapter); app -> kernel function taking error with a domain error)
// and must raise nothing.
func TestInjectingAnAdapterIntoAPortIsAllowed(t *testing.T) {
	rep, code := archLint(t, fixtureProject(t, "adapter-into-port"))
	if code != 0 {
		t.Fatalf("injecting an adapter into a port was reported (is allow.deepScan back on?): %+v", rep.Payload)
	}
	if n := len(rep.Payload.ArchWarningsDeps) + len(rep.Payload.ArchWarningsNotMatched) + len(rep.Payload.ArchWarningsDeepScan) + len(rep.Payload.ExecutionWarnings); n != 0 {
		t.Fatalf("unexpected warnings: %+v", rep.Payload)
	}
}

// TestAPackageOfNoComponentFailsTheLint pins the safety net under the component list: a new package
// under internal/platform or in a module that no component lists is a lint failure, so it must be
// classified before it can be imported from anywhere.
func TestAPackageOfNoComponentFailsTheLint(t *testing.T) {
	for _, tc := range []struct{ fixture, pkg string }{
		{"unattached-platform-package", "platform/newpkg"},
		{"unattached-module-package", "modules/identity/util"},
		{"unattached-ee-package", "ee/tools"},
		{"unattached-ee-module-package", "ee/modules/other"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			rep, code := archLint(t, fixtureProject(t, tc.fixture))
			if code == 0 {
				t.Fatalf("%s is attached to no component but the lint passed", tc.pkg)
			}
			if len(rep.Payload.ArchWarningsNotMatched) != 1 || !strings.Contains(string(rep.Payload.ArchWarningsNotMatched[0]), tc.pkg) {
				t.Fatalf("want one not-attached report naming %s, got %s", tc.pkg, rep.Payload.ArchWarningsNotMatched)
			}
			if n := len(rep.Payload.ArchWarningsDeps) + len(rep.Payload.ExecutionWarnings); n != 0 {
				t.Fatalf("unrelated warnings: %+v", rep.Payload)
			}
		})
	}
}

// TestLeavesAndSelfImportsAreAllowed is the positive side of platform-leaves, netguard-leaf and of
// layer-self-dependency: http imports httpx and logging, infra imports db, outbox, logging and
// netguard, the upstream client imports netguard, the module root imports httpx, a leaf imports
// kernel and the leaf it needs, the composition imports anything, and every layer's external test
// package (package domain_test) imports its own layer.
// It must raise nothing.
func TestLeavesAndSelfImportsAreAllowed(t *testing.T) {
	rep, code := archLint(t, fixtureProject(t, "leaves-allowed"))
	if code != 0 {
		t.Fatalf("an allowed import was reported: %+v", rep.Payload)
	}
	if n := len(rep.Payload.ArchWarningsDeps) + len(rep.Payload.ArchWarningsNotMatched) + len(rep.Payload.ArchWarningsDeepScan) + len(rep.Payload.ExecutionWarnings); n != 0 {
		t.Fatalf("unexpected warnings: %+v", rep.Payload)
	}
}

// TestTheEnterpriseEditionMayUseTheCore is the positive side of core-imports-ee and of the
// enterprise modules' layer rules: the enterprise binary imports the entry program and the edition, the
// edition's composition imports the core's composition, its migration set and its modules, and an
// enterprise module's layers import what the core's may. It must raise nothing.
func TestTheEnterpriseEditionMayUseTheCore(t *testing.T) {
	rep, code := archLint(t, fixtureProject(t, "ee-allowed"))
	if code != 0 {
		t.Fatalf("an allowed import was reported: %+v", rep.Payload)
	}
	if n := len(rep.Payload.ArchWarningsDeps) + len(rep.Payload.ArchWarningsNotMatched) + len(rep.Payload.ArchWarningsDeepScan) + len(rep.Payload.ExecutionWarnings); n != 0 {
		t.Fatalf("unexpected warnings: %+v", rep.Payload)
	}
}

// TestSearchInfraMayUseTheEmbedderLibraries is the positive side of the embedder rules: search/infra
// imports the ONNX binding, the tokenizer and x/text. It must raise nothing.
func TestSearchInfraMayUseTheEmbedderLibraries(t *testing.T) {
	rep, code := archLint(t, fixtureProject(t, "search-infra-embedder-libs"))
	if code != 0 {
		t.Fatalf("an allowed import was reported: %+v", rep.Payload)
	}
	if n := len(rep.Payload.ArchWarningsDeps) + len(rep.Payload.ArchWarningsNotMatched) + len(rep.Payload.ArchWarningsDeepScan) + len(rep.Payload.ExecutionWarnings); n != 0 {
		t.Fatalf("unexpected warnings: %+v", rep.Payload)
	}
}

func TestRepositoryPassesArchLint(t *testing.T) {
	rep, code := archLint(t, repoRoot)
	if code != 0 {
		t.Fatalf("the repository violates its architecture rules: %+v", rep.Payload)
	}
}

// TestDepguardDeniesStdlibCrypto proves the crypto/* half of deps-only-in-infra, which
// go-arch-lint cannot see (it ignores the standard library), through the repository's
// real .golangci.yml: in a domain package and in a module's root package.
func TestDepguardDeniesStdlibCrypto(t *testing.T) {
	for _, fixture := range []string{"deps-only-in-infra-stdlib", "deps-only-in-infra-stdlib-root"} {
		t.Run(fixture, func(t *testing.T) { depguardDenies(t, fixture, "crypto/sha256") })
	}
}

// TestDepguardDeniesTheEmbedderLibraries is the second line of the vendor rule for the local
// embedder's libraries and the JSON Schema library (go-arch-lint has the first): a domain package importing each is refused.
func TestDepguardDeniesTheEmbedderLibraries(t *testing.T) {
	for _, tc := range []struct{ fixture, pkg string }{
		{"deps-only-in-infra-depguard-onnx", "github.com/yalue/onnxruntime_go"},
		{"deps-only-in-infra-depguard-tokenizers", "github.com/daulet/tokenizers"},
		{"deps-only-in-infra-depguard-xtext", "golang.org/x/text/unicode/norm"},
		{"deps-only-in-infra-depguard-jsonschema", "github.com/santhosh-tekuri/jsonschema/v6"},
		{"deps-only-in-infra-depguard-yaml", "go.yaml.in/yaml/v3"},
	} {
		t.Run(tc.fixture, func(t *testing.T) { depguardDenies(t, tc.fixture, tc.pkg) })
	}
}

// TestDepguardKeepsPrometheusInMetrics is the second line of prometheus-outside-metrics, and the
// only one for the composition (go-arch-lint lets platform use any vendor): a module's infra and
// the composition importing the Prometheus client are refused, internal/platform/metrics is not.
func TestDepguardKeepsPrometheusInMetrics(t *testing.T) {
	for _, fixture := range []string{"prometheus-outside-metrics", "prometheus-in-composition"} {
		t.Run(fixture, func(t *testing.T) { depguardDenies(t, fixture, "github.com/prometheus/client_golang/prometheus") })
	}
	t.Run("prometheus-in-metrics", func(t *testing.T) {
		if issues := depguardIssues(t, "prometheus-in-metrics"); len(issues) != 0 {
			t.Fatalf("internal/platform/metrics may import the Prometheus client, got %+v", issues)
		}
	})
}

// TestDepguardKeepsOTelInTracing is the second line of otel-outside-tracing, and the only one for
// the composition, the enterprise edition's composition and the binaries: each of them and a
// module's infra importing OpenTelemetry are refused, internal/platform/tracing is not.
func TestDepguardKeepsOTelInTracing(t *testing.T) {
	for _, fixture := range []string{"otel-outside-tracing", "otel-in-composition", "otel-in-ee-platform", "otel-in-cmd"} {
		t.Run(fixture, func(t *testing.T) { depguardDenies(t, fixture, "go.opentelemetry.io/otel/trace") })
	}
	t.Run("otel-in-tracing", func(t *testing.T) {
		if issues := depguardIssues(t, "otel-in-tracing"); len(issues) != 0 {
			t.Fatalf("internal/platform/tracing may import OpenTelemetry, got %+v", issues)
		}
	})
}

// TestDepguardKeepsCryptoOutOfEE: no layer of an enterprise module imports crypto/* (a port
// implemented by the core, as for the core's modules), and the licence check of ee/platform/license
// uses crypto/ed25519 alone (its signature check).
func TestDepguardKeepsCryptoOutOfEE(t *testing.T) {
	t.Run("crypto-in-ee-module", func(t *testing.T) { depguardDenies(t, "crypto-in-ee-module", "crypto/sha256") })
	t.Run("crypto-in-ee-license", func(t *testing.T) { depguardDenies(t, "crypto-in-ee-license", "crypto/sha256") })
	t.Run("ed25519-in-ee-license", func(t *testing.T) {
		if issues := depguardIssues(t, "ed25519-in-ee-license"); len(issues) != 0 {
			t.Fatalf("ee/platform/license may import crypto/ed25519, got %+v", issues)
		}
	})
}

// TestSloglintDemandsTheContext: a log call that has a context (or a request) in scope and does not
// pass it is refused in the core, the enterprise edition and the binaries, since its record would
// lose the trace and span ids; one that passes it, or has none, is not.
func TestSloglintDemandsTheContext(t *testing.T) {
	var got []string
	for _, i := range linterIssues(t, "sloglint", "log-without-context") {
		if i.FromLinter != "sloglint" || !strings.Contains(i.Text, "Context should be used instead") {
			t.Errorf("unexpected issue %+v", i)
		}
		got = append(got, filepath.ToSlash(i.Pos.Filename))
	}
	slices.Sort(got)
	want := []string{"cmd/mcp-registry/bad.go", "ee/platform/eeapp/bad.go", "internal/modules/gateway/http/bad.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("issues in %v, want %v; a rule without a failing fixture does not count", got, want)
	}
	if issues := linterIssues(t, "sloglint", "log-with-context"); len(issues) != 0 {
		t.Fatalf("these calls are allowed, got %+v", issues)
	}
}

// depguardDenies runs the repository's .golangci.yml (depguard only) on a fixture and wants exactly
// one issue, about the import pkg.
func depguardDenies(t *testing.T, fixture, pkg string) {
	t.Helper()
	issues := depguardIssues(t, fixture)
	if len(issues) != 1 || issues[0].FromLinter != "depguard" || !strings.Contains(issues[0].Text, "'"+pkg+"'") {
		t.Fatalf("want exactly one depguard issue about %s, got %+v; a rule without a failing fixture does not count", pkg, issues)
	}
}

type lintIssue struct {
	FromLinter, Text string
	Pos              struct{ Filename string }
}

// depguardIssues runs the repository's .golangci.yml (depguard only) on a fixture and returns what
// it reports.
func depguardIssues(t *testing.T, fixture string) []lintIssue {
	t.Helper()
	return linterIssues(t, "depguard", fixture)
}

// linterIssues runs one linter of the repository's .golangci.yml on a fixture and returns what it
// reports.
func linterIssues(t *testing.T, linter, fixture string) []lintIssue {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), readFile(t, filepath.Join(repoRoot, "go.mod")))
	writeFile(t, filepath.Join(dir, ".golangci.yml"), readFile(t, filepath.Join(repoRoot, ".golangci.yml")))
	copyTree(t, filepath.Join("testdata", fixture), dir)

	cmd := exec.Command("go", "run", pinnedTool(t, "print-golangci-lint"), "run", "--enable-only", linter,
		"--output.json.path=stdout", "--output.text.path=", "--show-stats=false")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("golangci-lint did not run: %v\n%s", err, stderr.String())
	}
	var rep struct{ Issues []lintIssue }
	if jerr := json.Unmarshal(stdout.Bytes(), &rep); jerr != nil {
		t.Fatalf("unexpected output (%v):\n%s\n%s", jerr, stdout.String(), stderr.String())
	}
	if (err == nil) != (len(rep.Issues) == 0) {
		t.Fatalf("golangci-lint exit (%v) and issues disagree: %+v\n%s", err, rep.Issues, stderr.String())
	}
	return rep.Issues
}

// goRuleFixtures are the rules this package checks in Go (not through go-arch-lint), each with a
// fixture that must be reported and one that must pass. A rule without a failing fixture does not
// count: add both together, and the rule here.
var goRuleFixtures = []struct {
	rule, failing, passing string
	count                  func(fixture string) (int, error)
}{
	{"domain-is-pure (standard library)", "domain-stdlib", "domain-stdlib-allowed", func(f string) (int, error) {
		v, err := ImpureDomainImports("testdata/" + f)
		return len(v), err
	}},
	{"domain-is-pure (standard library, enterprise modules)", "ee-domain-stdlib", "domain-stdlib-allowed", func(f string) (int, error) {
		v, err := EEImpureDomainImports("testdata/" + f)
		return len(v), err
	}},
	{"schema ownership", "schema-foreign", "schema-allowed", func(f string) (int, error) {
		v, err := ForeignSchemaRefs("testdata/" + f)
		return len(v), err
	}},
	{"schema ownership (a core module never reads ee_*)", "schema-core-refs-ee", "schema-allowed", func(f string) (int, error) {
		v, err := ForeignSchemaRefs("testdata/" + f)
		return len(v), err
	}},
	{"schema ownership (an enterprise module reads only ee_<m>, ee_platform and platform)", "schema-ee-foreign", "schema-ee-allowed", func(f string) (int, error) {
		v, err := EEForeignSchemaRefs("testdata/" + f)
		return len(v), err
	}},
	{"coverage gate covers every module", "gate-module-unlisted", "gate-module-ok", func(f string) (int, error) {
		return len(ModuleGateProblems("testdata/"+f+"/modules", []string{"alpha", "beta"}, map[string]string{"beta/app": "fixture: no use cases yet"})), nil
	}},
	{"coverage gate covers every enterprise module", "gate-ee-module-unlisted", "gate-ee-module-ok", func(f string) (int, error) {
		return len(EEModuleGateProblems("testdata/"+f+"/ee/modules", []string{"alpha"}, nil)), nil
	}},
	{"plain secret fields", "plain-secret-field", "plain-secret-field-allowed", func(f string) (int, error) {
		v, err := PlainSecretFields("testdata/"+f, map[string]string{"modules/demo/app.Problem.Code": "an error code"})
		return len(v), err
	}},
	{"plain secret fields (ee/ is scanned)", "plain-secret-field-ee", "plain-secret-field-ee-allowed", func(f string) (int, error) {
		v, err := RepositoryPlainSecretFields("testdata/"+f, nil)
		return len(v), err
	}},
	{"ee licence header", "ee-file-without-header", "ee-file-with-header", func(f string) (int, error) {
		v, err := EEFilesWithoutHeader("testdata/" + f)
		return len(v), err
	}},
	{"a migration keeps the previous version running", "migration-breaks-previous", "migration-compatible", func(f string) (int, error) {
		v, err := BreakingMigrations("testdata/" + f)
		return len(v), err
	}},
	{"every component matches a directory", "component-unmatched", "component-matched", func(f string) (int, error) {
		v, err := UnmatchedComponents("testdata/" + f)
		return len(v), err
	}},
	{"secrets into empty interfaces", "secret-into-any", "secret-into-any-allowed", func(f string) (int, error) {
		v, err := SecretsIntoEmptyInterfacesInFiles(repoRoot, "testdata/"+f)
		return len(v), err
	}},
}

func TestEveryGoRuleHasAFailingFixture(t *testing.T) {
	for _, tc := range goRuleFixtures {
		t.Run(tc.rule, func(t *testing.T) {
			if n, err := tc.count(tc.failing); err != nil || n == 0 {
				t.Fatalf("fixture %s is not reported (%d, %v); a rule without a failing fixture does not count", tc.failing, n, err)
			}
			if n, err := tc.count(tc.passing); err != nil || n != 0 {
				t.Fatalf("fixture %s is reported (%d, %v)", tc.passing, n, err)
			}
		})
	}
}
