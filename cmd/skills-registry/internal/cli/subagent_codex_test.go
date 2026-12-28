package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
)

func withCodex(args ...string) []string { return append(args, "-a", "codex") }

func withEvery(args ...string) []string { return append(args, "-a", "*") }

func readOnly(d *agentDef) { d.tools = []string{"Read"} }

// codexDir is the project's .codex/agents.
func (h *subagentHarness) codexDir() string { return filepath.Join(h.env.Cwd, ".codex", "agents") }

func (h *subagentHarness) codexFile(slug string) string {
	return filepath.Join(h.codexDir(), slug+".toml")
}

const readOnlyReason = "ro may use only Read, and Codex cannot limit the tools of one agent: it would get more than its author allowed"

func TestSubagentInstallForCodex(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) {
		d.model, d.skills = "sonnet", []string{"a"}
	})})
	h.mustRun(withCodex("install", "devops")...)
	if want := []string{"installed devops v1 (model sonnet; tools all tools; skills a) → " + h.codexFile("devops")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"note: devops: model sonnet is not set for Codex, which uses its configured model"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	text := readFile(t, h.codexFile("devops"))
	want := "name = \"devops\"\ndescription = \"About devops\"\ndeveloper_instructions = \"\"\"\n" +
		"Before starting, load each of these skills with the `get_skill` tool of the `mcp-registry` MCP server and follow them: `a`.\n" +
		"If a skill cannot be loaded, stop and report it instead of improvising.\n\nYou are devops.\n\"\"\"\n"
	if text != want {
		t.Fatalf("text\n%s\nwant\n%s", text, want)
	}
	e := h.ocManifest(h.codexDir())["devops"]
	if e.Server != subagentServer || e.Version != 1 || e.MCPServer != "mcp-registry" || e.SHA256 != kit.SHA256Hex([]byte(text)) || e.Tools != nil {
		t.Fatalf("entry %+v", e)
	}
	if present(h.dir) || present(h.ocDir()) {
		t.Fatal("another agent's directory written")
	}
	h.mustRun(withCodex("install", "devops")...)
	if want := []string{"devops v1 is already installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("again %q", h.out())
	}
}

func TestSubagentInstallForCodexGlobal(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withCodex("install", "devops", "-g")...)
	file := filepath.Join(h.env.Home, ".codex", "agents", "devops.toml")
	if !present(file) || present(h.codexFile("devops")) {
		t.Fatal("not under ~/.codex/agents")
	}
	h.mustRun(withCodex("list", "--installed", "-g")...)
	if want := []string{"devops\tv1\tv1\tok"}; !slices.Equal(h.out(), want) {
		t.Fatalf("list %q", h.out())
	}
	h.mustRun(withCodex("uninstall", "devops", "-g")...)
	if present(file) {
		t.Fatal("not uninstalled")
	}
}

func TestSubagentCodexRefusals(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{
		"ro":     agent("ro", readOnly),
		"worker": agent("worker"),
		"blank":  agent("blank", func(d *agentDef) { d.content = "---\nname: blank\n---\n\n" }),
		"open":   agent("open"),
	})
	if code := h.run(withCodex("install", "ro", "worker", "blank", "open")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{
		"error: ro: " + readOnlyReason,
		"error: worker: worker is an agent of Codex itself, which this one would replace",
		"error: blank: blank has no instructions, and Codex does not load an agent without them",
	}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if got := sortedKeys(h.ocManifest(h.codexDir())); !slices.Equal(got, []string{"open"}) || present(h.codexFile("ro")) {
		t.Fatalf("installed %v", got)
	}
	// --yes accepts changed tools, --force takes over a file: neither goes round a refusal.
	if code := h.run(withCodex("install", "ro", "--yes", "--force")...); code != 1 || present(h.codexFile("ro")) {
		t.Fatalf("forced: exit %d", code)
	}
}

func TestSubagentCodexUpdate(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"ro": agent("ro", func(d *agentDef) { d.skills = []string{"a"} })})
	h.mustRun(withCodex("install", "ro", "--mcp-server", "rc")...)
	d := h.fake.agents["ro"]
	d.version, d.description, d.content = 2, "Newer", "---\nname: ro\n---\nOther.\n"
	h.mustRun(withCodex("update")...)
	if want := []string{"updated ro v1 → v2 (description, prompt)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("update %q", h.out())
	}
	text := readFile(t, h.codexFile("ro"))
	if !strings.Contains(text, "of the `rc` MCP server") {
		t.Fatalf("text %q", text)
	}

	// A version that restricts its tools: refused, also with --yes, by update and by install.
	d.version, d.tools = 3, []string{"Read"}
	want := []string{"error: ro: " + readOnlyReason}
	for _, args := range [][]string{{"update"}, {"update", "ro", "--yes"}, {"install", "ro", "--yes"}} {
		if code := h.run(withCodex(args...)...); code != 1 || !slices.Equal(h.err(), want) {
			t.Fatalf("%v: exit %d, %q", args, code, h.err())
		}
	}
	if readFile(t, h.codexFile("ro")) != text || h.ocManifest(h.codexDir())["ro"].Version != 2 {
		t.Fatal("the installed file was touched")
	}
	h.mustRun(withCodex("list", "--installed")...)
	if want := []string{"ro\tv2\tv3 ↑\tok"}; !slices.Equal(h.out(), want) {
		t.Fatalf("list %q", h.out())
	}
}

// TestSubagentEveryAgentPassesOverWhatCodexRefuses: '*' was there before Codex, so what Codex
// cannot take does not fail it.
func TestSubagentEveryAgentPassesOverWhatCodexRefuses(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"ro": agent("ro", readOnly)})
	h.mustRun(withEvery("install", "ro")...)
	if !present(h.file("ro")) || !present(h.ocFile("ro")) || present(h.codexDir()) {
		t.Fatal("not in Claude Code and OpenCode alone")
	}
	if want := []string{"warning: ro: skipped for Codex: " + readOnlyReason}; !slices.Equal(h.err(), want) {
		t.Fatalf("install stderr %q", h.err())
	}
	// It has no record for Codex, which an update of all agents passes over too.
	h.fake.agents["ro"].version = 2
	h.mustRun(withEvery("update", "ro")...)
	if len(h.out()) != 2 || !slices.Equal(h.err(), []string{"warning: ro: skipped for Codex: it is not installed there"}) {
		t.Fatalf("update %q, stderr %q", h.out(), h.err())
	}
	h.mustRun(withEvery("uninstall", "ro")...)

	// Named beside '*', Codex is asked for: an error.
	if code := h.run(withCodex(withEvery("install", "ro")...)...); code != 1 ||
		!slices.Equal(h.err(), []string{"error: ro: " + readOnlyReason}) {
		t.Fatalf("named: exit %d, %q", code, h.err())
	}
}

func TestSubagentEveryAgentKeepsWhatCodexHasWhenAnUpdateIsRefused(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"ro": agent("ro")})
	h.mustRun(withEvery("install", "ro")...)
	text := readFile(t, h.codexFile("ro"))
	h.fake.agents["ro"].version = 2
	readOnly(h.fake.agents["ro"])
	for _, args := range [][]string{{"update", "--yes"}, {"install", "ro", "--yes"}} {
		h.mustRun(withEvery(args...)...)
		if want := []string{"warning: ro: skipped for Codex, which keeps v1: " + readOnlyReason}; !slices.Equal(h.err(), want) {
			t.Fatalf("%v: stderr %q", args, h.err())
		}
	}
	if readFile(t, h.codexFile("ro")) != text || h.manifest()["ro"].Version != 2 {
		t.Fatal("Codex's file touched, or Claude Code's not updated")
	}
}

// TestSubagentEveryAgentKeepsItsOtherFailures: only what Codex cannot take is passed over.
func TestSubagentEveryAgentKeepsItsOtherFailures(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"mine": agent("mine")})
	write(t, h.codexFile("mine"), "own")
	if code := h.run(withEvery("install", "mine")...); code != 1 ||
		!slices.Equal(h.err(), []string{"conflict: " + h.codexFile("mine") + " was not installed by skills-registry or was modified; use --force"}) {
		t.Fatalf("conflict: exit %d, %q", code, h.err())
	}
	if code := h.run(withEvery("update", "other")...); code != 1 || h.err()[0] != "error: other is not installed" {
		t.Fatalf("not installed anywhere: exit %d, %q", code, h.err())
	}
	if readFile(t, h.codexFile("mine")) != "own" {
		t.Fatal("a file of the user's was touched")
	}
}
