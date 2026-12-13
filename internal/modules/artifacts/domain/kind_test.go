package domain_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts/domain"
)

func mustSpec(t *testing.T, k domain.Kind) domain.KindSpec {
	t.Helper()
	spec, err := domain.SpecFor(k)
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestSkillParse(t *testing.T) {
	spec := mustSpec(t, domain.KindSkill)
	got, err := spec.Parse(map[string]any{"name": "a", "description": "d", "license": "MIT"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "a" || got.Description != "d" || got.Fields["license"] != "MIT" {
		t.Errorf("got %+v", got)
	}
	for _, bad := range []map[string]any{
		{"description": "d"},
		{"name": "a"},
		{"name": "a", "description": strings.Repeat("x", 1025)},
	} {
		_, err := spec.Parse(bad)
		wantCode(t, err, domain.CodeInvalidFrontmatter)
	}
}

func TestSubagentParse(t *testing.T) {
	spec := mustSpec(t, domain.KindSubagent)
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"name": "a", "description": "d"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	skills21 := make([]any, 21)
	for i := range skills21 {
		skills21[i] = "s" + strings.Repeat("a", i)
	}

	t.Run("defaults", func(t *testing.T) {
		got, err := spec.Parse(base(nil))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"tools": []string(nil), "model": "inherit", "skills": []string{}}
		if !reflect.DeepEqual(got.Fields, want) {
			t.Errorf("got %#v want %#v", got.Fields, want)
		}
	})
	t.Run("full", func(t *testing.T) {
		got, err := spec.Parse(base(map[string]any{
			"tools": []any{"Read", "mcp__srv__do"}, "model": "opus", "skills": []any{"a-b", "c"},
		}))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"tools": []string{"Read", "mcp__srv__do"}, "model": "opus", "skills": []string{"a-b", "c"}}
		if got.Name != "a" || got.Description != "d" || !reflect.DeepEqual(got.Fields, want) {
			t.Errorf("got %#v", got)
		}
	})

	bad := []struct {
		name string
		data map[string]any
		msg  string
	}{
		{"unknown key", base(map[string]any{"color": "red"}), `unknown frontmatter key "color"`},
		{"unknown key first sorted", base(map[string]any{"zeta": 1, "alpha": 2}), `unknown frontmatter key "alpha"`},
		{"unknown before name", map[string]any{"color": "red"}, `unknown frontmatter key "color"`},
		{"missing name", map[string]any{"description": "d"}, `"name"`},
		{"tools empty", base(map[string]any{"tools": []any{}}), `frontmatter "tools" must not be empty`},
		{"tools lowercase", base(map[string]any{"tools": []any{"read"}}), `frontmatter "tools" has an invalid tool name "read"`},
		{"tools duplicates", base(map[string]any{"tools": []any{"Read", "Read"}}), `frontmatter "tools" has duplicates`},
		{"tools not list", base(map[string]any{"tools": "Read"}), `frontmatter "tools" must be a list of strings`},
		{"tools non-string", base(map[string]any{"tools": []any{"Read", 1}}), `frontmatter "tools" must be a list of strings`},
		{"model bad", base(map[string]any{"model": "gpt"}), `frontmatter "model" must be one of inherit, sonnet, opus, haiku`},
		{"model not string", base(map[string]any{"model": 1}), `frontmatter "model" must be one of inherit, sonnet, opus, haiku`},
		{"skills too many", base(map[string]any{"skills": skills21}), `frontmatter "skills" has more than 20 entries`},
		{"skills bad slug", base(map[string]any{"skills": []any{"Bad"}}), `frontmatter "skills" has an invalid slug "Bad"`},
		{"skills duplicates", base(map[string]any{"skills": []any{"a", "a"}}), `frontmatter "skills" has duplicates`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := spec.Parse(tc.data)
			wantCode(t, err, domain.CodeInvalidFrontmatter)
			if de, ok := kernel.AsDomainError(err); ok && !strings.Contains(de.Message, tc.msg) {
				t.Errorf("message %q lacks %q", de.Message, tc.msg)
			}
		})
	}
}

func TestSpecFor(t *testing.T) {
	skill := mustSpec(t, domain.KindSkill)
	if skill.Kind != domain.KindSkill || skill.EntryFile != "SKILL.md" || !skill.ExtraFiles || skill.MaxEntryBytes != 0 || !skill.OverMCP {
		t.Errorf("skill spec %+v", skill)
	}
	sub := mustSpec(t, domain.KindSubagent)
	if sub.Kind != domain.KindSubagent || sub.EntryFile != "SUBAGENT.md" || sub.ExtraFiles || sub.MaxEntryBytes != 65536 || sub.OverMCP {
		t.Errorf("subagent spec %+v", sub)
	}
	_, err := domain.SpecFor("rule")
	wantCode(t, err, domain.CodeUnknownKind)
	if got := domain.Kinds(); !reflect.DeepEqual(got, []domain.Kind{domain.KindSkill, domain.KindSubagent}) {
		t.Errorf("kinds %v", got)
	}
}
