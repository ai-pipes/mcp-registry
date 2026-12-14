package cli

import (
	"bytes"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/install"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
)

// skillRegistry is a fake registry's state for skill x: published versions (the highest is
// current; none = never published), the status, a hook run inside each file request, and file
// contents served in place of the published ones (a corrupted download).
type skillRegistry struct {
	slug     string
	versions map[int]files
	status   string
	onFile   func()
	served   map[string]string
	// unnumbered are versions served with a null number (not published).
	unnumbered map[int]bool
}

func versionView(t *testing.T, n int, content files) map[string]any {
	v := clitest.FixtureList(t, "VersionView.list.history")[0]
	list := []map[string]any{}
	for _, p := range slices.Sorted(maps.Keys(content)) {
		list = append(list, map[string]any{"path": p, "size": len(content[p]), "binary": false, "sha256": kit.SHA256Hex([]byte(content[p]))})
	}
	v["number"], v["files"], v["name"] = n, list, "x"
	return v
}

func (s skillRegistry) handler(t *testing.T) http.HandlerFunc {
	slug := s.slug
	if slug == "" {
		slug = "x"
	}
	base := "/api/artifacts/skill/" + slug
	return func(w http.ResponseWriter, r *http.Request) {
		cur := 0
		for n := range s.versions {
			cur = max(cur, n)
		}
		switch {
		case r.URL.Path == base:
			if s.versions == nil {
				clitest.Fail(w, 404, "not_found", "no such skill")
				return
			}
			v := clitest.Fixture(t, "ArtifactView.skill")
			v["slug"], v["name"], v["status"], v["source"], v["entry"] = slug, slug, "active", nil, nil
			if s.status != "" {
				v["status"] = s.status
			}
			v["current"], v["version"] = nil, nil
			if cur > 0 {
				v["current"], v["version"] = versionView(t, cur, s.versions[cur]), cur
			}
			clitest.JSON(w, 200, v)
		case strings.HasPrefix(r.URL.Path, base+"/versions/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, base+"/versions/"))
			content, ok := s.versions[n]
			if !ok {
				clitest.Fail(w, 404, "not_found", "no such version")
				return
			}
			v := versionView(t, n, content)
			if s.unnumbered[n] {
				v["number"] = nil
			}
			clitest.JSON(w, 200, v)
		case r.URL.Path == base+"/file":
			if s.onFile != nil {
				s.onFile()
			}
			q, _ := url.ParseQuery(r.URL.RawQuery)
			n, _ := strconv.Atoi(q.Get("version"))
			b, ok := s.versions[n][q.Get("path")]
			if c, bad := s.served[q.Get("path")]; bad {
				b = c
			}
			if !ok {
				clitest.Fail(w, 404, "not_found", "no such file")
				return
			}
			_, _ = w.Write([]byte(b))
		default:
			clitest.Fail(w, 404, "not_found", "no route")
		}
	}
}

func installEnv(t *testing.T, s skillRegistry) (env *Env, reg *clitest.Registry, stdout, stderr *bytes.Buffer) {
	t.Helper()
	env, stdout, stderr = newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://r.example/", "SKILLS_REGISTRY_TOKEN": "sk_t"})
	return env, withRegistry(t, env, s.handler(t)), stdout, stderr
}

var (
	skillV1 = files{"SKILL.md": "# x v1", "scripts/run.sh": "echo", "img/a.bin": "\x00\xff"}
	skillV2 = files{"SKILL.md": "# x v2"}
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // G304: a test file under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func present(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func canonicalOf(root string) string { return filepath.Join(root, ".agents", "skills", "x") }

func fileRequests(reg *clitest.Registry) []clitest.Request {
	var out []clitest.Request
	for _, r := range reg.Requests() {
		if strings.HasSuffix(r.Path, "/file") {
			out = append(out, r)
		}
	}
	return out
}

func TestInstallIntoTheProject(t *testing.T) {
	env, reg, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	dir := canonicalOf(env.Cwd)
	link := filepath.Join(env.Cwd, ".claude", "skills", "x")
	if readFile(t, filepath.Join(dir, "scripts", "run.sh")) != "echo" || readFile(t, filepath.Join(dir, "img", "a.bin")) != "\x00\xff" {
		t.Fatal("files not written")
	}
	if target, _ := os.Readlink(link); target != filepath.FromSlash("../../.agents/skills/x") {
		t.Fatalf("readlink %q", target)
	}
	want := "{\n  \"server\": \"https://r.example\",\n  \"slug\": \"x\",\n  \"version\": 1,\n  \"files\": {\n" +
		"    \"SKILL.md\": \"" + kit.SHA256Hex([]byte("# x v1")) + "\",\n" +
		"    \"img/a.bin\": \"" + kit.SHA256Hex([]byte("\x00\xff")) + "\",\n" +
		"    \"scripts/run.sh\": \"" + kit.SHA256Hex([]byte("echo")) + "\"\n  }\n}\n"
	if got := readFile(t, filepath.Join(dir, install.MarkerName)); got != want {
		t.Fatalf("marker\n%s\nwant\n%s", got, want)
	}
	if got := stdout.String(); got != "installed x v1 → "+dir+"\n  linked claude-code: "+link+"\n" {
		t.Fatalf("stdout %q", got)
	}
	var queries []string
	for _, r := range fileRequests(reg) {
		queries = append(queries, r.RawQuery)
	}
	slices.Sort(queries)
	if want := []string{"path=SKILL.md&version=1", "path=img%2Fa.bin&version=1", "path=scripts%2Frun.sh&version=1"}; !slices.Equal(queries, want) {
		t.Fatalf("file requests %q", queries)
	}
}

func TestInstallGlobalAndDetectedAgents(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if err := os.MkdirAll(filepath.Join(env.Home, ".cursor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := run(env, "install", "x"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !present(canonicalOf(env.Cwd)) || present(filepath.Join(env.Cwd, ".cursor")) {
		t.Fatal("project install: canonical only (cursor shares .agents/skills)")
	}
	if code := run(env, "install", "x", "-g"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if target, _ := os.Readlink(filepath.Join(env.Home, ".cursor", "skills", "x")); !present(canonicalOf(env.Home)) || target != filepath.FromSlash("../../.agents/skills/x") {
		t.Fatalf("global link %q", target)
	}
}

func TestInstallIntoADir(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x", "--dir", "out", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !present(filepath.Join(env.Cwd, "out", "x", "SKILL.md")) || present(filepath.Join(env.Cwd, ".agents")) || present(filepath.Join(env.Cwd, ".claude")) {
		t.Fatal("--dir installs only into <dir>/<slug>")
	}
	if stdout.String() != "installed x v1 → "+filepath.Join(env.Cwd, "out", "x")+"\n" {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestInstallSameVersionThenNewVersion(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1, 2: skillV2}})
	if code := run(env, "install", "x@1", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	stdout.Reset()
	if code := run(env, "install", "x@1", "-a", "claude-code"); code != 0 || stdout.String() != "x v1 is already installed\n" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	if code := run(env, "install", "x", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if m := install.ReadMarker(canonicalOf(env.Cwd)); m == nil || m.Version != 2 {
		t.Fatalf("marker %+v", m)
	}
	if present(filepath.Join(canonicalOf(env.Cwd), "scripts")) || readFile(t, filepath.Join(env.Cwd, ".claude", "skills", "x", "SKILL.md")) != "# x v2" {
		t.Fatal("v2 must replace v1")
	}
}

func TestInstallPinnedVersion(t *testing.T) {
	env, reg, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1, 2: skillV2, 3: skillV1}})
	if code := run(env, "install", "x@2"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	reqs := reg.Requests()
	if reqs[0].Path != "/api/artifacts/skill/x/versions/2" {
		t.Fatalf("first request %+v", reqs[0])
	}
	for _, r := range fileRequests(reg) {
		if q, _ := url.ParseQuery(r.RawQuery); q.Get("version") != "2" {
			t.Fatalf("file request %+v", r)
		}
	}
	if m := install.ReadMarker(canonicalOf(env.Cwd)); m == nil || m.Version != 2 {
		t.Fatalf("marker %+v", m)
	}
	for _, arg := range []string{"x@0", "x@x", "x@", "x@01", "x@1234567890"} {
		stderr.Reset()
		if code := run(env, "install", arg); code != 2 || !strings.HasPrefix(stderr.String(), `error: invalid version in "`+arg+`"`) {
			t.Fatalf("%s: exit %d, stderr %q", arg, code, stderr)
		}
	}
}

func TestInstallDownloadsAtMostEight(t *testing.T) {
	content := files{"SKILL.md": "# x"}
	for i := range 20 {
		content["f"+strconv.Itoa(i)+".txt"] = "file " + strconv.Itoa(i)
	}
	var mu sync.Mutex
	running, peak := 0, 0
	s := skillRegistry{versions: map[int]files{1: content}, onFile: func() {
		mu.Lock()
		running++
		peak = max(peak, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
	}}
	env, reg, _, stderr := installEnv(t, s)
	if code := run(env, "install", "x", "--dir", "out"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if peak > 8 || peak < 2 {
		t.Fatalf("peak %d downloads in flight", peak)
	}
	if len(fileRequests(reg)) != 21 || readFile(t, filepath.Join(env.Cwd, "out", "x", "f19.txt")) != "file 19" {
		t.Fatal("every file must be downloaded and written")
	}
}

func TestInstallConflictsAndForce(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1, 2: skillV2}})
	if code := run(env, "install", "x@1"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	file := filepath.Join(canonicalOf(env.Cwd), "SKILL.md")
	if err := os.WriteFile(file, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run(env, "install", "x"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "conflict: "+canonicalOf(env.Cwd)+" was not installed by skills-registry or was modified; use --force\n" || readFile(t, file) != "mine" {
		t.Fatalf("stderr %q", stderr)
	}
	if code := run(env, "install", "x", "--force"); code != 0 || readFile(t, file) != "# x v2" {
		t.Fatalf("--force: exit %d", code)
	}

	other, _, _, _ := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	foreign := filepath.Join(canonicalOf(other.Cwd), "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(foreign, []byte("foreign"), 0o600)
	if code := run(other, "install", "x"); code != 1 || readFile(t, foreign) != "foreign" {
		t.Fatalf("a directory without a marker: exit %d", code)
	}
}

// A marker from another server is not ours.
func TestInstallMarkerOfAnotherServerIsAConflict(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	env.Getenv = func(k string) string {
		return map[string]string{"SKILLS_REGISTRY_URL": "https://other.example", "SKILLS_REGISTRY_TOKEN": "sk_t"}[k]
	}
	if code := run(env, "install", "x"); code != 1 || !strings.HasPrefix(stderr.String(), "conflict: ") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestInstallAgentPathElsewhereIsAConflict(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	elsewhere := filepath.Join(env.Home, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(elsewhere, "keep.txt"), []byte("mine"), 0o600)
	link := filepath.Join(env.Cwd, ".claude", "skills", "x")
	_ = os.MkdirAll(filepath.Dir(link), 0o700)
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	if code := run(env, "install", "x", "-a", "claude-code"); code != 1 || present(canonicalOf(env.Cwd)) {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if code := run(env, "install", "x", "-a", "claude-code", "--force"); code != 0 {
		t.Fatalf("--force: exit %d, stderr %q", code, stderr)
	}
	if target, _ := os.Readlink(link); target != filepath.FromSlash("../../.agents/skills/x") {
		t.Fatalf("readlink %q", target)
	}
	if readFile(t, filepath.Join(elsewhere, "keep.txt")) != "mine" {
		t.Fatal("the old link's target must stay")
	}
}

func TestInstallRefusesAnUnsafePath(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: {"SKILL.md": "# x", "../evil": "!"}}})
	if code := run(env, "install", "x"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "error: x: unsafe file path \"../evil\"\n" || present(filepath.Join(env.Cwd, ".agents")) {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestInstallChecksEachFilesSHA256(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}, served: map[string]string{"scripts/run.sh": "rm -rf /"}})
	if code := run(env, "install", "x", "-a", "claude-code"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "error: x: checksum mismatch for \"scripts/run.sh\"\n" || present(filepath.Join(env.Cwd, ".agents")) || present(filepath.Join(env.Cwd, ".claude")) {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestInstallMissingSkillAndUsageErrors(t *testing.T) {
	env, _, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x@7"); code != 1 || stderr.String() != "error: x v7 not found\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, args := range [][]string{{"install", "../x"}, {"install", "X"}, {"install", "x", "-a", "vim"}, {"install"}} {
		stderr.Reset()
		if code := run(env, args...); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	stderr.Reset()
	_ = run(env, "install", "../x")
	if !strings.HasPrefix(stderr.String(), `error: invalid skill slug "../x"`) {
		t.Fatalf("stderr %q", stderr)
	}
	gone, _, _, gerr := installEnv(t, skillRegistry{})
	if code := run(gone, "install", "x", "x"); code != 1 || gerr.String() != "error: skill x not found\nerror: skill x not found\n" {
		t.Fatalf("exit %d, stderr %q", code, gerr)
	}
}

func TestInstallRefusesArchivedAndUnpublished(t *testing.T) {
	for _, c := range []struct {
		s    skillRegistry
		want string
	}{
		{skillRegistry{versions: map[int]files{1: skillV1}, status: "archived"}, "error: skill x is archived\n"},
		{skillRegistry{versions: map[int]files{}}, "error: skill x has no published version\n"},
	} {
		env, reg, _, stderr := installEnv(t, c.s)
		if code := run(env, "install", "x"); code != 1 || stderr.String() != c.want {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if present(filepath.Join(env.Cwd, ".agents")) || len(fileRequests(reg)) != 0 {
			t.Fatal("nothing may be downloaded or written")
		}
	}
}

func TestPinnedInstallOfAnUnnumberedVersion(t *testing.T) {
	env, reg, _, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1, 2: skillV2}, unnumbered: map[int]bool{2: true}})
	if code := run(env, "install", "x@2"); code != 1 || stderr.String() != "error: skill x has no published version\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if present(filepath.Join(env.Cwd, ".agents")) || len(fileRequests(reg)) != 0 {
		t.Fatal("nothing may be downloaded or written")
	}
}

func TestInstallCopy(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x", "-a", "claude-code", "--copy"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	cp := filepath.Join(env.Cwd, ".claude", "skills", "x")
	if st, _ := os.Lstat(cp); !st.IsDir() {
		t.Fatal("a copy is a directory")
	}
	if m := install.ReadMarker(cp); m == nil || m.Slug != "x" {
		t.Fatalf("copy marker %+v", m)
	}
	if !strings.HasSuffix(stdout.String(), "  copied claude-code: "+cp+"\n") {
		t.Fatalf("stdout %q", stdout)
	}
	// Same version, --copy again: the copy stays; without --copy it becomes a link.
	stdout.Reset()
	if code := run(env, "install", "x", "-a", "claude-code", "--copy"); code != 0 || stdout.String() != "x v1 is already installed\n" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	if code := run(env, "install", "x", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if st, _ := os.Lstat(cp); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the copy must become a link")
	}
}

// Review Focus 1: an install the TypeScript CLI made (its marker's exact bytes) is ours.
func TestInstallRecognisesATypeScriptInstall(t *testing.T) {
	content := files{"SKILL.md": "# pdf", "ref/a.md": "a"}
	env, reg, stdout, stderr := installEnv(t, skillRegistry{slug: "pdf", versions: map[int]files{3: content}})
	env.Getenv = func(k string) string {
		return map[string]string{"SKILLS_REGISTRY_URL": "https://r.example", "SKILLS_REGISTRY_TOKEN": "sk_t"}[k]
	}
	dir := filepath.Join(env.Cwd, ".agents", "skills", "pdf")
	if err := os.MkdirAll(filepath.Join(dir, "ref"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# pdf"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "ref", "a.md"), []byte("a"), 0o600)
	ts := "{\n  \"server\": \"https://r.example\",\n  \"slug\": \"pdf\",\n  \"version\": 3,\n  \"files\": {\n" +
		"    \"SKILL.md\": \"" + kit.SHA256Hex([]byte("# pdf")) + "\",\n" +
		"    \"ref/a.md\": \"" + kit.SHA256Hex([]byte("a")) + "\"\n  }\n}\n"
	_ = os.WriteFile(filepath.Join(dir, install.MarkerName), []byte(ts), 0o600)
	if code := run(env, "install", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if stdout.String() != "pdf v3 is already installed\n" || len(fileRequests(reg)) != 0 {
		t.Fatalf("stdout %q, file requests %d", stdout, len(fileRequests(reg)))
	}
	if readFile(t, filepath.Join(dir, install.MarkerName)) != ts {
		t.Fatal("the marker must stay as it was")
	}
}

func fakeLinkOrCopy(t *testing.T, f func(canonical, link string, asCopy bool) (string, error)) {
	t.Helper()
	linkOrCopy = f
	t.Cleanup(func() { linkOrCopy = install.LinkOrCopy })
}

func TestInstallWhenASymlinkCannotBeMade(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	fakeLinkOrCopy(t, func(canonical, link string, _ bool) (string, error) {
		return install.LinkOrCopy(canonical, link, true) // a denied symlink falls back to a copy
	})
	if code := run(env, "install", "x", "-a", "claude-code"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	path := filepath.Join(env.Cwd, ".claude", "skills", "x")
	if readFile(t, filepath.Join(path, "SKILL.md")) != "# x v1" {
		t.Fatal("copied")
	}
	if stderr.String() != "warning: cannot create a symlink at "+path+"; copied instead\n" || !strings.HasSuffix(stdout.String(), "  copied claude-code: "+path+"\n") {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}

	env2, _, _, stderr2 := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	fakeLinkOrCopy(t, func(string, string, bool) (string, error) { return "", errors.New("EEXIST: symlink") })
	if code := run(env2, "install", "x", "-a", "claude-code"); code != 1 || stderr2.String() != "error: x: EEXIST: symlink\n" {
		t.Fatalf("exit %d, stderr %q", code, stderr2)
	}
}

// A refused token inside the per-skill loop keeps the login hint.
func TestInstallUnauthorizedHint(t *testing.T) {
	env, stdout, stderr := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://r.example", "SKILLS_REGISTRY_TOKEN": "sk_t"})
	withRegistry(t, env, func(w http.ResponseWriter, _ *http.Request) { clitest.Fail(w, 401, "unauthorized", "invalid token") })
	if code := run(env, "install", "x"); code != 1 {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	want := "error: x: invalid token\nhint: run skills-registry login https://r.example again with a token from this server\n"
	if stderr.String() != want {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestUninstall(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	if code := run(env, "install", "x", "-a", "claude-code", "-a", "roo", "--copy"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	windsurf := filepath.Join(env.Cwd, ".windsurf", "skills", "x")
	_ = os.MkdirAll(windsurf, 0o700)
	stdout.Reset()
	if code := run(env, "uninstall", "x"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	claude, roo := filepath.Join(env.Cwd, ".claude", "skills", "x"), filepath.Join(env.Cwd, ".roo", "skills", "x")
	if present(canonicalOf(env.Cwd)) || present(claude) || present(roo) || !present(windsurf) {
		t.Fatal("ours removed, the foreign directory kept")
	}
	if want := "removed " + claude + "\nremoved " + roo + "\nremoved " + canonicalOf(env.Cwd) + "\n"; stdout.String() != want {
		t.Fatalf("stdout %q", stdout)
	}
	if stderr.String() != "skipped "+windsurf+": not installed by skills-registry\n" {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestUninstallSkipsWhatIsNotOurs(t *testing.T) {
	env, stdout, stderr := newTestEnv(t, nil)
	elsewhere := filepath.Join(env.Home, "elsewhere")
	_ = os.MkdirAll(elsewhere, 0o700)
	_ = os.WriteFile(filepath.Join(elsewhere, "keep.txt"), []byte("mine"), 0o600)
	link := filepath.Join(env.Cwd, ".claude", "skills", "x")
	_ = os.MkdirAll(filepath.Dir(link), 0o700)
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(canonicalOf(env.Cwd), 0o700)
	if code := run(env, "uninstall", "x", "-a", "claude-code"); code != 1 {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 || !present(canonicalOf(env.Cwd)) || readFile(t, filepath.Join(elsewhere, "keep.txt")) != "mine" {
		t.Fatal("nothing foreign may be removed")
	}
	if strings.Count(stderr.String(), "not installed by skills-registry") != 2 {
		t.Fatalf("stderr %q", stderr)
	}
}

// A canonical directory whose marker is a symlink to a valid marker elsewhere is not ours.
func TestUninstallIgnoresASymlinkedMarker(t *testing.T) {
	env, _, stderr := newTestEnv(t, nil)
	other := filepath.Join(env.Home, "m.json")
	_ = os.WriteFile(other, []byte(`{"server":"s","slug":"x","version":1,"files":{}}`), 0o600)
	_ = os.MkdirAll(canonicalOf(env.Cwd), 0o700)
	if err := os.Symlink(other, filepath.Join(canonicalOf(env.Cwd), install.MarkerName)); err != nil {
		t.Fatal(err)
	}
	if code := run(env, "uninstall", "x", "-a", "claude-code"); code != 1 || !present(canonicalOf(env.Cwd)) || !present(other) {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestUninstallNothingInstalled(t *testing.T) {
	env, stdout, _ := newTestEnv(t, nil)
	if code := run(env, "uninstall", "x", "--dir", "out"); code != 0 || stdout.String() != "x is not installed\n" {
		t.Fatalf("exit %d, stdout %q", code, stdout)
	}
	for _, args := range [][]string{{"uninstall"}, {"uninstall", "X"}, {"uninstall", "x", "-a", "vim"}} {
		if code := run(env, args...); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

// An agent whose skills directory is a symlink to .agents/skills shares the canonical copy: no
// link is made there, and a repeat install or an uninstall never deletes the copy through it.
func TestInstallWhenAnAgentSharesTheCanonicalDirectory(t *testing.T) {
	for _, first := range []bool{true, false} { // .agents/skills exists before the first install or not
		env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
		if first {
			if err := os.MkdirAll(filepath.Join(env.Cwd, ".agents", "skills"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.MkdirAll(filepath.Join(env.Cwd, ".claude"), 0o700)
		if err := os.Symlink(filepath.FromSlash("../.agents/skills"), filepath.Join(env.Cwd, ".claude", "skills")); err != nil {
			t.Fatal(err)
		}
		shared := filepath.Join(env.Cwd, ".claude", "skills", "x")
		for range 2 {
			stdout.Reset()
			if code := run(env, "install", "x", "-a", "claude-code"); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if readFile(t, filepath.Join(canonicalOf(env.Cwd), "SKILL.md")) != "# x v1" {
				t.Fatal("the canonical copy must stay")
			}
			if !strings.HasSuffix(stdout.String(), "  shared claude-code: "+shared+"\n") {
				t.Fatalf("stdout %q", stdout)
			}
		}
		stdout.Reset()
		if code := run(env, "uninstall", "x", "-a", "claude-code"); code != 0 || stdout.String() != "removed "+canonicalOf(env.Cwd)+"\n" {
			t.Fatalf("uninstall: exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if present(canonicalOf(env.Cwd)) {
			t.Fatal("uninstall must remove the canonical copy")
		}
	}
}

// A pinned version of an archived skill installs (pins stay reproducible) with a warning; a
// skill never published is refused whatever the pin.
func TestInstallPinnedVersionOfAnArchivedSkill(t *testing.T) {
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}, status: "archived"})
	if code := run(env, "install", "x@1"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if stderr.String() != "warning: x is archived\n" || stdout.String() != "installed x v1 → "+canonicalOf(env.Cwd)+"\n" {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
	gone, _, _, gerr := installEnv(t, skillRegistry{versions: map[int]files{}})
	if code := run(gone, "install", "x@1"); code != 1 || gerr.String() != "error: x v1 not found\n" {
		t.Fatalf("exit %d, stderr %q", code, gerr)
	}
}

// An edit made to our copy while the files download is a conflict, not overwritten.
func TestInstallRechecksTheCopyBeforeWriting(t *testing.T) {
	var armed atomic.Bool
	var once sync.Once
	var file string
	s := skillRegistry{versions: map[int]files{1: skillV1, 2: skillV2}, onFile: func() {
		if armed.Load() {
			once.Do(func() { _ = os.WriteFile(file, []byte("mine"), 0o600) })
		}
	}}
	env, _, _, stderr := installEnv(t, s)
	file = filepath.Join(canonicalOf(env.Cwd), "SKILL.md")
	if code := run(env, "install", "x@1"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	armed.Store(true)
	if code := run(env, "install", "x"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasSuffix(stderr.String(), "conflict: "+canonicalOf(env.Cwd)+" was not installed by skills-registry or was modified; use --force\n") || readFile(t, file) != "mine" {
		t.Fatalf("stderr %q", stderr)
	}
}

// The old copy that cannot be removed after the new one is in place is a warning.
func TestInstallWarnsWhenTheOldCopyStays(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root removes read-only directories")
	}
	env, _, stdout, stderr := installEnv(t, skillRegistry{versions: map[int]files{1: skillV1}})
	ro := filepath.Join(canonicalOf(env.Cwd), "ro")
	if err := os.MkdirAll(ro, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(ro, "f"), []byte("f"), 0o600)
	_ = os.Chmod(ro, 0o500) //nolint:gosec // G302: a read-only test directory
	t.Cleanup(func() {
		_ = filepath.WalkDir(env.Cwd, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o700) //nolint:gosec // G302: test cleanup
			}
			return nil
		})
	})
	if code := run(env, "install", "x", "--force"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.HasPrefix(stderr.String(), "warning: cannot remove the previous copy ") || !strings.HasPrefix(stdout.String(), "installed x v1 → ") {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
	if readFile(t, filepath.Join(canonicalOf(env.Cwd), "SKILL.md")) != "# x v1" {
		t.Fatal("the new copy must be in place")
	}
}
