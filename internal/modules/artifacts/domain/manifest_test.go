package domain_test

import (
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func TestNewManifest(t *testing.T) {
	entries := []domain.ManifestEntry{
		{Path: "SKILL.md", SHA256: "aa", Size: 10},
		{Path: "docs/a.md", SHA256: "bb", Size: 5, Binary: true},
	}
	m, err := domain.NewManifest(entries, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if m.TotalSize() != 15 {
		t.Errorf("total size %d", m.TotalSize())
	}
	if got, ok := m.Get("docs/a.md"); !ok || got.SHA256 != "bb" || !got.Binary {
		t.Errorf("Get: %+v %v", got, ok)
	}
	if _, ok := m.Get("DOCS/a.md"); ok {
		t.Error("Get is exact-case")
	}
	if len(m.Entries()) != 2 {
		t.Errorf("entries %v", m.Entries())
	}
	// the manifest is immutable: neither the input nor the returned slice aliases its state
	entries[0].Path = "changed"
	m.Entries()[0].Path = "changed"
	if _, ok := m.Get("SKILL.md"); !ok || m.Entries()[0].Path != "SKILL.md" {
		t.Error("manifest aliases a caller slice")
	}
}

func TestNewManifestRefusals(t *testing.T) {
	_, err := domain.NewManifest([]domain.ManifestEntry{{Path: "SKILL.md"}, {Path: "A.md"}, {Path: "a.md"}}, "SKILL.md")
	wantCode(t, err, domain.CodeDuplicatePath)
	_, err = domain.NewManifest([]domain.ManifestEntry{{Path: "skill.md"}}, "SKILL.md")
	wantCode(t, err, domain.CodeMissingEntryFile)
	_, err = domain.NewManifest(nil, "SUBAGENT.md")
	wantCode(t, err, domain.CodeMissingEntryFile)
}

func TestSplitFrontmatter(t *testing.T) {
	cases := []struct{ name, in, yaml, body string }{
		{"plain", "---\nname: x\n---\nbody", "name: x", "body"},
		{"bom and crlf", "\ufeff---\r\nname: x\r\n---\r\n", "name: x", ""},
		{"empty", "---\n---", "", ""},
		{"empty with body", "---\n---\nbody\n", "", "body\n"},
		{"blank line yaml", "---\n\n---\nb", "", "b"},
		{"no body newline", "---\na: 1\n---", "a: 1", ""},
		{"first closing wins", "---\na: 1\n---\nb\n---\nc", "a: 1", "b\n---\nc"},
		{"multi-line", "---\na: 1\nb: 2\n---\n\ntext", "a: 1\nb: 2", "\ntext"},
	}
	for _, c := range cases {
		y, b, err := domain.SplitFrontmatter(c.in, "SKILL.md")
		if err != nil || y != c.yaml || b != c.body {
			t.Errorf("%s: %q %q %v", c.name, y, b, err)
		}
	}
}

func TestSplitFrontmatterRefusals(t *testing.T) {
	for _, in := range []string{"no fm", "", "---", "---\nname: x", "---\nname: x\n---y", " ---\na\n---", "---x\na\n---"} {
		_, _, err := domain.SplitFrontmatter(in, "SKILL.md")
		wantCode(t, err, domain.CodeInvalidFrontmatter)
	}
	_, _, err := domain.SplitFrontmatter("no fm", "SKILL.md")
	if err == nil || !strings.Contains(err.Error(), "SKILL.md must start with a frontmatter block delimited by ---") {
		t.Errorf("message: %v", err)
	}
}

func TestParseNameAndDescription(t *testing.T) {
	n, d, err := domain.ParseNameAndDescription(map[string]any{"name": "x", "description": strings.Repeat("d", 1024)})
	if err != nil || n != "x" || len(d) != 1024 {
		t.Fatalf("%q %d %v", n, len(d), err)
	}
	for _, data := range []map[string]any{
		{"description": "d"},
		{"name": "  ", "description": "d"},
		{"name": 5, "description": "d"},
		{"name": "x"},
		{"name": "x", "description": " "},
		{"name": "x", "description": 5},
		{"name": "x", "description": strings.Repeat("d", 1025)},
		nil,
	} {
		_, _, err := domain.ParseNameAndDescription(data)
		wantCode(t, err, domain.CodeInvalidFrontmatter)
	}
}
