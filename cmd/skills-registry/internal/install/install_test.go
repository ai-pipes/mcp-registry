package install

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func agent(t *testing.T, id string) Agent {
	t.Helper()
	for _, a := range Agents {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no agent %q", id)
	return Agent{}
}

func ids(as []Agent) []string {
	out := []string{}
	for _, a := range as {
		out = append(out, a.ID)
	}
	return out
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, p, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // G304: a test file under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func TestAgentsAreTheTypeScriptRows(t *testing.T) {
	want := []string{"claude-code", "codex", "cursor", "gemini-cli", "github-copilot", "opencode", "cline", "windsurf", "goose", "amp", "roo", "pi"}
	if got := ids(Agents); !reflect.DeepEqual(got, want) {
		t.Fatalf("agents %v", got)
	}
	if a := agent(t, "opencode"); a != (Agent{"opencode", ".agents/skills", ".config/opencode/skills", ".config/opencode"}) {
		t.Fatalf("opencode %+v", a)
	}
	if a := agent(t, "windsurf"); a != (Agent{"windsurf", ".windsurf/skills", ".codeium/windsurf/skills", ".codeium/windsurf"}) {
		t.Fatalf("windsurf %+v", a)
	}
}

func TestSelectAgents(t *testing.T) {
	home := t.TempDir()
	if got, err := SelectAgents(nil, home); err != nil || len(got) != 0 {
		t.Fatalf("detected %v, %v", got, err)
	}
	mkdir(t, filepath.Join(home, ".cursor"))
	mkdir(t, filepath.Join(home, ".config", "opencode"))
	if got, _ := SelectAgents(nil, home); !reflect.DeepEqual(ids(got), []string{"cursor", "opencode"}) {
		t.Fatalf("detected %v", ids(got))
	}
	if got, _ := SelectAgents([]string{"codex", "*"}, home); !reflect.DeepEqual(got, Agents) {
		t.Fatalf("* gives %v", ids(got))
	}
	if got, _ := SelectAgents([]string{"codex", "codex", "roo"}, home); !reflect.DeepEqual(ids(got), []string{"codex", "roo"}) {
		t.Fatalf("picked %v", ids(got))
	}
	_, err := SelectAgents([]string{"vim"}, home)
	var u *usage.Error
	if !errors.As(err, &u) || u.Msg != `unknown agent "vim"; known: claude-code, codex, cursor, gemini-cli, github-copilot, opencode, cline, windsurf, goose, amp, roo, pi` {
		t.Fatalf("err %v", err)
	}
}

func TestPlanInstall(t *testing.T) {
	cwd, home := t.TempDir(), t.TempDir()
	p := PlanInstall("x", []Agent{agent(t, "claude-code"), agent(t, "cursor"), agent(t, "windsurf"), agent(t, "claude-code")}, false, "", cwd, home)
	want := Plan{Canonical: filepath.Join(cwd, ".agents", "skills", "x"), Links: []Link{
		{Agent: "claude-code", Path: filepath.Join(cwd, ".claude", "skills", "x")},
		{Agent: "windsurf", Path: filepath.Join(cwd, ".windsurf", "skills", "x")},
	}}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("project plan %+v", p)
	}
	g := PlanInstall("x", []Agent{agent(t, "cursor"), agent(t, "codex")}, true, "", cwd, home)
	want = Plan{Canonical: filepath.Join(home, ".agents", "skills", "x"), Links: []Link{{Agent: "cursor", Path: filepath.Join(home, ".cursor", "skills", "x")}}}
	if !reflect.DeepEqual(g, want) {
		t.Fatalf("global plan %+v", g)
	}
	// pi reads the canonical directory in a project (no link) and ~/.pi/agent/skills globally.
	if p := PlanInstall("x", []Agent{agent(t, "pi")}, false, "", cwd, home); len(p.Links) != 0 {
		t.Fatalf("pi project plan %+v", p)
	}
	pg := PlanInstall("x", []Agent{agent(t, "pi")}, true, "", cwd, home)
	want = Plan{Canonical: filepath.Join(home, ".agents", "skills", "x"), Links: []Link{{Agent: "pi", Path: filepath.Join(home, ".pi", "agent", "skills", "x")}}}
	if !reflect.DeepEqual(pg, want) {
		t.Fatalf("pi global plan %+v", pg)
	}
	d := PlanInstall("x", []Agent{agent(t, "cursor")}, false, "out", cwd, home)
	if !reflect.DeepEqual(d, Plan{Canonical: filepath.Join(cwd, "out", "x")}) {
		t.Fatalf("dir plan %+v", d)
	}
	abs := filepath.Join(home, "abs")
	if d := PlanInstall("x", nil, true, abs, cwd, home); !reflect.DeepEqual(d, Plan{Canonical: filepath.Join(abs, "x")}) {
		t.Fatalf("absolute dir plan %+v", d)
	}
}

func TestCheckPath(t *testing.T) {
	for _, p := range []string{
		"../evil", "/abs", "a/../../b", "a//b", "./a", "", "a\x00b", `a\b`, MarkerName, "a/",
		"a\x1b]0;title\x07.md", "a\nb", "a\x7f", "a\u009b31m",
	} {
		if err := CheckPath(p); err == nil || err.Error() != `unsafe file path "`+p+`"` {
			t.Errorf("CheckPath(%q) = %v", p, err)
		}
	}
	if runtime.GOOS == "windows" {
		for _, p := range []string{"C:/x", "C:x", "nul"} {
			if err := CheckPath(p); err == nil {
				t.Errorf("CheckPath(%q) = nil on Windows", p)
			}
		}
	}
	for _, p := range []string{"a/b/c.png", "SKILL.md", "dir/.skills-registry.json"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v", p, err)
		}
	}
}

var skillFiles = map[string][]byte{
	"SKILL.md":       []byte("# x"),
	"scripts/run.sh": []byte("echo"),
	"img/a.bin":      {0, 255, 1},
}

func marker(version int) Marker {
	m := Marker{Server: "https://r.example", Slug: "x", Version: version, Files: map[string]string{}}
	for p, b := range skillFiles {
		m.Files[p] = sha(b)
	}
	return m
}

func TestWriteSkillDir(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "skills", "x")
	if err := WriteSkillDir(target, skillFiles, marker(1)); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(target, "img", "a.bin")); got != "\x00\xff\x01" {
		t.Fatalf("a.bin %q", got)
	}
	if m := ReadMarker(target); m == nil || !reflect.DeepEqual(*m, marker(1)) {
		t.Fatalf("marker %+v", m)
	}
	if ok, err := VerifyMarker(target, marker(1)); !ok || err != nil {
		t.Fatalf("verify %v %v", ok, err)
	}
	write(t, filepath.Join(target, "stale.txt"), "old")
	if err := WriteSkillDir(target, skillFiles, marker(2)); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(target, "stale.txt")) {
		t.Fatal("the old copy must be replaced")
	}
	if m := ReadMarker(target); m == nil || m.Version != 2 {
		t.Fatalf("marker %+v", m)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "skills"))
	if len(entries) != 1 || entries[0].Name() != "x" {
		t.Fatalf("leftovers %v", entries)
	}
}

// The marker's bytes are the TypeScript CLI's JSON.stringify(marker, null, 2) + "\n" (files
// sorted), without HTML escaping.
func TestWriteSkillDirMarkerBytes(t *testing.T) {
	target := filepath.Join(t.TempDir(), "x")
	m := Marker{Server: "https://r.example/<a&b>", Slug: "x", Version: 3, Files: map[string]string{"b.md": "22", "SKILL.md": "11"}}
	if err := WriteSkillDir(target, map[string][]byte{"SKILL.md": []byte("1"), "b.md": []byte("2")}, m); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"server\": \"https://r.example/<a&b>\",\n  \"slug\": \"x\",\n  \"version\": 3,\n  \"files\": {\n    \"SKILL.md\": \"11\",\n    \"b.md\": \"22\"\n  }\n}\n"
	if got := read(t, filepath.Join(target, MarkerName)); got != want {
		t.Fatalf("marker\n%s\nwant\n%s", got, want)
	}
}

func TestWriteSkillDirRefusesAnUnsafePathBeforeWriting(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "skills", "x")
	bad := map[string][]byte{"SKILL.md": []byte("# x"), "../evil": []byte("!")}
	if err := WriteSkillDir(target, bad, marker(1)); err == nil || !strings.Contains(err.Error(), "unsafe file path") {
		t.Fatalf("err %v", err)
	}
	if exists(filepath.Join(root, "skills")) {
		t.Fatal("nothing may be written")
	}
}

// A previous target that is a symlink is moved aside and removed as a link: what it points to
// stays.
func TestWriteSkillDirReplacesASymlinkWithoutFollowingIt(t *testing.T) {
	root := t.TempDir()
	elsewhere := filepath.Join(root, "elsewhere")
	write(t, filepath.Join(elsewhere, "keep.txt"), "mine")
	target := filepath.Join(root, "skills", "x")
	mkdir(t, filepath.Dir(target))
	if err := os.Symlink(elsewhere, target); err != nil {
		t.Fatal(err)
	}
	if err := WriteSkillDir(target, skillFiles, marker(1)); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(elsewhere, "keep.txt")) != "mine" {
		t.Fatal("the symlink's target must stay")
	}
	if st, _ := os.Lstat(target); !st.IsDir() {
		t.Fatal("target must be a directory")
	}
}

func TestReadAndVerifyMarker(t *testing.T) {
	target := filepath.Join(t.TempDir(), "x")
	if ReadMarker(target) != nil {
		t.Fatal("no marker: nil")
	}
	if err := WriteSkillDir(target, skillFiles, marker(1)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(target, "extra.txt"), "!")
	if ok, _ := VerifyMarker(target, marker(1)); ok {
		t.Fatal("an extra file must fail")
	}
	_ = WriteSkillDir(target, skillFiles, marker(1))
	write(t, filepath.Join(target, "SKILL.md"), "changed")
	if ok, _ := VerifyMarker(target, marker(1)); ok {
		t.Fatal("a modified file must fail")
	}
	_ = WriteSkillDir(target, map[string][]byte{"SKILL.md": []byte("# x")}, marker(1))
	if ok, _ := VerifyMarker(target, marker(1)); ok {
		t.Fatal("a missing file must fail")
	}
	_ = WriteSkillDir(target, skillFiles, marker(1))
	if err := os.Symlink(filepath.Join(target, "SKILL.md"), filepath.Join(target, "link.md")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyMarker(target, marker(1)); ok {
		t.Fatal("a symlink inside must fail")
	}
	if _, err := VerifyMarker(filepath.Join(target, "missing"), marker(1)); err == nil {
		t.Fatal("an unreadable directory is an error")
	}
	for _, bad := range []string{
		`{"slug": 1}`,
		`{"server":"s","slug":"x","version":0,"files":{}}`,
		`{"server":"s","slug":"x","version":1.5,"files":{}}`,
		`{"server":"s","slug":"x","version":1,"files":null}`,
		`{"server":"s","slug":"x","version":1,"files":{"a":null}}`,
		`{"server":"s","slug":"x","version":1,"files":{"a":1}}`,
		`{"Server":"s","slug":"x","version":1,"files":{}}`,
		`{"server":"s","slug":"x","version":1}`,
		`[]`,
		`not json`,
	} {
		write(t, filepath.Join(target, MarkerName), bad)
		if m := ReadMarker(target); m != nil {
			t.Errorf("ReadMarker(%s) = %+v", bad, m)
		}
	}
	write(t, filepath.Join(target, MarkerName), `{"server":"s","slug":"x","version":2.0,"files":{"a":"b"},"extra":true}`)
	if m := ReadMarker(target); m == nil || !reflect.DeepEqual(*m, Marker{Server: "s", Slug: "x", Version: 2, Files: map[string]string{"a": "b"}}) {
		t.Fatalf("valid marker %+v", m)
	}
	// A marker that is a symlink is not read.
	other := filepath.Join(t.TempDir(), "m.json")
	write(t, other, `{"server":"s","slug":"x","version":2,"files":{}}`)
	_ = os.Remove(filepath.Join(target, MarkerName))
	if err := os.Symlink(other, filepath.Join(target, MarkerName)); err != nil {
		t.Fatal(err)
	}
	if m := ReadMarker(target); m != nil {
		t.Fatalf("a symlinked marker must not be read: %+v", m)
	}
}

func TestInspectDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "x")
	if s, m, err := InspectDir(dir, "x", ""); s != Absent || m != nil || err != nil {
		t.Fatalf("absent: %v %v %v", s, m, err)
	}
	if err := WriteSkillDir(dir, skillFiles, marker(1)); err != nil {
		t.Fatal(err)
	}
	if s, m, _ := InspectDir(dir, "x", ""); s != Ours || m == nil || m.Version != 1 {
		t.Fatalf("ours: %v %v", s, m)
	}
	if s, _, _ := InspectDir(dir, "x", "https://r.example"); s != Ours {
		t.Fatalf("same server: %v", s)
	}
	if s, _, _ := InspectDir(dir, "x", "https://other.example"); s != Foreign {
		t.Fatalf("other server: %v", s)
	}
	if s, _, _ := InspectDir(dir, "y", ""); s != Foreign {
		t.Fatalf("other slug: %v", s)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if s, _, _ := InspectDir(link, "x", ""); s != Foreign {
		t.Fatalf("a symlink is not followed: %v", s)
	}
	write(t, filepath.Join(root, "file"), "f")
	if s, _, _ := InspectDir(filepath.Join(root, "file"), "x", ""); s != Foreign {
		t.Fatalf("a file: %v", s)
	}
	mkdir(t, filepath.Join(root, "bare"))
	if s, _, _ := InspectDir(filepath.Join(root, "bare"), "x", ""); s != Foreign {
		t.Fatalf("no marker: %v", s)
	}
}

func TestLinkOrCopy(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	write(t, filepath.Join(canonical, "SKILL.md"), "# x")
	link := filepath.Join(cwd, ".claude", "skills", "x")
	if made, err := LinkOrCopy(canonical, link, false); made != "link" || err != nil {
		t.Fatalf("link: %q %v", made, err)
	}
	if target, _ := os.Readlink(link); target != filepath.FromSlash("../../.agents/skills/x") {
		t.Fatalf("readlink %q", target)
	}
	cp := filepath.Join(cwd, ".roo", "skills", "x")
	if made, err := LinkOrCopy(canonical, cp, true); made != "copy" || err != nil {
		t.Fatalf("copy: %q %v", made, err)
	}
	if st, _ := os.Lstat(cp); !st.IsDir() || read(t, filepath.Join(cp, "SKILL.md")) != "# x" {
		t.Fatal("copy must be a directory with the files")
	}
}

func TestLinkThroughASymlinkedAgentDirectory(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	write(t, filepath.Join(canonical, "SKILL.md"), "# x")
	deep := filepath.Join(cwd, "deep", "a", "b", "skills")
	mkdir(t, deep)
	mkdir(t, filepath.Join(cwd, ".claude"))
	if err := os.Symlink(deep, filepath.Join(cwd, ".claude", "skills")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cwd, ".claude", "skills", "x")
	if made, err := LinkOrCopy(canonical, link, false); made != "link" || err != nil {
		t.Fatalf("link: %q %v", made, err)
	}
	if read(t, filepath.Join(link, "SKILL.md")) != "# x" {
		t.Fatal("the link must resolve to canonical")
	}
	if s, err := InspectLink(link, canonical, "x", ""); s != LinkSymlink || err != nil {
		t.Fatalf("inspect %v %v", s, err)
	}
}

func TestInspectLink(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	if err := WriteSkillDir(canonical, skillFiles, marker(1)); err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(cwd, ".claude", "skills")
	mkdir(t, filepath.Join(cwd, "other"))
	mkdir(t, skills)
	if s, _ := InspectLink(filepath.Join(skills, "none"), canonical, "x", ""); s != LinkAbsent {
		t.Fatalf("absent: %v", s)
	}
	_ = os.Symlink(filepath.FromSlash("../../other"), filepath.Join(skills, "x"))
	_ = os.Symlink(filepath.FromSlash("../../missing"), filepath.Join(skills, "y"))
	if s, _ := InspectLink(filepath.Join(skills, "x"), canonical, "x", ""); s != LinkForeign {
		t.Fatalf("elsewhere: %v", s)
	}
	if s, _ := InspectLink(filepath.Join(skills, "y"), canonical, "x", ""); s != LinkForeign {
		t.Fatalf("dangling: %v", s)
	}
	cp := filepath.Join(cwd, ".roo", "skills", "x")
	if _, err := LinkOrCopy(canonical, cp, true); err != nil {
		t.Fatal(err)
	}
	if s, _ := InspectLink(cp, canonical, "x", "https://r.example"); s != LinkCopy {
		t.Fatalf("copy: %v", s)
	}
	write(t, filepath.Join(cp, "SKILL.md"), "mine")
	if s, _ := InspectLink(cp, canonical, "x", ""); s != LinkForeign {
		t.Fatalf("modified copy: %v", s)
	}
}

func failSymlink(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	symlink = func(string, string) error { calls++; return err }
	t.Cleanup(func() { symlink = os.Symlink })
	return &calls
}

// A denied symlink falls back to an independent copy; any other error fails with nothing made.
func TestLinkOrCopyWhenASymlinkCannotBeMade(t *testing.T) {
	for _, denied := range []error{&fs.PathError{Op: "symlink", Path: "x", Err: fs.ErrPermission}, os.ErrPermission} {
		cwd := t.TempDir()
		canonical := filepath.Join(cwd, ".agents", "skills", "x")
		write(t, filepath.Join(canonical, "SKILL.md"), "# x")
		calls := failSymlink(t, denied)
		link := filepath.Join(cwd, ".claude", "skills", "x")
		if made, err := LinkOrCopy(canonical, link, false); made != "copy" || err != nil {
			t.Fatalf("%v: %q %v", denied, made, err)
		}
		if *calls != 1 || read(t, filepath.Join(link, "SKILL.md")) != "# x" {
			t.Fatalf("calls %d", *calls)
		}
	}
	for _, other := range []error{fs.ErrExist, fs.ErrNotExist} {
		cwd := t.TempDir()
		canonical := filepath.Join(cwd, ".agents", "skills", "x")
		write(t, filepath.Join(canonical, "SKILL.md"), "# x")
		failSymlink(t, other)
		link := filepath.Join(cwd, ".claude", "skills", "x")
		if _, err := LinkOrCopy(canonical, link, false); !errors.Is(err, other) {
			t.Fatalf("err %v, want %v", err, other)
		}
		if exists(link) {
			t.Fatal("nothing may be copied")
		}
	}
}

// The symlink is relative between real paths, on every OS.
func TestLinkOrCopyMakesARelativeSymlink(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	write(t, filepath.Join(canonical, "SKILL.md"), "# x")
	var gotOld, gotNew string
	symlink = func(o, n string) error { gotOld, gotNew = o, n; return nil }
	t.Cleanup(func() { symlink = os.Symlink })
	link := filepath.Join(cwd, ".claude", "skills", "x")
	if made, err := LinkOrCopy(canonical, link, false); made != "link" || err != nil {
		t.Fatalf("%q %v", made, err)
	}
	if gotOld != filepath.FromSlash("../../.agents/skills/x") || gotNew != link {
		t.Fatalf("symlink(%q, %q)", gotOld, gotNew)
	}
}

// Filesystem failures are returned, with nothing left behind.
func TestWriteAndLinkFailures(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "file"), "f")
	if err := WriteSkillDir(filepath.Join(root, "file", "x"), skillFiles, marker(1)); err == nil {
		t.Fatal("a parent that is a file must fail")
	}
	if _, err := LinkOrCopy(filepath.Join(root, "missing"), filepath.Join(root, "l", "x"), false); err == nil {
		t.Fatal("a missing canonical copy must fail")
	}
	if _, err := LinkOrCopy(filepath.Join(root, "missing"), filepath.Join(root, "c", "x"), true); err == nil {
		t.Fatal("copying a missing canonical copy must fail")
	}
	if _, err := LinkOrCopy(root, filepath.Join(root, "file", "x"), false); err == nil {
		t.Fatal("a link under a file must fail")
	}
}

func TestSharesDir(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	link := filepath.Join(cwd, ".claude", "skills", "x")
	mkdir(t, filepath.Join(cwd, ".claude"))
	if err := os.Symlink(filepath.FromSlash("../.agents/skills"), filepath.Join(cwd, ".claude", "skills")); err != nil {
		t.Fatal(err)
	}
	if SharesDir(link, canonical) {
		t.Fatal("a dangling skills directory shares nothing yet")
	}
	mkdir(t, filepath.Dir(canonical))
	if !SharesDir(link, canonical) {
		t.Fatal("the symlinked skills directory is the canonical one")
	}
	if SharesDir(filepath.Join(cwd, ".roo", "skills", "x"), canonical) {
		t.Fatal("another directory")
	}
}

// A symlink that cannot be made for a reason other than a refusal reads plainly.
func TestLinkOrCopyExistingPath(t *testing.T) {
	cwd := t.TempDir()
	canonical := filepath.Join(cwd, ".agents", "skills", "x")
	write(t, filepath.Join(canonical, "SKILL.md"), "# x")
	link := filepath.Join(cwd, ".claude", "skills", "x")
	write(t, link, "a file")
	_, err := LinkOrCopy(canonical, link, false)
	if err == nil || err.Error() != "cannot create a symlink at "+link+": file exists" || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err %v", err)
	}
}

// The previous copy that cannot be removed after the rename is reported as left over, the new
// copy in place.
func TestWriteSkillDirLeftover(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes read-only directories")
	}
	target := filepath.Join(t.TempDir(), "x")
	ro := filepath.Join(target, "ro")
	write(t, filepath.Join(ro, "f"), "f")
	_ = os.Chmod(ro, 0o500) //nolint:gosec // G302: a read-only test directory
	var left *LeftoverError
	err := WriteSkillDir(target, skillFiles, marker(1))
	if !errors.As(err, &left) || !strings.HasPrefix(left.Path, filepath.Join(filepath.Dir(target), ".x.")) || !strings.HasSuffix(left.Path, ".tmp.old") {
		t.Fatalf("err %v", err)
	}
	_ = os.Chmod(filepath.Join(left.Path, "ro"), 0o700) //nolint:gosec // G302: test cleanup
	if ok, _ := VerifyMarker(target, marker(1)); !ok {
		t.Fatal("the new copy must be in place")
	}
}
