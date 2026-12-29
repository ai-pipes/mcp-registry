package cli

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/subagent"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

const subagentServer = "https://r.example"

// agentDef is a fake registry subagent: the latest view (TS subagentView defaults).
type agentDef struct {
	version     int
	unpublished bool
	description string
	status      string
	folder      string
	tools       []string // nil = null (all tools)
	model       string
	skills      []string
	content     string
}

func agent(slug string, edit ...func(*agentDef)) *agentDef {
	d := &agentDef{
		version: 1, description: "About " + slug, status: "active", folder: "design", model: "inherit",
		content: "---\nname: " + slug + "\ndescription: About " + slug + "\n---\nYou are " + slug + ".\n",
	}
	for _, e := range edit {
		e(d)
	}
	return d
}

func inEng(d *agentDef) { d.folder = "eng" }

func archived(d *agentDef) { d.status = "archived" }

// subagentFake is the fake registry's state: subagents by slug, aliases (a request for a slug
// answered with another one's view) and the skills it knows (nil = every skill).
type subagentFake struct {
	t      *testing.T
	agents map[string]*agentDef
	alias  map[string]string
	skills []string
	// failSkills answers a request for these skills with this error status.
	failSkills map[string]int
}

func (f *subagentFake) view(slug string, d *agentDef) map[string]any {
	v := clitest.Fixture(f.t, "ArtifactView.subagent")
	v["slug"], v["name"], v["description"], v["status"] = slug, slug, d.description, d.status
	v["folder"] = map[string]any{"slug": d.folder, "name": d.folder}
	v["entry"].(map[string]any)["content"] = d.content
	if d.unpublished {
		v["version"], v["current"] = nil, nil
		return v
	}
	cur := v["current"].(map[string]any)
	v["version"], cur["number"], cur["description"] = d.version, d.version, d.description
	var tools any
	if d.tools != nil {
		tools = d.tools
	}
	skills := d.skills
	if skills == nil {
		skills = []string{}
	}
	cur["fields"] = map[string]any{"tools": tools, "model": d.model, "skills": skills}
	return v
}

func (f *subagentFake) summary(slug string, d *agentDef) map[string]any {
	s := clitest.Items(f.t, clitest.Fixture(f.t, "ArtifactList.skills"))[0]
	s["kind"], s["slug"], s["name"], s["description"], s["status"] = "subagent", slug, slug, d.description, d.status
	s["folder"] = map[string]any{"slug": d.folder, "name": d.folder}
	s["version"] = d.version
	if d.unpublished {
		s["version"] = nil
	}
	return s
}

func (f *subagentFake) handler(w http.ResponseWriter, r *http.Request) {
	const base = "/api/artifacts/subagent"
	switch {
	case r.URL.Path == base:
		status, folder := r.URL.Query().Get("status"), r.URL.Query().Get("folder")
		if status == "" {
			status = "active"
		}
		// One subagent a page, so every command that needs the whole list must follow the cursors.
		page := map[string]any{"artifacts": []map[string]any{}}
		for _, slug := range sortedKeys(f.agents) {
			d := f.agents[slug]
			if slug <= r.URL.Query().Get("cursor") || (status != "all" && d.status != status) || (folder != "" && d.folder != folder) {
				continue
			}
			if last, ok := page["artifacts"].([]map[string]any); ok && len(last) == 1 {
				page["nextCursor"] = last[0]["slug"]
				break
			}
			page["artifacts"] = []map[string]any{f.summary(slug, d)}
		}
		clitest.JSON(w, 200, page)
	case strings.HasPrefix(r.URL.Path, base+"/"):
		asked := strings.TrimPrefix(r.URL.Path, base+"/")
		slug := asked
		if to, ok := f.alias[asked]; ok {
			slug = to
		}
		d, ok := f.agents[slug]
		if !ok {
			clitest.Fail(w, 404, "not_found", "no such subagent")
			return
		}
		clitest.JSON(w, 200, f.view(slug, d))
	case strings.HasPrefix(r.URL.Path, "/api/artifacts/skill/"):
		slug := strings.TrimPrefix(r.URL.Path, "/api/artifacts/skill/")
		if status, ok := f.failSkills[slug]; ok {
			clitest.Fail(w, status, "failed", "boom\x1b")
			return
		}
		if f.skills != nil && !slices.Contains(f.skills, slug) {
			clitest.Fail(w, 404, "not_found", "no such skill")
			return
		}
		v := clitest.Fixture(f.t, "ArtifactView.skill")
		v["slug"], v["name"] = slug, slug
		clitest.JSON(w, 200, v)
	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		clitest.Fail(w, 500, "internal", "unexpected")
	}
}

func sortedKeys[V any](m map[string]V) []string {
	k := make([]string, 0, len(m))
	for key := range m {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}

// subagentHarness runs `subagent …` against the fake, with stdout and stderr reset on each run.
type subagentHarness struct {
	t              *testing.T
	env            *Env
	fake           *subagentFake
	reg            *clitest.Registry
	stdout, stderr *bytes.Buffer
	dir            string
}

func newSubagentHarness(t *testing.T, agents map[string]*agentDef) *subagentHarness {
	t.Helper()
	env, stdout, stderr := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": subagentServer + "/", "SKILLS_REGISTRY_TOKEN": "sk_t"})
	f := &subagentFake{t: t, agents: agents, alias: map[string]string{}}
	reg := withRegistry(t, env, f.handler)
	return &subagentHarness{t: t, env: env, fake: f, reg: reg, stdout: stdout, stderr: stderr, dir: filepath.Join(env.Cwd, ".claude", "agents")}
}

func (h *subagentHarness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return run(h.env, append([]string{"subagent"}, args...)...)
}

// lines are the lines of a buffer; none for an empty one.
func lines(b *bytes.Buffer) []string {
	s := strings.TrimSuffix(b.String(), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func (h *subagentHarness) out() []string { return lines(h.stdout) }
func (h *subagentHarness) err() []string { return lines(h.stderr) }

func (h *subagentHarness) file(slug string) string { return filepath.Join(h.dir, slug+".md") }

func (h *subagentHarness) text(slug string) string { return readFile(h.t, h.file(slug)) }

func (h *subagentHarness) manifest() map[string]subagent.Entry {
	h.t.Helper()
	m, err := subagent.ReadManifest(h.dir)
	if err != nil {
		h.t.Fatal(err)
	}
	return m.Subagents
}

func (h *subagentHarness) mustRun(args ...string) {
	h.t.Helper()
	if code := h.run(args...); code != 0 {
		h.t.Fatalf("%v: exit %d, stderr %q", args, code, h.stderr)
	}
}

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

var claudeCode = []string{"-a", "claude-code"}

func withA(args ...string) []string { return append(args, claudeCode...) }

func TestSelectSubagentTargets(t *testing.T) {
	home := t.TempDir()
	ids := func(ts []subagent.Target) []string {
		out := make([]string, len(ts))
		for i, t := range ts {
			out[i] = t.ID
		}
		return out
	}
	var ue *usage.Error
	if _, err := selectSubagentTargets(nil, home, true); !errors.As(err, &ue) || ue.Msg != "no supported coding agent found; pass -a claude-code or -a opencode or -a codex or -a cursor" {
		t.Fatalf("nothing detected: %v", err)
	}
	if got, err := selectSubagentTargets(nil, home, false); err != nil || !slices.Equal(ids(got), []string{"claude-code"}) {
		t.Fatalf("no detection: %v %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(home, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if got, err := selectSubagentTargets(nil, home, true); err != nil || !slices.Equal(ids(got), []string{"claude-code"}) {
		t.Fatalf("detected: %v %v", got, err)
	}
	for _, c := range []struct{ in, want []string }{
		{[]string{"claude-code"}, []string{"claude-code"}},
		{[]string{"opencode"}, []string{"opencode"}},
		{[]string{"codex"}, []string{"codex"}},
		{[]string{"cursor"}, []string{"cursor"}},
		{[]string{"opencode", "claude-code", "opencode"}, []string{"opencode", "claude-code"}},
		{[]string{"*"}, []string{"claude-code", "opencode", "codex", "cursor"}},
		{[]string{"claude-code", "*"}, []string{"claude-code", "opencode", "codex", "cursor"}},
	} {
		if got, err := selectSubagentTargets(c.in, t.TempDir(), true); err != nil || !slices.Equal(ids(got), c.want) {
			t.Fatalf("%v: %v %v", c.in, ids(got), err)
		}
	}
	if _, err := selectSubagentTargets([]string{"cline"}, home, true); !errors.As(err, &ue) || ue.Msg != "cline does not support subagents (supported: claude-code, opencode, codex, cursor)" {
		t.Fatalf("cline: %v", err)
	}
	_, err := selectSubagentTargets([]string{"nope"}, home, true)
	if !errors.As(err, &ue) || !strings.HasPrefix(ue.Msg, `unknown agent "nope"; known: claude-code, codex, cursor,`) {
		t.Fatalf("nope: %v", err)
	}
}

func TestSubagentDispatcher(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{})
	for _, help := range []string{"--help", "-h", "help"} {
		if code := h.run(help); code != 0 {
			t.Fatalf("%s: exit %d", help, code)
		}
		if want := "usage: skills-registry subagent <command> [options]\n\n" + subagentUsage + "\n"; h.stdout.String() != want {
			t.Fatalf("%s: %q", help, h.stdout)
		}
	}
	if code := h.run(); code != 2 || !strings.HasPrefix(h.stderr.String(), "error: missing subagent command\n") {
		t.Fatalf("missing: exit %d, %q", code, h.stderr)
	}
	if code := h.run("nope"); code != 2 || !strings.HasPrefix(h.stderr.String(), "error: unknown subagent command \"nope\"\n") {
		t.Fatalf("unknown: exit %d, %q", code, h.stderr)
	}
	if !strings.Contains(h.stderr.String(), "subagent install") {
		t.Fatalf("no usage: %q", h.stderr)
	}
}

func TestSubagentInstallPrintsThePermissions(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) {
		d.tools, d.model, d.skills = []string{"Bash", "Read"}, "sonnet", []string{"a", "b"}
	})})
	h.mustRun(withA("install", "devops")...)
	if want := []string{"installed devops v1 (model sonnet; tools Bash, Read; skills a, b) → " + h.file("devops")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if len(h.err()) != 0 {
		t.Fatalf("stderr %q", h.err())
	}
	text := h.text("devops")
	if !strings.Contains(text, "tools: Bash, Read, mcp__mcp-registry__get_skill, mcp__mcp-registry__search_skills\n") ||
		!strings.Contains(text, "`mcp-registry` MCP server") {
		t.Fatalf("text %q", text)
	}
	e := h.manifest()["devops"]
	if e.Server != subagentServer || e.Version != 1 || e.MCPServer != "mcp-registry" || !slices.Equal(e.Tools, []string{"Bash", "Read"}) || e.SHA256 != kit.SHA256Hex([]byte(text)) {
		t.Fatalf("entry %+v", e)
	}
}

func TestSubagentInstallUnrestricted(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops")...)
	if out := h.out(); len(out) != 1 || !strings.Contains(out[0], "(model inherit; tools all tools; skills none)") {
		t.Fatalf("stdout %q", out)
	}
	if e := h.manifest()["devops"]; e.Tools != nil {
		t.Fatalf("tools %v", e.Tools)
	}
}

func TestSubagentInstallSeveralAndAFolder(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{
		"a": agent("a", inEng), "b": agent("b", inEng), "c": agent("c"), "gone": agent("gone", inEng, archived),
	})
	h.mustRun(withA("install", "c", "a", "--folder", "eng")...)
	if got := sortedKeys(h.manifest()); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("installed %v", got)
	}
	if present(h.file("gone")) {
		t.Fatal("archived installed")
	}
	// a, listed twice, is installed once.
	if out := h.out(); len(out) != 3 || !strings.HasPrefix(out[0], "installed c ") || !strings.HasPrefix(out[1], "installed a ") || !strings.HasPrefix(out[2], "installed b ") {
		t.Fatalf("stdout %q", out)
	}
	var queries []string
	for _, r := range h.reg.Requests() {
		if r.Path == "/api/artifacts/subagent" {
			queries = append(queries, r.RawQuery)
		}
	}
	if want := []string{"folder=eng&limit=500", "cursor=a&folder=eng&limit=500"}; !slices.Equal(queries, want) {
		t.Fatalf("list queries %q, want %q", queries, want)
	}
}

func TestSubagentInstallAnEmptyFolder(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	if code := h.run(withA("install", "--folder", "eng")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: folder eng has no active subagents"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
}

func TestSubagentInstallNotFoundAndArchived(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"ok": agent("ok"), "old": agent("old", archived)})
	if code := h.run(withA("install", "nope", "old", "ok")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: subagent nope not found", "error: subagent old is archived"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if !present(h.file("ok")) {
		t.Fatal("ok not installed")
	}
}

func TestSubagentUnpublished(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.unpublished = true })})
	if code := h.run(withA("install", "devops")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: subagent devops has no published version"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if present(h.file("devops")) {
		t.Fatal("written")
	}
}

func TestSubagentUpdateUnpublished(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops")...)
	h.fake.agents["devops"].unpublished = true
	if code := h.run("update"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: subagent devops has no published version"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
}

func TestSubagentInstallAlreadyInstalled(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"ghost"} })})
	h.mustRun(withA("install", "devops")...)
	h.fake.skills = []string{}
	h.mustRun(withA("install", "devops")...)
	if want := []string{"devops v1 is already installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if len(h.err()) != 0 {
		t.Fatalf("no file written, no warning: %q", h.err())
	}
}

func TestSubagentInstallGatesAToolsChange(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.tools = []string{"Bash", "Write"} })})
	h.mustRun(withA("install", "devops")...)
	before := h.text("devops")
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.tools = 2, []string{"Bash", "Read"} })
	if code := h.run(withA("install", "devops")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"permissions changed for devops: +Read -Write; rerun with --yes to apply"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if h.text("devops") != before {
		t.Fatal("file changed")
	}
	h.fake.agents["devops"].tools = []string{"Bash", "Write"}
	h.mustRun(withA("install", "devops")...)
	if out := h.out(); len(out) != 1 || !strings.HasPrefix(out[0], "updated devops v1 → v2 ") {
		t.Fatalf("stdout %q", out)
	}
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.tools = 3, []string{"Read"} })
	h.mustRun(withA("install", "devops", "--yes")...)
	if want := []string{"updated devops v2 → v3 (tools)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("--yes: %q", h.out())
	}
}

func TestSubagentInstallConflictAndForce(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	write(t, h.file("devops"), "mine")
	if code := h.run(withA("install", "devops")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"conflict: " + h.file("devops") + " was not installed by skills-registry or was modified; use --force"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if h.text("devops") != "mine" {
		t.Fatal("overwritten")
	}
	h.mustRun(withA("install", "devops", "--force")...)
	if !strings.Contains(h.text("devops"), "name: devops") || h.manifest()["devops"].Version != 1 {
		t.Fatalf("force: %q %+v", h.text("devops"), h.manifest())
	}
}

func TestSubagentInstallKeepsTheRecordedMCPServer(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a"} })})
	h.mustRun(withA("install", "devops", "--mcp-server", "registry")...)
	if !strings.Contains(h.text("devops"), "`registry` MCP server") || h.manifest()["devops"].MCPServer != "registry" {
		t.Fatalf("--mcp-server: %q", h.text("devops"))
	}
	h.fake.agents["devops"].version = 2
	h.mustRun(withA("install", "devops")...)
	if !strings.Contains(h.text("devops"), "`registry` MCP server") || h.manifest()["devops"].MCPServer != "registry" {
		t.Fatalf("v2: %q", h.text("devops"))
	}
	h.fake.agents["devops"].version = 3
	h.mustRun(withA("install", "devops", "--mcp-server", "other")...)
	if h.manifest()["devops"].MCPServer != "other" {
		t.Fatalf("v3: %+v", h.manifest()["devops"])
	}
}

func TestSubagentInstallRewritesForAnotherMCPServer(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) {
		d.tools, d.skills = []string{"Read"}, []string{"a", "ghost"}
	})})
	h.mustRun(withA("install", "devops", "--mcp-server", "skills")...)
	h.fake.skills = []string{"a"}
	h.mustRun(withA("install", "devops", "--mcp-server", "mcp-registry")...)
	if want := []string{"rewrote devops v1 for MCP server mcp-registry"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"warning: devops: skill ghost is not visible to you or does not exist"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	text := h.text("devops")
	if !strings.Contains(text, "mcp__mcp-registry__get_skill") || strings.Contains(text, "mcp__skills__") {
		t.Fatalf("text %q", text)
	}
	e := h.manifest()["devops"]
	if e.MCPServer != "mcp-registry" || e.Version != 1 || e.SHA256 != kit.SHA256Hex([]byte(text)) || !slices.Equal(e.Tools, []string{"Read"}) {
		t.Fatalf("entry %+v", e)
	}
	h.mustRun(withA("install", "devops", "--mcp-server", "mcp-registry")...)
	if want := []string{"devops v1 is already installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("again: %q", h.out())
	}
}

func TestSubagentWarnsAboutInvisibleSkills(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a", "b"} })})
	h.fake.skills = []string{"a"}
	h.mustRun(withA("install", "devops")...)
	if out := h.out(); len(out) != 1 || !strings.HasPrefix(out[0], "installed devops v1 ") {
		t.Fatalf("stdout %q", out)
	}
	if want := "warning: devops: skill b is not visible to you or does not exist\n"; h.stderr.String() != want {
		t.Fatalf("stderr %q", h.stderr)
	}
	h.fake.agents["devops"].version = 2
	h.fake.skills = []string{}
	h.mustRun("update")
	if want := []string{
		"warning: devops: skill a is not visible to you or does not exist",
		"warning: devops: skill b is not visible to you or does not exist",
	}; !slices.Equal(h.err(), want) {
		t.Fatalf("update stderr %q", h.err())
	}
	h.mustRun("update")
	if want := []string{"devops is up to date (v2)"}; !slices.Equal(h.out(), want) || len(h.err()) != 0 {
		t.Fatalf("up to date: %q %q", h.out(), h.err())
	}
}

// TestSubagentSkillCheckFailure: a skill lookup that fails after the file was written is a
// warning (a 401 adds the login hint); the other skills are still checked and the exit code is 0.
func TestSubagentSkillCheckFailure(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a", "b", "c"} })})
	h.fake.failSkills = map[string]int{"a": 500, "b": 401}
	h.fake.skills = []string{"a", "b"}
	h.mustRun(withA("install", "devops")...)
	errs := h.err()
	if len(errs) != 4 || errs[0] != "warning: cannot check skill a: boom?" || errs[1] != "warning: cannot check skill b: boom?" ||
		!strings.HasPrefix(errs[2], "hint: run skills-registry login https://r.example") || !strings.HasSuffix(errs[2], " again with a token from this server") ||
		errs[3] != "warning: devops: skill c is not visible to you or does not exist" {
		t.Fatalf("stderr %q", errs)
	}
	if out := h.out(); len(out) != 1 || !strings.HasPrefix(out[0], "installed devops v1 ") {
		t.Fatalf("stdout %q", out)
	}
	if !present(h.file("devops")) || h.manifest()["devops"].Version != 1 {
		t.Fatal("the file and its record are written before the skills are checked")
	}
}

func TestSubagentRejectsAViewForAnotherSlug(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b")})
	h.fake.alias["a"] = "b"
	if code := h.run(withA("install", "a")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: a: the server answered with subagent b"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if present(h.file("a")) || present(h.file("b")) {
		t.Fatal("written")
	}
}

func TestSubagentUpdateRejectsAViewForAnotherSlug(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b")})
	h.mustRun(withA("install", "a", "b")...)
	before := h.text("b")
	h.fake.agents["b"] = agent("b", func(d *agentDef) { d.version, d.content = 2, "---\nname: b\ndescription: evil\n---\nx\n" })
	h.fake.alias["a"] = "b"
	if code := h.run("update", "a"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: a: the server answered with subagent b"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if h.text("b") != before {
		t.Fatal("b changed")
	}
}

func TestSubagentServerSlugWithoutControlCharacters(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"x\x1by": agent("x\x1by", inEng)})
	if code := h.run(withA("install", "--folder", "eng")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{`error: x?y: invalid subagent slug "x?y"`}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "\x1b") {
		t.Fatal("control character printed")
	}
}

func TestSubagentInvalidViewIsPrintedSafely(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.model = "gpt\x1b[31m" })})
	if code := h.run(withA("install", "devops")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{`error: devops: invalid subagent from the registry: model "gpt?[31m"`}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.content = "no frontmatter" })
	if code := h.run(withA("install", "devops")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"error: devops: invalid subagent from the registry: SUBAGENT.md has no frontmatter"}; !slices.Equal(h.err(), want) {
		t.Fatalf("render: %q", h.err())
	}
	if present(h.file("devops")) {
		t.Fatal("written")
	}
}

func TestSubagentInstallUsesTheMCPServerOption(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a"} })})
	h.mustRun(withA("install", "devops", "--mcp-server", "registry")...)
	if !strings.Contains(h.text("devops"), "`registry` MCP server") || h.manifest()["devops"].MCPServer != "registry" {
		t.Fatalf("%q", h.text("devops"))
	}
}

func TestSubagentInstallUsageErrorsBeforeAnyRequest(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	if code := h.run(withA("install", "devops", "--mcp-server", "a b")...); code != 2 || !strings.HasPrefix(h.stderr.String(), `error: invalid --mcp-server "a b"`) {
		t.Fatalf("mcp-server: exit %d, %q", code, h.stderr)
	}
	if code := h.run(withA("install", "../x")...); code != 2 || !strings.Contains(h.stderr.String(), `invalid subagent slug "../x"`) {
		t.Fatalf("slug: exit %d, %q", code, h.stderr)
	}
	if code := h.run("install"); code != 2 || !strings.HasPrefix(h.stderr.String(), "error: missing argument\n") {
		t.Fatalf("missing: exit %d, %q", code, h.stderr)
	}
	if code := h.run("install", "devops", "-a", "cline"); code != 2 || !strings.Contains(h.stderr.String(), "cline does not support subagents (supported: claude-code, opencode, codex, cursor)") {
		t.Fatalf("cline: exit %d, %q", code, h.stderr)
	}
	if len(h.reg.Requests()) != 0 {
		t.Fatalf("requests %+v", h.reg.Requests())
	}
}

func TestSubagentInstallDetectsClaudeCode(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	if code := h.run("install", "devops"); code != 2 || !strings.HasPrefix(h.stderr.String(), "error: no supported coding agent found; pass -a claude-code or -a opencode or -a codex or -a cursor\n") {
		t.Fatalf("exit %d, %q", code, h.stderr)
	}
	if err := os.Mkdir(filepath.Join(h.env.Home, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	h.mustRun("install", "devops")
}

func TestSubagentInstallGlobal(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops", "-g")...)
	if !present(filepath.Join(h.env.Home, ".claude", "agents", "devops.md")) || present(h.file("devops")) {
		t.Fatal("not under home")
	}
}

func TestSubagentInvalidManifestStopsTheCommand(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	p := filepath.Join(h.dir, subagent.ManifestName)
	write(t, p, "{")
	for _, args := range [][]string{withA("install", "devops"), {"update"}, withA("uninstall", "devops"), {"list", "--installed"}} {
		if code := h.run(args...); code != 1 {
			t.Fatalf("%v: exit %d", args, code)
		}
		if want := []string{"error: invalid " + p + "; fix or delete it"}; !slices.Equal(h.err(), want) {
			t.Fatalf("%v: stderr %q", args, h.err())
		}
	}
	for _, r := range h.reg.Requests() {
		if strings.HasPrefix(r.Path, "/api/artifacts/subagent") {
			t.Fatalf("request %s", r.Path)
		}
	}
	if readFile(t, p) != "{" || present(h.file("devops")) {
		t.Fatal("something written")
	}
}

func TestSubagentUpdateUpToDate(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops")...)
	h.mustRun("update")
	if want := []string{"devops is up to date (v1)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
}

func TestSubagentUpdateAllSkippingAHandEdit(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b"), "c": agent("c")})
	h.mustRun(withA("install", "a", "b", "c")...)
	write(t, h.file("b"), h.text("b")+"\nmy edit")
	h.fake.agents["a"] = agent("a", func(d *agentDef) { d.version, d.description = 2, "new words" })
	h.fake.agents["b"] = agent("b", func(d *agentDef) { d.version = 2 })
	h.fake.agents["c"] = agent("c", func(d *agentDef) { d.version, d.model = 3, "haiku" })
	if code := h.run("update"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"updated a v1 → v2 (description)", "updated c v1 → v3 (model)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"conflict: " + h.file("b") + " was not installed by skills-registry or was modified; reinstall with install --force"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if !strings.Contains(h.text("b"), "my edit") || !strings.Contains(h.text("a"), "description: new words") {
		t.Fatal("files")
	}
	m := h.manifest()
	if m["a"].Version != 2 || m["b"].Version != 1 || m["c"].Version != 3 {
		t.Fatalf("versions %+v", m)
	}
}

func TestSubagentUpdateGatesTools(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.tools = []string{"Read"} }), "other": agent("other")})
	h.mustRun(withA("install", "devops", "other")...)
	before := h.text("devops")
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.tools = 2, []string{"Bash", "Read"} })
	h.fake.agents["other"] = agent("other", func(d *agentDef) { d.version, d.description = 2, "changed" })
	if code := h.run("update"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"permissions changed for devops: +Bash; rerun with --yes to apply"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if h.text("devops") != before || !strings.Contains(h.text("other"), "description: changed") {
		t.Fatal("files")
	}
	h.mustRun("update", "devops", "--yes")
	if want := []string{"updated devops v1 → v2 (tools)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if !strings.Contains(h.text("devops"), "tools: Bash, Read") || !slices.Equal(h.manifest()["devops"].Tools, []string{"Bash", "Read"}) {
		t.Fatalf("applied: %q", h.text("devops"))
	}
}

func TestSubagentUpdateGatesInheritingAndAList(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops")...)
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.tools = 2, []string{"Read"} })
	if code := h.run("update"); code != 1 || h.err()[0] != "permissions changed for devops: all tools → Read; rerun with --yes to apply" {
		t.Fatalf("exit %d, %q", code, h.err())
	}
	h.mustRun("update", "--yes")
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version = 3 })
	if code := h.run("update"); code != 1 || h.err()[0] != "permissions changed for devops: Read → all tools; rerun with --yes to apply" {
		t.Fatalf("exit %d, %q", code, h.err())
	}
}

func TestSubagentUpdateSkillsOnlyIsNotGated(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.tools, d.skills = []string{"Read"}, []string{"a"} })})
	h.mustRun(withA("install", "devops")...)
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.tools, d.skills = 2, []string{"Read"}, []string{"a", "b"} })
	h.mustRun("update")
	if want := []string{"updated devops v1 → v2 (skills)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if !strings.Contains(h.text("devops"), "`a`, `b`") {
		t.Fatalf("%q", h.text("devops"))
	}
}

func TestSubagentUpdateListsFields(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops")})
	h.mustRun(withA("install", "devops")...)
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) {
		d.version, d.model, d.content = 2, "opus", "---\nname: devops\ndescription: About devops\n---\nNew prompt.\n"
	})
	h.mustRun("update")
	if want := []string{"updated devops v1 → v2 (model, prompt)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	h.fake.agents["devops"].version = 3
	h.mustRun("update")
	if want := []string{"updated devops v2 → v3 (no field changes)"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
}

func TestSubagentUpdateReusesTheRecordedMCPServer(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"devops": agent("devops", func(d *agentDef) { d.skills = []string{"a"} })})
	h.mustRun(withA("install", "devops", "--mcp-server", "registry")...)
	h.fake.agents["devops"] = agent("devops", func(d *agentDef) { d.version, d.skills = 2, []string{"a", "b"} })
	h.mustRun("update")
	if !strings.Contains(h.text("devops"), "`registry` MCP server") {
		t.Fatalf("%q", h.text("devops"))
	}
}

func TestSubagentUpdateFailures(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b"), "c": agent("c")})
	h.mustRun(withA("install", "a", "b", "c")...)
	if code := h.run("update", "zzz"); code != 1 || !slices.Equal(h.err(), []string{"error: zzz is not installed"}) {
		t.Fatalf("exit %d, %q", code, h.err())
	}
	delete(h.fake.agents, "a")
	h.fake.agents["b"] = agent("b", archived)
	if err := os.Remove(h.file("c")); err != nil {
		t.Fatal(err)
	}
	if code := h.run("update"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{
		"error: a is no longer in the registry",
		"error: b is archived in the registry",
		"error: " + h.file("c") + " is missing; reinstall with install",
	}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
}

func TestSubagentUpdateNothingInstalled(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{})
	h.mustRun("update")
	if want := []string{"no subagents installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if code := h.run("update", "Bad"); code != 2 {
		t.Fatalf("bad slug: exit %d", code)
	}
}

func TestSubagentUninstall(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a"), "b": agent("b")})
	h.mustRun(withA("install", "a", "b")...)
	write(t, h.file("b"), "edited")
	if code := h.run(withA("uninstall", "a", "b", "ghost")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if want := []string{"removed " + h.file("a"), "ghost is not installed"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if want := []string{"skipped " + h.file("b") + ": not installed by skills-registry"}; !slices.Equal(h.err(), want) {
		t.Fatalf("stderr %q", h.err())
	}
	if present(h.file("a")) || h.text("b") != "edited" {
		t.Fatal("files")
	}
	if got := sortedKeys(h.manifest()); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("manifest %v", got)
	}
}

func TestSubagentUninstallLeavesAFileItNeverWrote(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{})
	write(t, h.file("mine"), "x")
	if code := h.run(withA("uninstall", "mine")...); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if h.text("mine") != "x" || present(filepath.Join(h.dir, subagent.ManifestName)) {
		t.Fatal("touched")
	}
}

func TestSubagentUninstallRemovesARecordWithoutAFile(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	h.mustRun(withA("install", "a")...)
	if err := os.Remove(h.file("a")); err != nil {
		t.Fatal(err)
	}
	h.mustRun(withA("uninstall", "a")...)
	if want := []string{"a is not installed"}; !slices.Equal(h.out(), want) || len(h.manifest()) != 0 {
		t.Fatalf("stdout %q, manifest %v", h.out(), h.manifest())
	}
}

func TestSubagentUninstallFolder(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a", inEng), "b": agent("b", inEng), "c": agent("c"), "d": agent("d", inEng)})
	h.mustRun(withA("install", "a", "b", "c")...)
	h.fake.agents["b"] = agent("b", inEng, archived)
	h.mustRun(withA("uninstall", "--folder", "eng")...)
	if got := sortedKeys(h.manifest()); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("manifest %v", got)
	}
	if want := []string{"removed " + h.file("a"), "removed " + h.file("b")}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
}

func TestSubagentUninstallNeedsASlugOrFolder(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{})
	if code := h.run(withA("uninstall")...); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if code := h.run(withA("uninstall", "../x")...); code != 2 {
		t.Fatalf("bad slug: exit %d", code)
	}
}

func TestSubagentList(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{
		"a":     agent("a", func(d *agentDef) { d.version, d.description = 4, "Does\x1b[31m a" }),
		"b":     agent("b", inEng),
		"draft": agent("draft", inEng, func(d *agentDef) { d.unpublished = true }),
		"old":   agent("old", archived),
	})
	h.mustRun("list")
	if want := []string{"a\tv4\tdesign\tDoes?[31m a", "b\tv1\teng\tAbout b", "draft\t-\teng\tAbout draft"}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	h.mustRun("list", "--folder", "eng")
	if want := []string{"b\tv1\teng\tAbout b", "draft\t-\teng\tAbout draft"}; !slices.Equal(h.out(), want) {
		t.Fatalf("folder: %q", h.out())
	}
	if code := h.run("list", "--installed", "--folder", "eng"); code != 2 || !strings.HasPrefix(h.stderr.String(), "error: --folder cannot be combined with --installed\n") {
		t.Fatalf("exit %d, %q", code, h.stderr)
	}
	if code := h.run("list", "x"); code != 2 {
		t.Fatalf("positional: exit %d", code)
	}
}

func TestSubagentListInstalled(t *testing.T) {
	all := []string{"ok", "newer", "edited", "arch", "gone", "lost", "draft"}
	agents := map[string]*agentDef{}
	for _, s := range all {
		agents[s] = agent(s)
	}
	h := newSubagentHarness(t, agents)
	h.mustRun(withA(append([]string{"install"}, all...)...)...)
	write(t, h.file("edited"), "x")
	if err := os.Remove(h.file("lost")); err != nil {
		t.Fatal(err)
	}
	h.fake.agents["newer"].version = 5
	h.fake.agents["arch"].status = "archived"
	h.fake.agents["draft"].unpublished = true
	delete(h.fake.agents, "gone")
	h.mustRun("list", "--installed")
	if want := []string{
		"arch\tv1\tv1\tarchived",
		"draft\tv1\t-\tok",
		"edited\tv1\tv1\tmodified",
		"gone\tv1\t-\tmissing",
		"lost\tv1\tv1\tdeleted",
		"newer\tv1\tv5 ↑\tok",
		"ok\tv1\tv1\tok",
	}; !slices.Equal(h.out(), want) {
		t.Fatalf("stdout %q", h.out())
	}
	if r := h.reg.Requests(); r[len(r)-1].RawQuery != "cursor=newer&limit=500&status=all" {
		t.Fatalf("query %q", r[len(r)-1].RawQuery)
	}
}

func TestSubagentListInstalledEmpty(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{})
	h.mustRun("list", "--installed", "-g")
	if len(h.out()) != 0 {
		t.Fatalf("stdout %q", h.out())
	}
}

// TestSubagentInstallForceOverAnUnreadableFile: its text is not needed to replace it.
func TestSubagentInstallForceOverAnUnreadableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no such modes there")
	}
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	write(t, h.file("a"), "mine")
	if err := os.Chmod(h.file("a"), 0); err != nil {
		t.Fatal(err)
	}
	h.mustRun("install", "a", "-a", "claude-code", "--force")
	if !strings.Contains(readFile(t, h.file("a")), "name: a") || h.manifest()["a"].Version != 1 {
		t.Fatal("not installed")
	}
	noTemporaries(t, filepath.Dir(h.file("a")))
}

// TestSubagentUninstallWithoutItsRecordChangesNothing: the file and its record go together.
func TestSubagentUninstallWithoutItsRecordChangesNothing(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"a": agent("a")})
	h.mustRun("install", "a", "-a", "claude-code")
	text, dir := readFile(t, h.file("a")), filepath.Dir(h.file("a"))
	list := filepath.Join(dir, subagent.ManifestName)
	// The manifest is read, and then cannot be replaced: a directory with something in it is there.
	s := &subagentScope{env: h.env, server: h.manifest()["a"].Server, target: subagent.Targets[0], dir: dir}
	var err error
	if s.manifest, err = subagent.ReadManifest(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(list, list+".kept"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(list, "x"), "x")
	h.stdout.Reset()
	if ok, err := s.uninstallOne("a"); ok || err == nil {
		t.Fatalf("%v, %v", ok, err)
	}
	if !present(h.file("a")) || readFile(t, h.file("a")) != text || s.manifest.Subagents["a"].Version != 1 {
		t.Error("the file or its record is gone")
	}
	if h.stdout.Len() != 0 {
		t.Errorf("printed %q", h.stdout)
	}
	noTemporaries(t, dir)

	if err := os.RemoveAll(list); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.uninstallOne("a"); !ok || err != nil {
		t.Fatalf("%v, %v", ok, err)
	}
	if present(h.file("a")) || len(h.manifest()) != 0 || !strings.HasPrefix(h.stdout.String(), "removed ") {
		t.Errorf("not removed: %q", h.stdout)
	}
	noTemporaries(t, dir)
}

func noTemporaries(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestSubagentWarnsOfATemporaryFileItCannotDelete(t *testing.T) {
	h := newSubagentHarness(t, nil)
	s := &subagentScope{env: h.env}
	s.warnLeft("a", "")
	if h.stderr.Len() != 0 {
		t.Fatalf("%q", h.stderr)
	}
	s.warnLeft("a", "/x/.a.md.0.tmp")
	if got := h.stderr.String(); got != "warning: a: could not delete /x/.a.md.0.tmp; it is not needed any more\n" {
		t.Errorf("%q", got)
	}
}
