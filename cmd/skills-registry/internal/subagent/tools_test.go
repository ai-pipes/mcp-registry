package subagent

import (
	"slices"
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

func TestChangedFieldsOfUnparsableText(t *testing.T) {
	newText := render(t, testView(), "skills")
	if got := ChangedFields("no frontmatter at all", newText, false); !slices.Equal(got, []string{"description", "model", "skills", "prompt"}) {
		t.Fatalf("got %v", got)
	}
	if got := ChangedFields("---\n: [\n---\nbody", "---\n: [\n---\nbody", false); len(got) != 0 {
		t.Fatalf("same broken text: %v", got)
	}
}
