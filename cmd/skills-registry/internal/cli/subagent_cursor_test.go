package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func withCursor(args ...string) []string { return append(args, "-a", "cursor") }

func (h *subagentHarness) cursorDir() string { return filepath.Join(h.env.Cwd, ".cursor", "agents") }

func (h *subagentHarness) cursorFile(slug string) string {
	return filepath.Join(h.cursorDir(), slug+".md")
}

const readOnlyCursor = "ro may use only Read, and Cursor's documentation has no list of tools for a subagent: it could get more than its author allowed"

func TestSubagentInstallForCursor(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.model = "sonnet" })})
	h.mustRun(withCursor("install", "devops")...)
	if want := []string{"installed devops v1 (model sonnet; tools all tools; skills none) → " + h.cursorFile("devops")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"note: devops: model sonnet is not set for Cursor, which uses its configured model"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if want, text := "---\nname: devops\ndescription: About devops\n---\nYou are devops.\n", readFile(t, h.cursorFile("devops")); text != want {
		t.Fatalf("text %q", text)
	}
	if present(h.dir) {
		t.Fatal("Claude Code's directory written")
	}
	h.fake.agents["devops"].version, h.fake.agents["devops"].description = 2, "Newer"
	h.mustRun(withCursor("update")...)
	if want := []string{"updated devops v1 → v2 (description)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("update %q", h.out())
	}
	h.mustRun(withCursor("uninstall", "devops")...)
	if present(h.cursorFile("devops")) {
		t.Fatal("not uninstalled")
	}
	h.mustRun(withCursor("install", "devops", "-g")...)
	if !present(filepath.Join(h.env.Home, ".cursor", "agents", "devops.md")) || present(h.cursorFile("devops")) {
		t.Fatal("not under ~/.cursor/agents")
	}
}

func TestSubagentCursorRefusals(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"ro": agent("ro"), "explore": agent("explore")})
	if code := h.run(withCursor("install", "ro", "explore")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: explore: explore is a name that Cursor has for an agent of its own, and it would not tell the two apart"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	h.fake.agents["ro"].version = 2
	readOnly(h.fake.agents["ro"])
	if code := h.run(withCursor("update", "--yes")...); code != 1 || !slices.Equal(h.err(), []string{"error: ro: " + readOnlyCursor + "; Cursor keeps v1"}) {
		t.Fatalf("update: exit %d, %q", code, h.err())
	}
}

// TestSubagentEveryAgentLeavesWhatCursorHas: '*' was there before Cursor, as before Codex.
func TestSubagentEveryAgentLeavesWhatCursorHas(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"mine": agent("mine")})
	write(t, h.cursorFile("mine"), "own")
	want := []string{"warning: mine: skipped for Cursor: " + h.cursorFile("mine") + " was not installed by skills-registry or was modified"}
	for _, args := range [][]string{withEvery("install", "mine", "--force"), withEvery("uninstall", "mine")} {
		h.mustRun(args...)
		if !slices.Equal(h.err(), want) || readFile(t, h.cursorFile("mine")) != "own" {
			t.Fatalf("%v: stderr %q", args, h.err())
		}
	}
	if code := h.run(withCursor("install", "mine")...); code != 1 || !strings.HasPrefix(h.err()[0], "conflict: ") {
		t.Fatalf("by its name: exit %d, %q", code, h.err())
	}
}
