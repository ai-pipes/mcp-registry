package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func withCursor(args ...string) []string { return append(args, "-a", "cursor") }

func (h *subagentHarness) cursorDir() string { return filepath.Join(h.env.Cwd, ".cursor", "agents") }

func (h *subagentHarness) cursorFile(slug string) string {
	return filepath.Join(h.cursorDir(), slug+".md")
}

// readOnlyDir makes dir, if need be, one that nobody can write to until the test ends.
func readOnlyDir(t *testing.T, dir string) { t.Helper(); chmodDir(t, dir, 0o500) }

// closedDir is readOnlyDir without the right to look inside either.
func closedDir(t *testing.T, dir string) { t.Helper(); chmodDir(t, dir, 0) }

func chmodDir(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes do not stop this user")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // G302: a test directory, to be removed
}

const readOnlyCursor = "ro may use only Read, and Cursor does not keep to a subagent's list of tools: it would get more than its author allowed"

func TestSubagentInstallForCursor(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.model = "sonnet" })})
	h.mustRun(withCursor("install", "devops")...)
	if want := []string{"installed devops v1 (model sonnet; tools all tools; skills none) → " + h.cursorFile("devops")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"note: devops: model sonnet is not set for Cursor, which runs it on the model of the agent that starts it"}; !slices.Equal(h.err(), want) {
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

// late are the agents that '*' did not know at first, with their directories.
func (h *subagentHarness) late() map[string]string {
	return map[string]string{"Codex": filepath.Dir(h.codexDir()), "Cursor": filepath.Dir(h.cursorDir())}
}

// TestSubagentEveryAgentPassesOverADirectoryItCannotUse: a script with '*' that worked before Codex
// and Cursor were among all must not begin to fail on what is in their place.
func TestSubagentEveryAgentPassesOverADirectoryItCannotUse(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, dir string){
		"a file in its place":   func(t *testing.T, dir string) { write(t, dir, "mine") },
		"a broken manifest":     func(t *testing.T, dir string) { write(t, filepath.Join(dir, "agents", ".skills-registry.json"), "{") },
		"a file in agents":      func(t *testing.T, dir string) { write(t, filepath.Join(dir, "agents"), "mine") },
		"not to be written":     func(t *testing.T, dir string) { readOnlyDir(t, dir) },
		"agents not to be read": func(t *testing.T, dir string) { closedDir(t, filepath.Join(dir, "agents")) },
	} {
		for agentName := range (&subagentHarness{env: &Env{}}).late() {
			t.Run(name+" "+agentName, func(t *testing.T) {
				h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b")})
				spoil(t, h.late()[agentName])
				h.mustRun(withEvery("install", "a", "b")...)
				if !present(h.file("a")) || !present(h.file("b")) || !present(h.ocFile("a")) {
					t.Fatal("not installed for the others")
				}
				if len(h.err()) == 0 {
					t.Fatal("no warning")
				}
				for _, line := range h.err() {
					if !strings.HasPrefix(line, "warning: ") || !strings.Contains(line, "skipped for "+agentName) {
						t.Errorf("install: %q", line)
					}
				}
				h.fake.agents["a"].version = 2
				h.mustRun(withEvery("update")...)
				if h.manifest()["a"].Version != 2 {
					t.Fatal("not updated for the others")
				}
				h.mustRun(withEvery("uninstall", "a", "b")...)
				if present(h.file("a")) || present(h.ocFile("b")) {
					t.Fatal("not removed for the others")
				}
				// Asked for by its name it is an error.
				if code := h.run("install", "a", "-a", strings.ToLower(agentName)); code != 1 {
					t.Fatalf("by its name: exit %d, %q", code, h.err())
				}
			})
		}
	}
}

func TestSubagentEveryAgentStillFailsOnTheFirstOnes(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	write(t, filepath.Dir(h.ocDir()), "mine")
	if code := h.run(withEvery("install", "a")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
}

// TestSubagentEveryAgentPassesOverWhatItCannotChange: installed, and then the directory is closed.
func TestSubagentEveryAgentPassesOverWhatItCannotChange(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	h.mustRun(withEvery("install", "a")...)
	text := readFile(t, h.cursorFile("a"))
	readOnlyDir(t, h.cursorDir())
	h.fake.agents["a"].version, h.fake.agents["a"].description = 2, "Newer"
	for _, args := range [][]string{{"update"}, {"install", "a"}, {"uninstall", "a"}} {
		h.mustRun(withEvery(args...)...)
		if len(h.err()) != 1 || !strings.HasPrefix(h.err()[0], "warning: a: skipped for Cursor: ") {
			t.Fatalf("%v: %q", args, h.err())
		}
	}
	if readFile(t, h.cursorFile("a")) != text || h.ocManifest(h.cursorDir())["a"].Version != 1 {
		t.Fatal("Cursor's file or record touched")
	}
	if present(h.file("a")) {
		t.Fatal("not removed for Claude Code")
	}
	if code := h.run(withCursor("update")...); code != 1 {
		t.Fatalf("by its name: exit %d", code)
	}
}
