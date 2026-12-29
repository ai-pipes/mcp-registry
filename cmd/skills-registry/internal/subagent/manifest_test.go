package subagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

const testServer = "https://s.example"

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func entryFor(text string) Entry {
	return Entry{Server: testServer, Version: 2, SHA256: hashOf(text), MCPServer: "skills"}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // G304: a test file under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	return out
}

func TestTargetDir(t *testing.T) {
	claude, opencode, codex, cursor := Targets[0], Targets[1], Targets[2], Targets[3]
	if claude.ID != "claude-code" || opencode.ID != "opencode" || codex.ID != "codex" || cursor.ID != "cursor" || len(Targets) != 4 {
		t.Fatalf("targets %+v", Targets)
	}
	for _, c := range []struct {
		t      Target
		global bool
		want   string
	}{
		{claude, false, filepath.Join("/w", ".claude", "agents")},
		{claude, true, filepath.Join("/h", ".claude", "agents")},
		{opencode, false, filepath.Join("/w", ".opencode", "agents")},
		{opencode, true, filepath.Join("/h", ".config", "opencode", "agents")},
		{codex, false, filepath.Join("/w", ".codex", "agents")},
		{codex, true, filepath.Join("/h", ".codex", "agents")},
		{cursor, false, filepath.Join("/w", ".cursor", "agents")},
		{cursor, true, filepath.Join("/h", ".cursor", "agents")},
	} {
		if got := c.t.Dir("/w", "/h", c.global); got != c.want {
			t.Errorf("%s global=%v: %s", c.t.ID, c.global, got)
		}
	}
}

func TestCheckMCPServer(t *testing.T) {
	if err := CheckMCPServer("my_server-1"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a b", "", "a.b", "a__b/c"} {
		err := CheckMCPServer(bad)
		var ue *usage.Error
		if !errors.As(err, &ue) || ue.Msg != `invalid --mcp-server "`+bad+`"` {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestManifestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "x", "agents")
	m, err := ReadManifest(dir)
	if err != nil || m.Subagents == nil || len(m.Subagents) != 0 {
		t.Fatalf("missing = %+v, %v", m, err)
	}
	if err := WriteManifest(dir, Manifest{}); err != nil {
		t.Fatal(err)
	}
	if b := readFile(t, filepath.Join(dir, ManifestName)); b != "{\n  \"subagents\": {}\n}\n" {
		t.Fatalf("empty manifest %q", b)
	}
	e := entryFor("t")
	e.Tools = []string{"Read"}
	want := Manifest{Subagents: map[string]Entry{"a": e, "b": entryFor("u")}}
	if err := WriteManifest(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadManifest(dir)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v, %v", got, err)
	}
	if n := names(t, dir); !slices.Equal(n, []string{ManifestName}) {
		t.Fatalf("files %v", n)
	}
}

// TestWriteManifestBytes: the TypeScript CLI's JSON.stringify(m, null, 2) + "\n", no HTML escaping.
func TestWriteManifestBytes(t *testing.T) {
	dir := t.TempDir()
	m := Manifest{Subagents: map[string]Entry{"devops": {Server: "https://r.example/<a>&b", Version: 1, SHA256: "ab", MCPServer: "skills", Tools: []string{"Read", "mcp__s__get_skill"}}}}
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	b := readFile(t, filepath.Join(dir, ManifestName))
	want := "{\n  \"subagents\": {\n    \"devops\": {\n      \"server\": \"https://r.example/<a>&b\",\n      \"version\": 1,\n      \"sha256\": \"ab\",\n" +
		"      \"mcpServer\": \"skills\",\n      \"tools\": [\n        \"Read\",\n        \"mcp__s__get_skill\"\n      ]\n    }\n  }\n}\n"
	if b != want {
		t.Fatalf("got\n%s\nwant\n%s", b, want)
	}
}

// TestReadsAManifestWrittenByTheTypeScriptCLI (Review Focus 1).
func TestReadsAManifestWrittenByTheTypeScriptCLI(t *testing.T) {
	const text = "---\nname: devops\ndescription: x\n---\nbody\n"
	sha := hashOf(text)
	dir := filepath.Join(t.TempDir(), ".claude", "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ts := "{\n  \"subagents\": {\n    \"devops\": {\n      \"server\": \"https://r.example\",\n      \"version\": 1,\n      \"sha256\": \"" + sha +
		"\",\n      \"mcpServer\": \"skills\",\n      \"tools\": null\n    }\n  }\n}\n"
	if err := os.WriteFile(filepath.Join(dir, ManifestName), []byte(ts), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := Entry{Server: "https://r.example", Version: 1, SHA256: sha, MCPServer: "skills"}
	if got, ok := m.Subagents["devops"]; !ok || !reflect.DeepEqual(got, want) || got.Tools != nil || len(m.Subagents) != 1 {
		t.Fatalf("manifest %+v", m)
	}
	if err := os.WriteFile(filepath.Join(dir, "devops.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	state, e, err := Inspect(dir, "devops", ".md", "https://r.example", m)
	if err != nil || state != Ours || !reflect.DeepEqual(e, want) {
		t.Fatalf("Inspect = %v, %+v, %v", state, e, err)
	}
	// Written back, the bytes are the TypeScript CLI's.
	if err := WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if b := readFile(t, filepath.Join(dir, ManifestName)); b != ts {
		t.Fatalf("rewritten %q", b)
	}
}

func TestReadManifestRefusesAnInvalidFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ManifestName)
	for _, bad := range []string{
		`{`,
		`[]`,
		`null`,
		`{}`,
		`{"subagents":null}`,
		`{"subagents":[]}`,
		`{"subagents":{"a":null}}`,
		`{"subagents":{"a":{"server":"s","version":1,"sha256":"x","mcpServer":"m"}}}`,
		`{"subagents":{"a":{"server":"s","version":0,"sha256":"x","mcpServer":"m","tools":null}}}`,
		`{"subagents":{"a":{"server":"s","version":1.5,"sha256":"x","mcpServer":"m","tools":null}}}`,
		`{"subagents":{"a":{"server":"s","version":"1","sha256":"x","mcpServer":"m","tools":null}}}`,
		`{"subagents":{"a":{"server":null,"version":1,"sha256":"x","mcpServer":"m","tools":null}}}`,
		`{"subagents":{"a":{"server":"s","version":1,"sha256":"x","mcpServer":"m","tools":[1]}}}`,
		`{"subagents":{"a":{"Server":"s","version":1,"sha256":"x","mcpServer":"m","tools":null}}}`,
	} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadManifest(dir); err == nil || err.Error() != "invalid "+path+"; fix or delete it" {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"subagents":{},"extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadManifest(dir); err != nil || m.Subagents == nil || len(m.Subagents) != 0 {
		t.Fatalf("extra key: %+v, %v", m, err)
	}
	extra := `{"subagents":{"a":{"server":"s","version":1,"sha256":"x","mcpServer":"m","tools":["Read"],"note":true}}}`
	if err := os.WriteFile(path, []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadManifest(dir); err != nil || !reflect.DeepEqual(m.Subagents["a"], Entry{Server: "s", Version: 1, SHA256: "x", MCPServer: "m", Tools: []string{"Read"}}) {
		t.Fatalf("extra entry key: %+v, %v", m, err)
	}
}

func TestReadManifestReportsAnUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ManifestName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManifest(dir); err == nil {
		t.Fatal("a directory in place of the manifest must be an error")
	}
}

// put is Install without a care for the record.
func put(dir, slug, text string) error {
	_, err := Install(dir, slug, ".md", text, Manifest{Subagents: map[string]Entry{}}, Entry{Tools: []string{}})
	return err
}

func TestInstallWritesTheFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "agents")
	if err := put(dir, "devops", "hello"); err != nil {
		t.Fatal(err)
	}
	if b := readFile(t, filepath.Join(dir, "devops.md")); b != "hello" {
		t.Fatalf("content %q", b)
	}
	if st, _ := os.Stat(filepath.Join(dir, "devops.md")); st.Mode().Perm()&0o600 != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if err := put(dir, "devops", "again"); err != nil {
		t.Fatal(err)
	}
	if n := names(t, dir); !slices.Equal(n, []string{ManifestName, "devops.md"}) {
		t.Fatalf("files %v", n)
	}
	err := put(dir, "../evil", "x")
	var ue *usage.Error
	if !errors.As(err, &ue) || ue.Msg != `invalid subagent slug "../evil"` {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallFailsWithoutLeavingATemporaryFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "devops.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devops.md", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := put(dir, "devops", "x"); err == nil {
		t.Fatal("renaming over a non-empty directory must fail")
	}
	if n := names(t, dir); !slices.Equal(n, []string{"devops.md"}) {
		t.Fatalf("files %v", n)
	}
	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := put(filepath.Join(blocked, "agents"), "devops", "x"); err == nil {
		t.Fatal("a directory under a file must fail")
	}
}

func setupInspect(t *testing.T, text string, e *Entry) (string, Manifest) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devops.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	m := Manifest{Subagents: map[string]Entry{}}
	if e != nil {
		m.Subagents["devops"] = *e
	}
	return dir, m
}

func TestInspect(t *testing.T) {
	if s, _, err := Inspect(t.TempDir(), "devops", ".md", testServer, Manifest{}); err != nil || s != Absent {
		t.Fatalf("absent: %v, %v", s, err)
	}
	e := entryFor("body")
	dir, m := setupInspect(t, "body", &e)
	if s, got, err := Inspect(dir, "devops", ".md", testServer, m); err != nil || s != Ours || !reflect.DeepEqual(got, e) {
		t.Fatalf("ours: %v, %+v, %v", s, got, err)
	}
	for name, c := range map[string]struct {
		text, server string
		e            *Entry
	}{
		"edited":         {"body edited", testServer, &e},
		"unrecorded":     {"body", testServer, nil},
		"another server": {"body", "https://other", &e},
	} {
		dir, m := setupInspect(t, c.text, c.e)
		if s, _, err := Inspect(dir, "devops", ".md", c.server, m); err != nil || s != Foreign {
			t.Errorf("%s: %v, %v", name, s, err)
		}
	}
}

func TestInspectDoesNotFollowASymlink(t *testing.T) {
	e := entryFor("body")
	dir, m := setupInspect(t, "body", &e)
	if err := os.Rename(filepath.Join(dir, "devops.md"), filepath.Join(dir, "real.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.md", filepath.Join(dir, "devops.md")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if s, _, err := Inspect(dir, "devops", ".md", testServer, m); err != nil || s != Foreign {
		t.Fatalf("symlink: %v, %v", s, err)
	}
}

func TestInspectRefusesAnInvalidSlug(t *testing.T) {
	_, _, err := Inspect(t.TempDir(), "../x", ".md", testServer, Manifest{})
	var ue *usage.Error
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, `invalid subagent slug "../x"`) {
		t.Fatalf("err = %v", err)
	}
}

// TestInstallWritesBothOrNeither: a file without its record would look like the user's own.
func TestInstallWritesBothOrNeither(t *testing.T) {
	recorded := Entry{Server: "s", Version: 1, SHA256: "x", MCPServer: "m"}
	newer := Entry{Server: "s", Version: 2, SHA256: "y", MCPServer: "m"}
	link := hardLink
	t.Cleanup(func() { hardLink = link })
	for name, before := range map[string]func(t *testing.T, p string){
		"no file": func(*testing.T, string) {},
		"a file": func(t *testing.T, p string) {
			if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"a file nobody can read": func(t *testing.T, p string) {
			if runtime.GOOS == "windows" {
				t.Skip("no such modes there")
			}
			if err := os.WriteFile(p, []byte("old"), 0); err != nil {
				t.Fatal(err)
			}
		},
		"a link": func(t *testing.T, p string) {
			if err := os.Symlink("elsewhere", p); err != nil {
				t.Skip("no symlinks here:", err)
			}
		},
	} {
		test := func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "a.md")
			before(t, p)
			// A directory with something in it cannot be replaced by the manifest.
			if err := os.MkdirAll(filepath.Join(dir, ManifestName, "x"), 0o750); err != nil {
				t.Fatal(err)
			}
			was := describe(t, p)
			m := Manifest{Subagents: map[string]Entry{"a": recorded}}
			if _, err := Install(dir, "a", ".md", "new", m, newer); err == nil {
				t.Fatal("no error")
			}
			if got := describe(t, p); got != was {
				t.Errorf("the file is %s, was %s", got, was)
			}
			noneLeft(t, dir)
			if m.Subagents["a"].Version != 1 {
				t.Errorf("recorded %+v", m.Subagents["a"])
			}
			delete(m.Subagents, "a")
			if _, err := Install(dir, "a", ".md", "new", m, newer); err == nil || len(m.Subagents) != 0 {
				t.Errorf("%v, recorded %+v", err, m.Subagents)
			}

			if err := os.RemoveAll(filepath.Join(dir, ManifestName)); err != nil {
				t.Fatal(err)
			}
			if _, err := Install(dir, "a", ".md", "new", m, newer); err != nil {
				t.Fatal(err)
			}
			read, err := ReadManifest(dir)
			if err != nil || read.Subagents["a"].Version != 2 || !strings.HasSuffix(describe(t, p), " new") {
				t.Errorf("%v, %+v, %s", err, read, describe(t, p))
			}
			noneLeft(t, dir)
		}
		hardLink = link
		t.Run(name, test)
		hardLink = func(string, string) error { return errors.ErrUnsupported }
		t.Run(name+", no links", test)
	}
}

// describe is what is at p: its mode, and its text or target.
func describe(t *testing.T, p string) string {
	t.Helper()
	st, err := os.Lstat(p)
	if err != nil {
		return "nothing"
	}
	if st.Mode()&os.ModeSymlink != 0 {
		to, err := os.Readlink(p)
		if err != nil {
			t.Fatal(err)
		}
		return "a link to " + to
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a test file under t.TempDir
	if err != nil {
		return st.Mode().String() + " unreadable"
	}
	return st.Mode().String() + " " + string(b)
}

// noneLeft checks that dir has no temporary files or directories of ours.
func noneLeft(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// TestKeep: until the new file replaces it, the old one is at its path and under a name that no agent
// loads, where a killed run may leave it.
func TestKeep(t *testing.T) {
	link := hardLink
	t.Cleanup(func() { hardLink = link })
	for name, ext := range map[string]string{"a file": ".md", "of Codex": ".toml", "a link": ".md", "no links": ".md"} {
		t.Run(name, func(t *testing.T) {
			hardLink = link
			if name == "no links" {
				hardLink = func(string, string) error { return errors.ErrUnsupported }
			}
			p := filepath.Join(t.TempDir(), "a"+ext)
			if name == "a link" {
				if err := os.Symlink("elsewhere", p); err != nil {
					t.Skip("no symlinks here:", err)
				}
			} else if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			was := describe(t, p)
			k, err := keep(p)
			if err != nil {
				t.Fatal(err)
			}
			if there := describe(t, p) == was; there == (name == "no links") {
				t.Errorf("at its path: %v", there)
			}
			if filepath.Dir(k.name) != filepath.Dir(p) || filepath.Ext(k.name) != ".tmp" || describe(t, k.name) != was {
				t.Errorf("kept as %s: %s", k.name, describe(t, k.name))
			}
			// Nothing was put there: the old one is back, or still there.
			if err := k.back(); err != nil || describe(t, p) != was {
				t.Errorf("%v, now %s", err, describe(t, p))
			}
			noneLeft(t, filepath.Dir(p))
		})
	}
}

// TestBackLeavesWhatAnotherProcessWrote: only our own file is taken away again.
func TestBackLeavesWhatAnotherProcessWrote(t *testing.T) {
	for _, before := range []string{"", "old"} {
		p := filepath.Join(t.TempDir(), "a.md")
		if before != "" {
			if err := os.WriteFile(p, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		k, err := keep(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"ours", "theirs"} {
			tmp, st, err := kit.WriteTemp(p, []byte(text))
			if err != nil {
				t.Fatal(err)
			}
			if text == "ours" {
				k.ours = st
			}
			if err := os.Rename(tmp, p); err != nil {
				t.Fatal(err)
			}
		}
		if err := k.back(); err != nil || readFile(t, p) != "theirs" {
			t.Errorf("before %q: %v, now %s", before, err, describe(t, p))
		}
		noneLeft(t, filepath.Dir(p))
	}
}

func TestDropNamesWhatItCannotDelete(t *testing.T) {
	name := filepath.Join(t.TempDir(), "x.tmp")
	if err := os.MkdirAll(filepath.Join(name, "y"), 0o750); err != nil {
		t.Fatal(err)
	}
	k := kept{name: name}
	if left := k.drop(); left != name {
		t.Errorf("left %q", left)
	}
}

func TestInstallLeavesADirectoryAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a.md", "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	m := Manifest{Subagents: map[string]Entry{}}
	if _, err := Install(dir, "a", ".md", "new", m, Entry{}); err == nil || len(m.Subagents) != 0 {
		t.Fatalf("%v, recorded %+v", err, m.Subagents)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md", "x")); err != nil {
		t.Error(err)
	}
	noneLeft(t, dir)
}
