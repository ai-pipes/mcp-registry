package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

// importSHA is the commit of every fake repository's default branch.
const importSHA = "abc1234def0123456789abcdef0123456789abcd"

const importLabel = "o/r/skills/pdf@abc1234"

func skillMd(name string) string {
	return "---\nname: " + name + "\ndescription: About " + name + "\n---\n# " + name + "\n"
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// withRegistryAndGitHub sends the requests for r.example (the saved connection) to reg and the
// others to the loopback fakes of GitHub; anything else is refused.
func withRegistryAndGitHub(env *Env, reg *clitest.Registry) {
	toRegistry := reg.AnyHostClient().Transport
	env.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "r.example" {
			return toRegistry.RoundTrip(r)
		}
		if ip := net.ParseIP(r.URL.Hostname()); ip == nil || !ip.IsLoopback() {
			return nil, errors.New("test: no network (" + r.URL.String() + ")")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
}

// fakeImportGitHub serves o/r (skills pdf, mcp-builder with a symlink) and o/root (a skill at the
// repository root), both at importSHA on main.
func fakeImportGitHub(t *testing.T) *clitest.GitHub {
	t.Helper()
	g := clitest.NewGitHub(t)
	g.AddRepo("o/r", "main")
	link := &tar.Header{Typeflag: tar.TypeSymlink, Name: "o-r-abc/skills/mcp-builder/link", Linkname: "/etc/passwd"}
	g.AddCommit("o/r", "main", importSHA, clitest.Tarball(t, "o-r-abc", map[string]string{
		"skills/pdf/SKILL.md":                   skillMd("pdf"),
		"skills/pdf/ref/a.md":                   "a",
		"skills/mcp-builder/SKILL.md":           skillMd("mcp-builder"),
		"skills/mcp-builder/reference/guide.md": "guide",
	}, link))
	g.AddRepo("o/root", "main")
	g.AddCommit("o/root", "main", importSHA, clitest.Tarball(t, "o-root-abc", map[string]string{"SKILL.md": skillMd("root-skill")}))
	return g
}

// importRegistry is the state the fake registry of the import tests answers from.
type importRegistry struct {
	folders  []map[string]any // nil: the FolderView.list fixture (general, reviewed)
	existing []string         // slugs that exist already
	answer   string           // the fixture the create answers with (default: published)
	refuse   func(slug string, w http.ResponseWriter) bool
}

func folder(slug, status, review string, canPublish bool) map[string]any {
	return map[string]any{
		"slug": slug, "name": slug, "description": "", "status": status, "review": review,
		"canPublish": canPublish, "canReview": false,
		"counts": map[string]any{"skill": map[string]int{"active": 0, "archived": 0}, "subagent": map[string]int{"active": 0, "archived": 0}},
	}
}

// importEnv is a logged-in env with GITHUB_API_URL at a fake GitHub and a fake registry.
func importEnv(t *testing.T, st importRegistry, vars map[string]string) (env *Env, reg *clitest.Registry, g *clitest.GitHub, stdout, stderr *bytes.Buffer) {
	t.Helper()
	g = fakeImportGitHub(t)
	all := map[string]string{"GITHUB_API_URL": g.URL}
	for k, v := range vars {
		all[k] = v
	}
	env, stdout, stderr = newTestEnv(t, all)
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	reg = clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		last := reg.Requests()[len(reg.Requests())-1]
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/folders":
			if st.folders == nil {
				clitest.JSON(w, 200, clitest.FixtureList(t, "FolderView.list"))
			} else {
				clitest.JSON(w, 200, st.folders)
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/artifacts/skill/"):
			slug := strings.TrimPrefix(r.URL.Path, "/api/artifacts/skill/")
			for _, s := range st.existing {
				if s == slug {
					v := clitest.Fixture(t, "ArtifactView.skill")
					v["slug"] = slug
					clitest.JSON(w, 200, v)
					return
				}
			}
			clitest.Fail(w, 404, "not_found", "skill not found")
		case r.Method == http.MethodPost && r.URL.Path == "/api/artifacts/skill":
			slug := last.Fields["slug"]
			if st.refuse != nil && st.refuse(slug, w) {
				return
			}
			name := st.answer
			if name == "" {
				name = "ArtifactVersionResponse.published"
			}
			res := clitest.Fixture(t, name)
			res["slug"] = slug
			if version := res["version"].(map[string]any); version["number"] != nil {
				version["number"] = 1
			}
			clitest.JSON(w, 201, res)
		default:
			clitest.Fail(w, 500, "unexpected", r.Method+" "+r.URL.Path)
		}
	})
	withRegistryAndGitHub(env, reg)
	return env, reg, g, stdout, stderr
}

func run(env *Env, args ...string) int { return Run(context.Background(), args, env) }

// writes are the requests that change something.
func writes(reg *clitest.Registry) []clitest.Request {
	var out []clitest.Request
	for _, r := range reg.Requests() {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func TestImportIntoGeneralByDefault(t *testing.T) {
	env, reg, _, stdout, stderr := importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	reqs := reg.Requests()
	if reqs[0].Path != "/api/folders" || reqs[0].RawQuery != "status=all" {
		t.Fatalf("first request %s?%s", reqs[0].Path, reqs[0].RawQuery)
	}
	posts := writes(reg)
	if len(posts) != 1 || posts[0].Method != http.MethodPost || posts[0].Path != "/api/artifacts/skill" {
		t.Fatalf("writes %+v", posts)
	}
	want := map[string]string{
		"slug": "pdf", "message": "import from " + importLabel, "sourceHost": "github.com",
		"sourceRepo": "o/r", "sourcePath": "skills/pdf", "sourceCommit": importSHA,
	}
	if !reflect.DeepEqual(posts[0].Fields, want) {
		t.Errorf("fields %v", posts[0].Fields)
	}
	if string(posts[0].Files["SKILL.md"]) != skillMd("pdf") || string(posts[0].Files["ref/a.md"]) != "a" || len(posts[0].Files) != 2 {
		t.Errorf("files %q", posts[0].Files)
	}
	if posts[0].FileNames["SKILL.md"] != "SKILL.md" || posts[0].FileNames["ref/a.md"] != "a.md" {
		t.Errorf("file names %q", posts[0].FileNames)
	}
	if got := stdout.String(); got != "created pdf v1 in folder general from "+importLabel+" (2 files)\n" {
		t.Errorf("stdout %q", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr)
	}
}

func TestImportReportsSkippedMembers(t *testing.T) {
	env, reg, _, stdout, stderr := importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if got := stderr.String(); got != "skipped (not a regular file or path the registry would change): link\n" {
		t.Errorf("stderr %q", got)
	}
	if files := writes(reg)[0].Files; len(files) != 2 || files["reference/guide.md"] == nil {
		t.Errorf("files %q", files)
	}
	if got := stdout.String(); got != "created mcp-builder v1 in folder general from o/r/skills/mcp-builder@abc1234 (2 files)\n" {
		t.Errorf("stdout %q", got)
	}
}

func TestImportRootSkillAndRef(t *testing.T) {
	env, reg, _, stdout, stderr := importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "https://github.com/o/root"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	f := writes(reg)[0].Fields
	if f["message"] != "import from o/root@abc1234" || f["sourcePath"] != "" || f["slug"] != "root-skill" {
		t.Errorf("fields %v", f)
	}
	if !strings.HasSuffix(stdout.String(), "from o/root@abc1234 (1 files)\n") {
		t.Errorf("stdout %q", stdout)
	}
	if code := run(env, "import", "o/r", "--skill", "pdf", "--ref", "main"); code != 0 {
		t.Fatalf("--ref: exit %d, stderr %q", code, stderr)
	}
	if f := writes(reg)[1].Fields; f["sourceRef"] != "main" {
		t.Errorf("--ref fields %v", f)
	}
}

func TestImportIntoAnExistingFolder(t *testing.T) {
	st := importRegistry{folders: []map[string]any{folder("general", "active", "none", true), folder("docs", "active", "none", true)}}
	env, reg, _, stdout, stderr := importEnv(t, st, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf", "--folder", "docs"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if f := writes(reg)[0].Fields; f["folder"] != "docs" {
		t.Errorf("fields %v", f)
	}
	if got := stdout.String(); got != "created pdf v1 in folder docs from "+importLabel+" (2 files)\n" {
		t.Errorf("stdout %q", got)
	}
}

func TestImportFolderPreflight(t *testing.T) {
	cases := []struct {
		name    string
		folders []map[string]any
		args    []string
		want    string
	}{
		{"absent", []map[string]any{folder("general", "active", "none", true)}, []string{"--folder", "docs"}, `error: folder "docs" not found`},
		{"archived", []map[string]any{folder("docs", "archived", "none", true)}, []string{"--folder", "docs"}, `error: folder "docs" is archived`},
		{"no publish right", []map[string]any{folder("docs", "active", "none", false)}, []string{"--folder", "docs"}, `error: you cannot publish into folder "docs"`},
		{"no general folder", []map[string]any{folder("docs", "active", "none", true)}, nil, `error: folder "general" not found`},
		{"several skills", []map[string]any{folder("docs", "archived", "none", true)}, []string{"--folder", "docs", "--skill", "mcp-builder"}, `error: folder "docs" is archived`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, reg, g, stdout, stderr := importEnv(t, importRegistry{folders: c.folders}, nil)
			args := append([]string{"import", "o/r", "--skill", "pdf"}, c.args...)
			if code := run(env, args...); code != 1 {
				t.Fatalf("exit %d", code)
			}
			if stderr.String() != c.want+"\n" || stdout.Len() != 0 {
				t.Errorf("stderr %q, stdout %q", stderr, stdout)
			}
			if g.TarballRequests() != 0 || len(g.Requests()) != 0 {
				t.Errorf("GitHub asked: %d requests", len(g.Requests()))
			}
			if len(reg.Requests()) != 1 {
				t.Errorf("registry requests %+v", reg.Requests())
			}
		})
	}
}

func TestImportPendingInReviewFolder(t *testing.T) {
	st := importRegistry{
		folders: []map[string]any{folder("docs", "active", "required", true)},
		answer:  "ArtifactVersionResponse.pending",
	}
	env, reg, _, stdout, stderr := importEnv(t, st, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf", "--folder", "docs", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d, stderr %q", code, stderr)
	}
	want := "would create pdf in folder docs from " + importLabel + "\n" +
		"  (folder docs requires review: a reviewer must approve the version)\n" +
		"  SKILL.md\t" + strconv.Itoa(len(skillMd("pdf"))) + "\n" +
		"  ref/a.md\t1\n"
	if stdout.String() != want {
		t.Errorf("dry run stdout %q", stdout)
	}
	if len(writes(reg)) != 0 {
		t.Fatalf("dry run wrote %+v", writes(reg))
	}
	stdout.Reset()
	if code := run(env, "import", "o/r", "--skill", "pdf", "--folder", "docs"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if got := stdout.String(); got != "submitted pdf for review in folder docs from "+importLabel+" (2 files)\n" {
		t.Errorf("stdout %q", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr)
	}
}

func TestImportServerRefusalShownAsSent(t *testing.T) {
	st := importRegistry{
		folders: []map[string]any{folder("docs", "active", "none", true)},
		refuse: func(_ string, w http.ResponseWriter) bool {
			clitest.Fail(w, 403, "forbidden", "you may not publish in docs")
			return true
		},
	}
	env, _, _, stdout, stderr := importEnv(t, st, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf", "--folder", "docs"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "error: you may not publish in docs\n" || stdout.Len() != 0 {
		t.Errorf("stderr %q, stdout %q", stderr, stdout)
	}
}

func TestImportExistingSkillIsAConflict(t *testing.T) {
	env, reg, _, stdout, stderr := importEnv(t, importRegistry{existing: []string{"pdf"}}, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "conflict: skill \"pdf\" already exists\n" || stdout.Len() != 0 {
		t.Errorf("stderr %q, stdout %q", stderr, stdout)
	}
	if len(writes(reg)) != 0 {
		t.Errorf("writes %+v", writes(reg))
	}
}

func TestImportDryRun(t *testing.T) {
	env, reg, _, stdout, stderr := importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder", "--dry-run"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := "would create mcp-builder in folder general from o/r/skills/mcp-builder@abc1234\n" +
		"  SKILL.md\t" + strconv.Itoa(len(skillMd("mcp-builder"))) + "\n" +
		"  reference/guide.md\t5\n"
	if stdout.String() != want {
		t.Errorf("stdout %q", stdout)
	}
	if len(writes(reg)) != 0 {
		t.Errorf("writes %+v", writes(reg))
	}
}

func TestImportSeveralSkills(t *testing.T) {
	env, reg, g, stdout, stderr := importEnv(t, importRegistry{existing: []string{"pdf"}}, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder", "--skill", "pdf", "--skill", "nope"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if got := stdout.String(); got != "created mcp-builder v1 in folder general from o/r/skills/mcp-builder@abc1234 (2 files)\ncreated 1, conflicts 1, failed 1\n" {
		t.Errorf("stdout %q", got)
	}
	for _, line := range []string{`conflict: skill "pdf" already exists`, `error: skill "nope" not found in o/r`} {
		if !strings.Contains(stderr.String(), line+"\n") {
			t.Errorf("stderr %q lacks %q", stderr, line)
		}
	}
	if g.TarballRequests() != 1 {
		t.Errorf("%d downloads", g.TarballRequests())
	}
	commits := 0
	for _, r := range g.Requests() {
		if strings.Contains(r.Path, "/commits/") {
			commits++
		}
	}
	if commits != 1 || len(writes(reg)) != 1 {
		t.Errorf("%d commit lookups, writes %+v", commits, writes(reg))
	}

	env, reg, _, stdout, stderr = importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder", "--skill", "pdf", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d, stderr %q", code, stderr)
	}
	if !strings.HasSuffix(stdout.String(), "\nwould create 2, conflicts 0, failed 0\n") || len(writes(reg)) != 0 {
		t.Errorf("dry run stdout %q", stdout)
	}
}

func TestImportSeveralSkillsCountsARegistryFailure(t *testing.T) {
	st := importRegistry{refuse: func(slug string, w http.ResponseWriter) bool {
		if slug != "pdf" {
			return false
		}
		clitest.Fail(w, 422, "invalid_artifact", "bad \x1b[31mskill")
		return true
	}}
	env, _, _, stdout, stderr := importEnv(t, st, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder", "--skill", "pdf"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasSuffix(stdout.String(), "created 1, conflicts 0, failed 1\n") || !strings.HasSuffix(stderr.String(), "\nerror: bad ?[31mskill\n") {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
}

func TestImportFailures(t *testing.T) {
	env, reg, _, _, stderr := importEnv(t, importRegistry{}, nil)
	if code := run(env, "import", "o/r", "--skill", "nope"); code != 1 || stderr.String() != "error: skill \"nope\" not found in o/r\n" {
		t.Errorf("missing skill: exit %d, stderr %q", code, stderr)
	}
	if len(writes(reg)) != 0 {
		t.Errorf("writes %+v", writes(reg))
	}
	for _, args := range [][]string{
		{"import", "o/r"},
		{"import", "https://github.com/o/r/tree/main/skills/pdf", "--skill", "a", "--skill", "b"},
		{"import"},
		{"import", "gitlab.com/o/r", "--skill", "pdf"},
	} {
		stderr.Reset()
		if code := run(env, args...); code != 2 || !strings.HasPrefix(stderr.String(), "error: ") {
			t.Errorf("%v: exit %d, stderr %q", args, code, stderr)
		}
	}
	env, reg, _, _, stderr = importEnv(t, importRegistry{}, map[string]string{"SKILLS_REGISTRY_MAX_TARBALL_BYTES": "x"})
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 2 || !strings.HasPrefix(stderr.String(), "error: SKILLS_REGISTRY_MAX_TARBALL_BYTES must be a positive integer\n") {
		t.Errorf("bad limit: exit %d, stderr %q", code, stderr)
	}
	if len(reg.Requests()) != 0 {
		t.Errorf("requests %+v", reg.Requests())
	}
	env, _, _ = newTestEnv(t, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 2 {
		t.Errorf("not logged in: exit %d", code)
	}
}

// A refused token inside the multi-skill loop keeps the login hint, like the other per-item loops.
func TestImportSeveralSkillsUnauthorizedHint(t *testing.T) {
	st := importRegistry{refuse: func(_ string, w http.ResponseWriter) bool {
		clitest.Fail(w, 401, "unauthorized", "invalid token")
		return true
	}}
	env, _, _, _, stderr := importEnv(t, st, nil)
	if code := run(env, "import", "o/r", "--skill", "mcp-builder", "--skill", "pdf"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	hint := "error: invalid token\nhint: run skills-registry login https://r.example again with a token from this server\n"
	if got := strings.Count(stderr.String(), hint); got != 2 {
		t.Errorf("stderr %q", stderr)
	}
}
