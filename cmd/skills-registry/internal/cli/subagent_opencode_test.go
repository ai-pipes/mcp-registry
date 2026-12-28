package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
)

var openCode = []string{"-a", "opencode"}

func withOC(args ...string) []string { return append(args, openCode...) }

// ocDir is the project's .opencode/agents.
func (h *subagentHarness) ocDir() string { return filepath.Join(h.env.Cwd, ".opencode", "agents") }

func (h *subagentHarness) ocFile(slug string) string { return filepath.Join(h.ocDir(), slug+".md") }

func (h *subagentHarness) ocManifest(dir string) map[string]subagent.Entry {
	h.t.Helper()
	m, err := subagent.ReadManifest(dir)
	if err != nil {
		h.t.Fatal(err)
	}
	return m.Subagents
}

func TestSubagentInstallForOpenCode(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) {
		d.tools, d.model, d.skills = []string{"Bash", "Read", "mcp__github__create_pull_request"}, "sonnet", []string{"a"}
	})})
	h.mustRun(withOC("install", "devops")...)
	if want := []string{"installed devops v1 (model sonnet; tools Bash, Read, mcp__github__create_pull_request; skills a) → " + h.ocFile("devops")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"note: devops: model sonnet is not set for OpenCode, which uses its configured model"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	text := readFile(t, h.ocFile("devops"))
	want := "---\ndescription: About devops\nmode: subagent\npermission:\n" +
		"  edit: deny\n  glob: deny\n  grep: deny\n  list: deny\n  task: deny\n  todowrite: deny\n  webfetch: deny\n" +
		"  websearch: deny\n  lsp: deny\n  skill: deny\n  question: deny\n  '*_*': deny\n" +
		"  github_create_pull_request: ask\n  mcp-registry_get_skill: allow\n  mcp-registry_search_skills: allow\n---\n" +
		"Before starting, load each of these skills with the `get_skill` tool of the `mcp-registry` MCP server and follow them: `a`.\n" +
		"If a skill cannot be loaded, stop and report it instead of improvising.\n\nYou are devops.\n"
	if text != want {
		t.Fatalf("text\n%s\nwant\n%s", text, want)
	}
	e := h.ocManifest(h.ocDir())["devops"]
	if e.Server != subagentServer || e.Version != 1 || e.MCPServer != "mcp-registry" || e.SHA256 != kit.SHA256Hex([]byte(text)) ||
		!slices.Equal(e.Tools, []string{"Bash", "Read", "mcp__github__create_pull_request"}) {
		t.Fatalf("entry %+v", e)
	}
	if present(h.dir) {
		t.Fatal("Claude Code's agents directory written")
	}
	// Inherit: no note, no permission.
	h.fake.agents["open"] = agent("open")
	h.mustRun(withOC("install", "open", "--mcp-server", "rc")...)
	if len(h.err()) != 0 || strings.Contains(readFile(t, h.ocFile("open")), "permission") {
		t.Fatalf("stderr %q, text %q", h.err(), readFile(t, h.ocFile("open")))
	}
}

func TestSubagentInstallForOpenCodeGlobal(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withOC("install", "devops", "-g")...)
	dir := filepath.Join(h.env.Home, ".config", "opencode", "agents")
	if !present(filepath.Join(dir, "devops.md")) || present(h.ocFile("devops")) {
		t.Fatal("not under ~/.config/opencode/agents")
	}
	if _, ok := h.ocManifest(dir)["devops"]; !ok {
		t.Fatal("not recorded")
	}
	h.mustRun(withOC("list", "--installed", "-g")...)
	if want := []string{"devops\tv1\tv1\tok"}; !slices.Equal(h.out(), want) {
		t.Fatalf("list %q", h.out())
	}
	h.mustRun(withOC("uninstall", "devops", "-g")...)
	if present(filepath.Join(dir, "devops.md")) || len(h.ocManifest(dir)) != 0 {
		t.Fatal("not uninstalled")
	}
}

func TestSubagentOpenCodeRefusesAToolWithoutAnEquivalent(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"nb": agent("nb", func(d *agentDef) { d.tools = []string{"Read", "NotebookEdit"} })})
	if code := h.run(withOC("install", "nb")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: nb: tool NotebookEdit has no OpenCode equivalent; subagent nb cannot be installed for opencode"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if present(h.ocFile("nb")) || present(filepath.Join(h.ocDir(), subagent.ManifestName)) {
		t.Fatal("something written")
	}
	// Claude Code takes it as it is.
	h.mustRun(withA("install", "nb")...)
}

func TestSubagentOpenCodeProtectsAModifiedFile(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops"), "other": agent("other")})
	h.mustRun(withOC("install", "devops")...)
	write(t, h.ocFile("devops"), "edited")
	write(t, h.ocFile("other"), "mine")
	h.fake.agents["devops"].version = 2

	if code := h.run(withOC("install", "devops", "other")...); code != 1 {
		t.Fatalf("install: exit %d", code)
	}
	if want := []string{
		"conflict: " + h.ocFile("devops") + " was not installed by skills-registry or was modified; use --force",
		"conflict: " + h.ocFile("other") + " was not installed by skills-registry or was modified; use --force",
	}; !slices.Equal(h.err(), want) {
		t.Fatalf("install stderr %q", h.err())
	}
	if code := h.run(withOC("update")...); code != 1 ||
		!slices.Equal(h.err(), []string{"conflict: " + h.ocFile("devops") + " was not installed by skills-registry or was modified; reinstall with install --force"}) {
		t.Fatalf("update: exit %d, %q", code, h.err())
	}
	h.mustRun(withOC("list", "--installed")...)
	if want := []string{"devops\tv1\tv2 ↑\tmodified"}; !slices.Equal(h.out(), want) {
		t.Fatalf("list %q", h.out())
	}
	if code := h.run(withOC("uninstall", "devops", "other")...); code != 1 {
		t.Fatalf("uninstall: exit %d", code)
	}
	if readFile(t, h.ocFile("devops")) != "edited" || readFile(t, h.ocFile("other")) != "mine" {
		t.Fatal("a modified or foreign file was touched")
	}
	h.mustRun(withOC("install", "devops", "--force")...)
	if !strings.HasPrefix(readFile(t, h.ocFile("devops")), "---\ndescription: About devops\nmode: subagent\n") {
		t.Fatalf("not rewritten: %q", readFile(t, h.ocFile("devops")))
	}
}

func TestSubagentOpenCodeUpdateAndUninstall(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a"} })})
	h.mustRun(withOC("install", "devops", "--mcp-server", "rc")...)
	h.mustRun(withA("install", "devops")...)
	h.fake.agents["devops"].version = 2
	h.fake.agents["devops"].description = "Newer"

	h.mustRun(withOC("update")...)
	if want := []string{"updated devops v1 → v2 (description)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("update %q", h.out())
	}
	text := readFile(t, h.ocFile("devops"))
	if !strings.HasPrefix(text, "---\ndescription: Newer\nmode: subagent\n---\n") || !strings.Contains(text, "of the `rc` MCP server") {
		t.Fatalf("text %q", text)
	}
	if e := h.ocManifest(h.ocDir())["devops"]; e.Version != 2 || e.MCPServer != "rc" {
		t.Fatalf("entry %+v", e)
	}
	// Claude Code's install is a separate record, still at v1.
	if e := h.manifest()["devops"]; e.Version != 1 {
		t.Fatalf("claude entry %+v", e)
	}
	h.mustRun(withOC("uninstall", "devops")...)
	if want := []string{"removed " + h.ocFile("devops")}; !slices.Equal(h.out(), want) || present(h.ocFile("devops")) {
		t.Fatalf("uninstall %q", h.out())
	}
	if !present(h.file("devops")) {
		t.Fatal("Claude Code's file removed")
	}
	h.mustRun(withOC("update")...)
	if want := []string{"no subagents installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("nothing: %q", h.out())
	}
}

func TestSubagentEveryTarget(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun("install", "devops", "-a", "*")
	if want := []string{
		"installed devops v1 (model inherit; tools all tools; skills none) → " + h.file("devops"),
		"installed devops v1 (model inherit; tools all tools; skills none) → " + h.ocFile("devops"),
		"installed devops v1 (model inherit; tools all tools; skills none) → " + h.codexFile("devops"),
		"installed devops v1 (model inherit; tools all tools; skills none) → " + h.cursorFile("devops"),
	}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	h.fake.agents["devops"].version = 2
	h.mustRun("update", "-a", "*")
	if len(h.out()) != 4 {
		t.Fatalf("update %q", h.out())
	}
	h.mustRun("uninstall", "devops", "-a", "*")
	if present(h.file("devops")) || present(h.ocFile("devops")) || present(h.codexFile("devops")) || present(h.cursorFile("devops")) {
		t.Fatal("not removed")
	}
}

func TestSubagentOpenCodeUninstallFolder(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a", inEng), "b": agent("b")})
	h.mustRun(withOC("install", "a", "b")...)
	h.mustRun(withOC("uninstall", "--folder", "eng")...)
	if got := sortedKeys(h.ocManifest(h.ocDir())); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("manifest %v", got)
	}
}

func TestSubagentAgentOptionUsageErrors(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	for _, c := range []struct {
		args []string
		msg  string
	}{
		{[]string{"list", "-a", "opencode"}, "error: -a needs --installed\n"},
		{[]string{"list", "--installed", "-a", "*"}, "error: list --installed takes one agent\n"},
		{[]string{"list", "--installed", "-a", "cline"}, "error: cline does not support subagents (supported: claude-code, opencode, codex, cursor)\n"},
		{[]string{"update", "-a", "vim"}, `error: unknown agent "vim"; known: `},
		{[]string{"uninstall", "devops", "-a", "cline"}, "error: cline does not support subagents"},
	} {
		if code := h.run(c.args...); code != 2 || !strings.HasPrefix(h.stderr.String(), c.msg) {
			t.Errorf("%v: exit %d, %q", c.args, code, h.stderr)
		}
	}
	if len(h.reg.Requests()) != 0 {
		t.Fatalf("requests %+v", h.reg.Requests())
	}
}
