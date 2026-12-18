package schematest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

// cliFixtures is where the client CLI's fake-registry answers live (cmd/skills-registry/internal/
// clitest/testdata). The CLI tree may not import this package (cli-no-server), so its fixtures are
// checked against the contracts here.
var cliFixtures = filepath.Join("..", "..", "..", "..", "cmd", "skills-registry", "internal", "clitest", "testdata")

// TestCLIFixturesMatchTheContracts: every <Schema>[.list][.<case>].json of the CLI's fixtures
// satisfies compat/schemas/<Schema>.json (each item of it, for a .list file), so the CLI's unit
// tests answer with what the server really sends.
func TestCLIFixturesMatchTheContracts(t *testing.T) {
	n, problems := checkFixtureDir(cliFixtures)
	for _, p := range problems {
		t.Error(p)
	}
	t.Logf("%d fixtures checked", n)
}

// checkFixtureDir checks every .json file of dir and returns how many it checked and the
// problems; a directory without fixtures is a problem (the check would pass vacuously).
func checkFixtureDir(dir string) (int, []string) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return 0, []string{err.Error()}
	}
	if len(files) == 0 {
		return 0, []string{"no fixture in " + dir + ": the check would pass vacuously"}
	}
	var problems []string
	for _, f := range files {
		doc, err := os.ReadFile(f) //nolint:gosec // G304: a fixture listed by the glob of a fixed directory
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		parts := strings.Split(strings.TrimSuffix(filepath.Base(f), ".json"), ".")
		check := schematest.Check
		if len(parts) > 1 && parts[1] == "list" {
			check = schematest.CheckList
		}
		if err := check(parts[0], string(doc)); err != nil {
			problems = append(problems, filepath.Base(f)+": "+err.Error())
		}
	}
	return len(files), problems
}

// The failing fixtures of that check: an empty directory, a document that breaks its schema, a
// list file that is not a list, an unknown schema.
func TestCheckFixtureDirFindsProblems(t *testing.T) {
	if _, p := checkFixtureDir(t.TempDir()); len(p) != 1 || !strings.Contains(p[0], "vacuously") {
		t.Fatalf("empty directory: %v", p)
	}
	dir := t.TempDir()
	for name, doc := range map[string]string{
		"ErrorBody.json":              `{"error":{"code":"x"}}`,
		"ErrorBody.list.json":         `{"error":{"code":"x","message":"m"}}`,
		"ErrorBody.ok.json":           `{"error":{"code":"x","message":"m"}}`,
		"NoSuchSchema.json":           `{}`,
		"FolderView.list.broken.json": `[{"slug":"x"}]`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	n, p := checkFixtureDir(dir)
	if n != 5 || len(p) != 4 {
		t.Fatalf("checked %d, problems %v; want 5 checked and 4 problems", n, p)
	}
	for i, want := range []string{"ErrorBody.json: ErrorBody: $.error: missing message", "ErrorBody.list.json: ErrorBody: not a JSON array", "FolderView.list.broken.json: FolderView: $[0]: missing", "NoSuchSchema.json: schema NoSuchSchema"} {
		if !strings.HasPrefix(p[i], want) {
			t.Errorf("problem %d = %q, want prefix %q", i, p[i], want)
		}
	}
}
