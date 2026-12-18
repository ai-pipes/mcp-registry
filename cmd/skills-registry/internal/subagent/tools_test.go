package subagent

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestToolsText(t *testing.T) {
	if got := ToolsText(nil); got != "all tools" {
		t.Fatalf("nil: %q", got)
	}
	if got := ToolsText([]string{"Bash", "Read"}); got != "Bash, Read" {
		t.Fatalf("list: %q", got)
	}
}

func TestToolsChange(t *testing.T) {
	for _, c := range []struct {
		from, to []string
		want     string
		changed  bool
	}{
		{nil, nil, "", false},
		{[]string{"Read", "Bash"}, []string{"Bash", "Read"}, "", false},
		{[]string{"Bash", "Write"}, []string{"Bash", "Read"}, "+Read -Write", true},
		{[]string{"Read"}, []string{"Bash", "Read"}, "+Bash", true},
		{[]string{"Bash", "Read"}, []string{"Read"}, "-Bash", true},
		{nil, []string{"Read"}, "all tools → Read", true},
		{[]string{"Read"}, nil, "Read → all tools", true},
	} {
		got, changed := ToolsChange(c.from, c.to)
		if got != c.want || changed != c.changed {
			t.Errorf("%v → %v: %q, %v", c.from, c.to, got, changed)
		}
	}
}

func TestChangedFields(t *testing.T) {
	base := testView()
	old := render(t, base, "skills")
	for name, c := range map[string]struct {
		change     func(*View)
		toolsMoved bool
		want       []string
	}{
		"nothing":     {func(*View) {}, false, nil},
		"tools only":  {func(v *View) { v.Tools = []string{"Read"} }, true, []string{"tools"}},
		"skills":      {func(v *View) { v.Skills = []string{"a", "b"} }, false, []string{"skills"}},
		"description": {func(v *View) { v.Description = "changed" }, false, []string{"description"}},
		"model and prompt": {func(v *View) {
			v.Model = "opus"
			v.Content = "---\nname: devops\ndescription: About devops\n---\nNew prompt.\n"
		}, false, []string{"model", "prompt"}},
		"model to inherit": {func(v *View) { v.Model = "inherit" }, false, []string{"model"}},
		"every field": {func(v *View) {
			v.Description, v.Model, v.Tools, v.Skills = "d", "haiku", nil, nil
			v.Content = "---\nname: devops\ndescription: x\n---\nother\n"
		}, true, []string{"description", "model", "tools", "skills", "prompt"}},
	} {
		v := testView()
		c.change(&v)
		got := ChangedFields(old, render(t, v, "skills"), c.toolsMoved)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// TestChangedFieldsReadsScalarsAsWritten: the TypeScript CLI's yaml wrote some values plain that
// yaml.v3 decodes as numbers and the renderer quotes; the same value written either way is no change.
func TestChangedFieldsReadsScalarsAsWritten(t *testing.T) {
	descLine := regexp.MustCompile(`(?m)^description: .*\n`)
	for _, d := range []string{"0b101", "1_000", "0o17", "+12", "1e3", "yes"} {
		v := testView()
		v.Description = d
		newText := render(t, v, "skills")
		oldText := descLine.ReplaceAllLiteralString(newText, "description: "+d+"\n")
		if got := ChangedFields(oldText, newText, false); len(got) != 0 {
			t.Errorf("%q: %v between %q and %q", d, got, descLine.FindString(oldText), descLine.FindString(newText))
		}
	}
	v := testView()
	old := render(t, v, "skills")
	v.Model = "inherit"
	if got := ChangedFields(strings.Replace(old, "model: sonnet\n", "model: null\n", 1), render(t, v, "skills"), false); len(got) != 0 {
		t.Errorf("model null vs inherit: %v", got)
	}
	empty := descLine.ReplaceAllLiteralString(old, "description: \"\"\n")
	null := descLine.ReplaceAllLiteralString(old, "description:\n")
	if got := ChangedFields(empty, null, false); !slices.Equal(got, []string{"description"}) {
		t.Errorf("empty vs null description: %v", got)
	}
}

func TestChangedFieldsOfUnparsableText(t *testing.T) {
	newText := render(t, testView(), "skills")
	if got := ChangedFields("no frontmatter at all", newText, false); !slices.Equal(got, []string{"description", "model", "skills", "prompt"}) {
		t.Fatalf("got %v", got)
	}
	if got := ChangedFields("---\n: [\n---\nbody", "---\n: [\n---\nbody", false); len(got) != 0 {
		t.Fatalf("same broken text: %v", got)
	}
}
