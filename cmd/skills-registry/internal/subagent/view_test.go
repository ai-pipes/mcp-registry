package subagent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

// artifact is the subagent fixture with fields replaced, decoded as the registry client decodes it.
func artifact(t *testing.T, fields map[string]any) *registry.Artifact {
	t.Helper()
	raw := clitest.Fixture(t, "ArtifactView.subagent")
	cur := raw["current"].(map[string]any)
	f := cur["fields"].(map[string]any)
	for k, v := range fields {
		f[k] = v
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var a registry.Artifact
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	return &a
}

func TestViewFromTheFixture(t *testing.T) {
	v, err := ViewFrom(artifact(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := View{
		Slug:        "devops",
		Description: "Runs deployments",
		Model:       "sonnet",
		Content:     "---\nname: devops\ndescription: Runs deployments\ntools: Read, Bash\nmodel: sonnet\nskills: [pdf]\n---\nYou deploy.\n",
		Tools:       []string{"Read", "Bash"},
		Skills:      []string{"pdf"},
		Version:     1,
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("view %+v", v)
	}
}

func TestViewFromNullToolsAndNoSkills(t *testing.T) {
	v, err := ViewFrom(artifact(t, map[string]any{"tools": nil, "skills": []any{}, "model": "inherit"}))
	if err != nil {
		t.Fatal(err)
	}
	if v.Tools != nil || len(v.Skills) != 0 || v.Model != "inherit" {
		t.Fatalf("view %+v", v)
	}
	out, err := Render(v, "skills")
	if err != nil || out != "---\nname: devops\ndescription: Runs deployments\n---\nYou deploy.\n" {
		t.Fatalf("Render = %q, %v", out, err)
	}
}

func TestViewFromWithoutAPublishedVersion(t *testing.T) {
	a := artifact(t, nil)
	a.Current = nil
	if _, err := ViewFrom(a); err == nil || err.Error() != "subagent devops has no published version" {
		t.Fatalf("err = %v", err)
	}
	a = artifact(t, nil)
	a.Current.Number = nil
	if _, err := ViewFrom(a); err == nil || err.Error() != "subagent devops has no published version" {
		t.Fatalf("unnumbered: err = %v", err)
	}
}

func TestViewFromRejectsBadFields(t *testing.T) {
	for name, fields := range map[string]map[string]any{
		"empty tools":       {"tools": []any{}},
		"lower-case tool":   {"tools": []any{"bash"}},
		"tool not a string": {"tools": []any{1}},
		"tools not a list":  {"tools": "Read"},
		"model":             {"model": "gpt"},
		"model not string":  {"model": 1},
		"no model":          {"model": nil},
		"skill slug":        {"skills": []any{"Bad"}},
		"skill not string":  {"skills": []any{true}},
		"no skills":         {"skills": nil},
	} {
		if _, err := ViewFrom(artifact(t, fields)); err == nil || !strings.HasPrefix(err.Error(), "invalid subagent from the registry: ") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	a := artifact(t, nil)
	delete(a.Current.Fields, "tools")
	if _, err := ViewFrom(a); err == nil || err.Error() != "invalid subagent from the registry: no tools" {
		t.Errorf("no tools key: err = %v", err)
	}
	a = artifact(t, nil)
	a.Entry = nil
	if _, err := ViewFrom(a); err == nil || !strings.HasPrefix(err.Error(), "invalid subagent from the registry: ") {
		t.Errorf("no entry: err = %v", err)
	}
	a = artifact(t, nil)
	a.Slug = "../x"
	if _, err := ViewFrom(a); err == nil || err.Error() != `invalid subagent from the registry: slug "../x"` {
		t.Errorf("slug: err = %v", err)
	}
}
