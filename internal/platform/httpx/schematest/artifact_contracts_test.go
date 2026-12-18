package schematest_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/platform/httpx/schematest"
)

// The artifacts request contracts accept what the artifacts domain accepts and refuse what it
// refuses (domain/folder.go, domain/source.go, guardWrite's base == CurrentNumber()).
func TestArtifactRequestContractsMatchTheDomain(t *testing.T) {
	commit := strings.Repeat("a", 40)
	src := func(repo, ref, c string) string {
		s := `{"slug":"deploy","sourceHost":"github.com","sourceRepo":"` + repo + `","sourcePath":"","sourceCommit":"` + c + `"`
		if ref != "" {
			s += `,"sourceRef":"` + ref + `"`
		}
		return s + `}`
	}
	folder := func(name, description string) string {
		return `{"name":"` + name + `","description":"` + description + `"}`
	}
	accept := []struct{ schema, doc string }{
		// a pending first version (nothing published) is resubmitted on base 0
		{"PublishVersionFields", `{"keep":"[]","baseVersion":0}`},
		{"PublishVersionFields", `{"keep":"[]","baseVersion":2147483647,"sourceCommit":"` + commit + `"}`},
		{"RestoreVersionRequest", `{"version":2147483647,"baseVersion":2147483647}`},
		{"DiffQuery", `{"from":2147483647,"to":2147483647}`},
		{"UpdateFolderRequest", folder(strings.Repeat("n", 100), strings.Repeat("d", 1000))},
		{"CreateFolderRequest", `{"slug":"team","name":"n","description":"d"}`},
		{"CreateArtifactFields", src("owner/repo.x_y-z", "v1.0", commit)},
	}
	for _, c := range accept {
		if err := schematest.Check(c.schema, c.doc); err != nil {
			t.Errorf("%s refuses %s: %v", c.schema, c.doc, err)
		}
	}
	refuse := []struct{ schema, doc, want string }{
		{"PublishVersionFields", `{"keep":"[]","baseVersion":-1}`, "$.baseVersion: below the minimum 0"},
		{"PublishVersionFields", `{"keep":"[]","baseVersion":2147483648}`, "$.baseVersion: above the maximum"},
		{"PublishVersionFields", `{"keep":"[]","baseVersion":1,"sourceCommit":"abc"}`, "$.sourceCommit: does not match"},
		{"RestoreVersionRequest", `{"version":1,"baseVersion":0}`, "$.baseVersion: below the minimum 1"},
		{"RestoreVersionRequest", `{"version":2147483648,"baseVersion":1}`, "$.version: above the maximum"},
		{"DiffQuery", `{"from":2147483648,"to":1}`, "$.from: above the maximum"},
		{"DiffQuery", `{"from":0,"to":2147483648}`, "$.to: matches none of anyOf"},
		{"UpdateFolderRequest", folder("", "d"), "$.name: shorter than 1"},
		{"UpdateFolderRequest", folder(strings.Repeat("n", 101), "d"), "$.name: longer than 100"},
		{"UpdateFolderRequest", folder("n", ""), "$.description: shorter than 1"},
		{"UpdateFolderRequest", folder("n", strings.Repeat("d", 1001)), "$.description: longer than 1000"},
		{"CreateFolderRequest", `{"slug":"team","name":"","description":"d"}`, "$.name: shorter than 1"},
		{"CreateFolderRequest", `{"slug":"team","name":"n","description":"` + strings.Repeat("d", 1001) + `"}`, "$.description: longer than 1000"},
		{"CreateArtifactFields", src("no-slash", "", commit), "$.sourceRepo: does not match"},
		{"CreateArtifactFields", src("o/"+strings.Repeat("r", 199), "", commit), "$.sourceRepo: longer than 200"},
		{"CreateArtifactFields", src("o/r", strings.Repeat("x", 256), commit), "$.sourceRef: longer than 255"},
		{"CreateArtifactFields", src("o/r", "", strings.Repeat("A", 40)), "$.sourceCommit: does not match"},
	}
	for _, c := range refuse {
		if err := schematest.Check(c.schema, c.doc); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: got %v, want an error containing %q", c.schema, c.doc, err, c.want)
		}
	}
}
