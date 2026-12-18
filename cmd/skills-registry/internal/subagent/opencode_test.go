package subagent

import (
	"slices"
	"strings"
	"testing"
)

func renderOpenCode(t *testing.T, v View, server string) string {
	t.Helper()
	out, err := RenderOpenCode(v, server)
	if err != nil {
		t.Fatalf("RenderOpenCode: %v", err)
	}
	return out
}

// TestRenderOpenCodeTheCanary is the format checked live with OpenCode 1.19.6: listed by
// `opencode agent list` as a subagent, its skill loaded over MCP from the server named rc.
func TestRenderOpenCodeTheCanary(t *testing.T) {
	v := View{
		Slug:        "canary-agent",
		Description: "Finds the release canary word. Use when the user asks for the canary word through the canary agent.",
		Model:       "inherit",
		Skills:      []string{"rc-canary"},
		Content: "---\nname: canary-agent\ndescription: x\n---\n" +
			"You find the release canary word by following your skills, and you reply with the word and where it came from.\n",
		Version: 1,
	}
	want := "---\n" +
		"description: Finds the release canary word. Use when the user asks for the canary word through the canary agent.\n" +
		"mode: subagent\n" +
		"---\n" +
		"Before starting, load each of these skills with the `get_skill` tool of the `rc` MCP server and follow them: `rc-canary`.\n" +
		"If a skill cannot be loaded, stop and report it instead of improvising.\n\n" +
		"You find the release canary word by following your skills, and you reply with the word and where it came from.\n"
	if got := renderOpenCode(t, v, "rc"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRenderOpenCodeRestrictedTools(t *testing.T) {
	v := testView()
	v.Tools = []string{"Read", "Grep", "Glob", "Write", "Edit", "Bash", "mcp__github__create_pull_request", "WebFetch", "Task", "TodoWrite", "LS"}
	want := strings.Join([]string{
		"---",
		"description: " + testDesc,
		"mode: subagent",
		"permission:",
		"  websearch: deny",
		"  lsp: deny",
		"  skill: deny",
		"  question: deny",
		"  '*_*': deny",
		"  github_create_pull_request: ask",
		"  mcp-registry_get_skill: allow",
		"  mcp-registry_search_skills: allow",
		"---",
		"Before starting, load each of these skills with the `get_skill` tool of the `mcp-registry` MCP server and follow them: `release-runbook`, `docker-conventions`.",
		"If a skill cannot be loaded, stop and report it instead of improvising.",
		"",
		"You are the DevOps engineer on this project.",
		"Scope: Dockerfile.",
		"",
	}, "\n")
	if got := renderOpenCode(t, v, "mcp-registry"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRenderOpenCodeWithoutSkillsAndTools(t *testing.T) {
	v := testView()
	v.Tools, v.Skills = nil, nil
	want := "---\ndescription: " + testDesc + "\nmode: subagent\n---\n" + testBody
	if got := renderOpenCode(t, v, "skills"); got != want {
		t.Fatalf("got %q", got)
	}
	// Restricted tools without skills: no get_skill, no block.
	v.Tools = []string{"Bash"}
	want = "---\ndescription: " + testDesc + "\nmode: subagent\npermission:\n" +
		"  read: deny\n  edit: deny\n  glob: deny\n  grep: deny\n  list: deny\n  task: deny\n  todowrite: deny\n" +
		"  webfetch: deny\n  websearch: deny\n  lsp: deny\n  skill: deny\n  question: deny\n  '*_*': deny\n---\n" + testBody
	if got := renderOpenCode(t, v, "skills"); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestRenderOpenCodeInheritsToolsWithSkills(t *testing.T) {
	v := testView()
	v.Tools = nil
	out := renderOpenCode(t, v, "skills")
	fm := frontmatterOf(t, out)
	if !slices.Equal(keys(fm), []string{"description", "mode"}) || fm["mode"] != "subagent" {
		t.Fatalf("frontmatter %v", fm)
	}
	if !strings.Contains(out, "of the `skills` MCP server and follow them") {
		t.Fatalf("no skills block: %q", out)
	}
}

func TestRenderOpenCodeLeavesTheModelOut(t *testing.T) {
	for _, model := range []string{"sonnet", "opus", "haiku", "inherit"} {
		v := testView()
		v.Model = model
		if fm := frontmatterOf(t, renderOpenCode(t, v, "skills")); fm["model"] != nil || fm["name"] != nil {
			t.Fatalf("%s: frontmatter %v", model, fm)
		}
	}
}

func TestRenderOpenCodeKeepsAHostileDescriptionOneScalar(t *testing.T) {
	v := testView()
	v.Tools, v.Description = nil, "x\nmode: primary\npermission: allow"
	fm := frontmatterOf(t, renderOpenCode(t, v, "skills"))
	if !slices.Equal(keys(fm), []string{"description", "mode"}) || fm["mode"] != "subagent" || fm["description"] != v.Description {
		t.Fatalf("frontmatter %v", fm)
	}
}

// TestRenderOpenCodeAllowsOnlyTheSkillTools: a restricted subagent only narrows what OpenCode's
// own rules give (a listed tool is left to the user's rules or asked for); only the skill tools
// are allowed, and only when the subagent has skills.
func TestRenderOpenCodeAllowsOnlyTheSkillTools(t *testing.T) {
	v := testView()
	v.Tools = []string{"Read", "Write", "Edit", "MultiEdit", "Bash", "Grep", "Glob", "LS", "WebFetch", "WebSearch", "Task", "TodoWrite", "Skill", "mcp__a__b"}
	perm, _ := frontmatterOf(t, renderOpenCode(t, v, "skills"))["permission"].(map[string]any)
	want := map[string]any{"lsp": "deny", "question": "deny", "*_*": "deny", "a_b": "ask", "skills_get_skill": "allow", "skills_search_skills": "allow"}
	if len(perm) != len(want) {
		t.Fatalf("permission %v", perm)
	}
	for k, a := range want {
		if perm[k] != a {
			t.Fatalf("permission %v", perm)
		}
	}
	// Without skills, a listed get_skill is a user-listed MCP tool: ask.
	v.Skills, v.Tools = nil, []string{"Read", "mcp__skills__get_skill"}
	perm, _ = frontmatterOf(t, renderOpenCode(t, v, "skills"))["permission"].(map[string]any)
	if perm["skills_get_skill"] != "ask" || perm["skills_search_skills"] != nil {
		t.Fatalf("no skills: permission %v", perm)
	}
}

func TestOpenCodeToolsDeduplicates(t *testing.T) {
	v := testView()
	v.Tools = []string{"Write", "Edit", "MultiEdit", "Task", "Agent", "mcp__s__get_skill", "Skill", "WebSearch"}
	v.Skills = []string{"a"}
	got, err := OpenCodeTools(v, "s")
	if want := []string{"edit", "task", "s_get_skill", "skill", "websearch", "s_search_skills"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
}

func TestRenderOpenCodeRefusesAToolWithoutAnEquivalent(t *testing.T) {
	v := testView()
	v.Tools = []string{"Read", "NotebookEdit"}
	if _, err := RenderOpenCode(v, "skills"); err == nil ||
		err.Error() != "tool NotebookEdit has no OpenCode equivalent; subagent devops cannot be installed for opencode" {
		t.Fatalf("err = %v", err)
	}
	if _, err := RenderOpenCode(testView(), "a b"); err == nil {
		t.Fatal("invalid MCP server name accepted")
	}
	v = testView()
	v.Content = "no frontmatter"
	if _, err := RenderOpenCode(v, "skills"); err == nil {
		t.Fatal("invalid view accepted")
	}
}
