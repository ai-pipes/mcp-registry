package subagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func renderCursor(t *testing.T, v View) string {
	t.Helper()
	out, err := RenderCursor(v, "skills")
	if err != nil {
		t.Fatalf("RenderCursor: %v", err)
	}
	return out
}

func cursorView() View {
	v := testView()
	v.Tools = nil
	return v
}

// cursorKeys reads a frontmatter as Cursor 3.33 does: each line is a key and a value, split at the
// first colon, with no YAML in between.
func cursorKeys(t *testing.T, text string) (order []string, values map[string]string, body string) {
	t.Helper()
	front, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !ok {
		t.Fatalf("no frontmatter: %q", text)
	}
	values = map[string]string{}
	for _, line := range strings.Split(front, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			t.Fatalf("not a key: %q", line)
		}
		order, values[key] = append(order, key), strings.TrimSpace(value)
	}
	return order, values, body
}

func TestRenderCursorWritesOneLinePerKey(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("Reviews a change and says what is wrong with it. ", 40))
	for _, c := range []struct{ description, cursor, yaml string }{
		{"Reviews changes", "Reviews changes", "Reviews changes"},
		{long, long, long},
		{"Reviews\n  changes.\r\n\nUse it\toften.\n", "Reviews changes. Use it often.", "Reviews changes. Use it often."},
		{long + ": \n" + long, "'" + long + ": " + long + "'", long + ": " + long},
		{"x\nreadonly: false\nmodel: gpt", "'x readonly: false model: gpt'", "x readonly: false model: gpt"},
		{"x\n---\ny", "x --- y", "x --- y"},
		{"Привет\u2028мир \u0085 👋", `"Привет мир \U0001F44B"`, "Привет мир 👋"},
	} {
		v := cursorView()
		v.Description = c.description
		text := renderCursor(t, v)
		order, values, body := cursorKeys(t, text)
		if !slices.Equal(order, []string{"name", "description"}) || values["name"] != "devops" {
			t.Fatalf("%q: keys %v, name %q", c.description, order, values["name"])
		}
		var read struct{ Name, Description string }
		if err := yaml.Unmarshal([]byte(renderedFile.FindStringSubmatch(text)[1]), &read); err != nil {
			t.Fatalf("%q: not YAML: %v", c.description, err)
		}
		if read.Name != "devops" || read.Description != c.yaml {
			t.Errorf("%q: YAML reads %+v", c.description, read)
		}
		if got := values["description"]; got != c.cursor && got != `"`+c.yaml+`"` {
			t.Errorf("%q: Cursor reads %q", c.description, got)
		}
		if !strings.HasPrefix(body, "Before starting, load each of these skills") {
			t.Errorf("body %q", body)
		}
	}
}

// TestRenderCursorNeverQuotesTheName: Cursor would take the quotes for a part of it. Without a name
// it takes the one of the file, which is the same.
func TestRenderCursorNeverQuotesTheName(t *testing.T) {
	for _, slug := range []string{"null", "true", "123", "1e3"} {
		v := cursorView()
		v.Slug = slug
		if order, _, _ := cursorKeys(t, renderCursor(t, v)); !slices.Equal(order, []string{"description"}) {
			t.Errorf("%s: keys %v", slug, order)
		}
	}
}

func TestCursorRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*View)
		want   string
	}{
		"restricted tools": {
			func(v *View) { v.Tools = []string{"Bash", "Read"} },
			"devops may use only Bash, Read, and Cursor's documentation has no list of tools for a subagent: it could get more than its author allowed",
		},
		"nothing to say": {
			func(v *View) { v.Skills, v.Content = nil, "---\nname: devops\n---\n \n\t\n" },
			"devops has no instructions, and Cursor does not load an agent without them",
		},
	} {
		v := cursorView()
		c.change(&v)
		if err := CursorRefusal(v); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", name, err)
		}
		if out, err := RenderCursor(v, "skills"); err == nil || out != "" || err.Error() != c.want {
			t.Errorf("%s: rendered %q, %v", name, out, err)
		}
	}
}

func TestCursorRefusesTheNamesOfItsOwnAgents(t *testing.T) {
	for _, slug := range []string{
		"explore", "browser", "browser-use", "general-purpose", "generalpurpose", "shell", "bash", "debug", "cursor-guide",
		"bugbot", "security-review", "best-of-n-runner", "claude-code-tutor",
		// Cursor compares names without hyphens and such an ending.
		"explore-agent", "browser-subagent", "debug-mode", "worker-agent", "worker", "computer-use",
	} {
		v := cursorView()
		v.Slug = slug
		want := slug + " is a name that Cursor has for an agent of its own, and it would not tell the two apart"
		if err := CursorRefusal(v); err == nil || err.Error() != want {
			t.Errorf("%s: %v", slug, err)
		}
	}
	for _, slug := range []string{"devops", "explorer", "code-reviewer", "debugger", "agent", "shell-expert"} {
		v := cursorView()
		v.Slug = slug
		if err := CursorRefusal(v); err != nil {
			t.Errorf("%s: %v", slug, err)
		}
	}
}

func TestCursorTakes(t *testing.T) {
	v := cursorView()
	v.Content = "---\nname: devops\n---\n"
	if err := CursorRefusal(v); err != nil {
		t.Fatalf("skills only: %v", err)
	}
	// An error of every agent, not a refusal of Cursor.
	v.Content = "no frontmatter"
	if err := CursorRefusal(v); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	if _, err := RenderCursor(v, "skills"); err == nil || !strings.Contains(err.Error(), "SUBAGENT.md has no frontmatter") {
		t.Fatalf("invalid: %v", err)
	}
}

func ExampleRenderCursor() {
	text, _ := RenderCursor(View{
		Slug: "reviewer", Description: "Reviews small changes.\nUse it before a merge.", Model: "opus",
		Content: "---\nname: reviewer\n---\nRead the diff.\n",
	}, "mcp-registry")
	fmt.Print(text)
	// Output:
	// ---
	// name: reviewer
	// description: Reviews small changes. Use it before a merge.
	// ---
	// Read the diff.
}
