package cli

import (
	"bytes"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/kit"
)

const (
	oldCommit   = "aaaaaaa0123456789abcdef0123456789abcdef0"
	newCommit   = "bbbbbbb0123456789abcdef0123456789abcdef0"
	updateMd    = "---\nname: pdf\ndescription: PDF tools\n---\n# pdf\n"
	updateLabel = "anthropics/skills/skills/pdf@bbbbbbb"
)

type files map[string]string

var filesA = files{"SKILL.md": updateMd, "reference/old.md": "old"}

func with(base files, kv ...string) files {
	out := maps.Clone(base)
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

// updateSetup is the registry's state for pdf and the upstream content at newCommit.
type updateSetup struct {
	versions     map[int]files // published versions; the highest is current (none: never published)
	synced       *int          // syncedVersion (default 1); nil: the skill was not imported
	status       string
	upstream     files
	syncedCommit string // the synced version's sourceCommit (default oldCommit)
	pending      *string
	putAnswer    string // fixture of the PUT answer (default published)
	folder       string // the skill's folder (default general; "reviewed" requires review)
	putStatus    int
	sourceRepo   string // the recorded source.repo (default anthropics/skills)
	sourceRef    any    // the recorded source.ref (default null)
}

func intp(n int) *int { return &n }

func (p updateSetup) current() int {
	cur := 0
	for n := range p.versions {
		cur = max(cur, n)
	}
	return cur
}

func (p updateSetup) syncedVersion() int {
	if p.synced == nil {
		return 0
	}
	return *p.synced
}

// version is VersionView n (number nil for the pending one).
func (p updateSetup) version(t *testing.T, n int, content files, commit *string) map[string]any {
	v := clitest.FixtureList(t, "VersionView.list.history")[0]
	var list []map[string]any
	for _, path := range slices.Sorted(maps.Keys(content)) {
		list = append(list, map[string]any{"path": path, "size": len(content[path]), "binary": false, "sha256": kit.SHA256Hex([]byte(content[path]))})
	}
	v["files"], v["number"], v["sourceCommit"] = list, n, nil
	if commit != nil {
		v["sourceCommit"] = *commit
	}
	if n == 0 {
		v["number"], v["state"], v["publishedAt"] = nil, "pending", nil
	}
	v["authorName"] = "Bob"
	if n == 3 {
		v["authorName"] = "Ann"
	}
	if n == 5 {
		v["authorName"] = nil
	}
	return v
}

func (p updateSetup) published(t *testing.T, n int) map[string]any {
	var commit *string
	if n == p.syncedVersion() {
		c := p.syncedCommit
		if c == "" {
			c = oldCommit
		}
		commit = &c
	}
	return p.version(t, n, p.versions[n], commit)
}

func updateEnv(t *testing.T, p updateSetup) (env *Env, reg *clitest.Registry, g *clitest.GitHub, stdout, stderr *bytes.Buffer) {
	t.Helper()
	if p.synced == nil && p.status != "not imported" {
		p.synced = intp(1)
	}
	g = clitest.NewGitHub(t)
	g.AddRepo("anthropics/skills", "main")
	up := map[string]string{}
	for k, v := range p.upstream {
		up["skills/pdf/"+k] = v
	}
	g.AddCommit("anthropics/skills", "main", newCommit, clitest.Tarball(t, "anthropics-skills-bbb", up))
	env, stdout, stderr = newTestEnv(t, map[string]string{"GITHUB_API_URL": g.URL})
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	cur := p.current()
	reg = clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == "/api/artifacts/skill/pdf":
			v := clitest.Fixture(t, "ArtifactView.skill")
			v["status"] = "active"
			if p.status == "archived" {
				v["status"] = "archived"
			}
			v["current"], v["version"] = nil, nil
			if cur > 0 {
				v["current"], v["version"] = p.published(t, cur), cur
			}
			if p.folder != "" {
				v["folder"] = map[string]any{"slug": p.folder, "name": p.folder}
			}
			v["pending"] = nil
			if p.pending != nil {
				v["pending"] = p.version(t, 0, filesA, p.pending)
			}
			v["source"] = nil
			if p.synced != nil {
				repo := p.sourceRepo
				if repo == "" {
					repo = "anthropics/skills"
				}
				v["source"] = map[string]any{"host": "github.com", "repo": repo, "path": "skills/pdf", "ref": p.sourceRef, "syncedVersion": *p.synced}
			}
			clitest.JSON(w, 200, v)
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/api/artifacts/skill/pdf/versions/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(path, "/api/artifacts/skill/pdf/versions/"))
			if _, ok := p.versions[n]; !ok {
				clitest.Fail(w, 404, "not_found", "no such version")
				return
			}
			clitest.JSON(w, 200, p.published(t, n))
		case r.Method == http.MethodGet && path == "/api/artifacts/skill/pdf/history":
			list := []map[string]any{p.version(t, 0, filesA, nil)} // a pending version has no number
			for _, n := range slices.Backward(slices.Sorted(maps.Keys(p.versions))) {
				list = append(list, p.published(t, n))
			}
			clitest.JSON(w, 200, list)
		case r.Method == http.MethodGet && path == "/api/folders":
			clitest.JSON(w, 200, clitest.FixtureList(t, "FolderView.list"))
		case r.Method == http.MethodPut && path == "/api/artifacts/skill/pdf":
			if p.putStatus == 409 {
				clitest.Fail(w, 409, "version_conflict", "stale")
				return
			}
			name := p.putAnswer
			if name == "" {
				name = "ArtifactVersionResponse.published"
			}
			res := clitest.Fixture(t, name)
			if version := res["version"].(map[string]any); version["number"] != nil {
				version["number"] = cur + 1
			}
			clitest.JSON(w, 200, res)
		default:
			clitest.Fail(w, 404, "not_found", "not found")
		}
	})
	withRegistryAndGitHub(env, reg)
	return env, reg, g, stdout, stderr
}

func puts(reg *clitest.Registry) []clitest.Request {
	var out []clitest.Request
	for _, r := range reg.Requests() {
		if r.Method == http.MethodPut {
			out = append(out, r)
		}
	}
	return out
}

func TestUpdateSyncedCommitIsUpToDate(t *testing.T) {
	env, reg, g, stdout, stderr := updateEnv(t, updateSetup{
		versions: map[int]files{2: filesA, 3: with(filesA, "x.md", "x")}, synced: intp(2), syncedCommit: newCommit, upstream: filesA,
	})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := "pdf is up to date (" + updateLabel + ")\n  registry changes since v2 are kept (v3)\n"
	if stdout.String() != want || stderr.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
	if !slices.ContainsFunc(reg.Requests(), func(r clitest.Request) bool { return r.Path == "/api/artifacts/skill/pdf/versions/2" }) {
		t.Errorf("the synced version was not read: %+v", reg.Requests())
	}
	if code := run(env, "update", "pdf", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d", code)
	}
	if g.TarballRequests() != 0 || len(puts(reg)) != 0 {
		t.Errorf("%d downloads, puts %+v", g.TarballRequests(), puts(reg))
	}
}

func TestUpdateSyncedCommitWithoutRegistryEdits(t *testing.T) {
	env, reg, g, stdout, _ := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, syncedCommit: newCommit, upstream: filesA})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "pdf is up to date ("+updateLabel+")\n" || g.TarballRequests() != 0 || len(puts(reg)) != 0 {
		t.Errorf("stdout %q", stdout)
	}
	for _, r := range reg.Requests() {
		if strings.Contains(r.Path, "/versions/") {
			t.Errorf("the current version was read again: %s", r.Path)
		}
	}
}

func TestUpdateNewCommitWithTheSameContent(t *testing.T) {
	env, reg, _, stdout, _ := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: filesA})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "pdf is up to date (v1, "+updateLabel+")\n" || len(puts(reg)) != 0 {
		t.Errorf("stdout %q", stdout)
	}
}

func TestUpdatePublishesANewCommit(t *testing.T) {
	upstream := with(filesA, "reference/new.md", "new", "SKILL.md", updateMd+"more\n")
	env, reg, _, stdout, stderr := updateEnv(t, updateSetup{versions: map[int]files{1: filesA, 2: filesA}, synced: intp(2), upstream: upstream})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	put := puts(reg)[0]
	want := map[string]string{"baseVersion": "2", "sourceCommit": newCommit, "keep": "[]", "message": "update from " + updateLabel}
	if !maps.Equal(put.Fields, want) || len(put.Files) != 3 || string(put.Files["reference/new.md"]) != "new" {
		t.Errorf("fields %v files %q", put.Fields, put.Files)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr)
	}
	if got := stdout.String(); got != "updated pdf v2 → v3 from "+updateLabel+"\n  + reference/new.md\n  ~ SKILL.md\n" {
		t.Errorf("stdout %q", got)
	}
}

func TestUpdateWarnsAboutRegistryChanges(t *testing.T) {
	versions := map[int]files{2: filesA, 3: with(filesA, "x.md", "x"), 4: with(filesA, "SKILL.md", updateMd+"local\n"), 5: with(filesA, "SKILL.md", updateMd+"local\n")}
	env, reg, _, _, stderr := updateEnv(t, updateSetup{versions: versions, synced: intp(2), upstream: with(filesA, "n.md", "n")})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := "warning: pdf has changes made in the registry since v2: v3 (Ann), v4 (Bob), v5 (unknown)\n" +
		"  they will be overwritten by " + updateLabel + "\n" +
		"  changed files: SKILL.md\n" +
		"  to restore: roll back to v5 in the UI\n"
	if stderr.String() != want || len(puts(reg)) != 1 {
		t.Errorf("stderr %q", stderr)
	}
}

func TestUpdateRollbackToTheSyncedContent(t *testing.T) {
	env, reg, _, _, stderr := updateEnv(t, updateSetup{versions: map[int]files{2: filesA, 3: filesA}, synced: intp(2), upstream: with(filesA, "n.md", "n")})
	if code := run(env, "update", "pdf"); code != 0 || stderr.Len() != 0 || len(puts(reg)) != 1 {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestUpdateRemovesAFileGoneUpstream(t *testing.T) {
	env, reg, _, stdout, _ := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: files{"SKILL.md": updateMd}})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	put := puts(reg)[0]
	if _, ok := put.Files["reference/old.md"]; ok || put.Files["SKILL.md"] == nil {
		t.Errorf("files %q", put.Files)
	}
	if !strings.HasSuffix(stdout.String(), "\n  - reference/old.md\n") {
		t.Errorf("stdout %q", stdout)
	}
}

func TestUpdateRefusals(t *testing.T) {
	cases := []struct {
		name string
		p    updateSetup
		args []string
		want string
	}{
		{"not imported", updateSetup{versions: map[int]files{1: filesA}, status: "not imported", upstream: filesA}, []string{"pdf"}, `error: skill "pdf" was not imported; nothing to update from`},
		{"archived", updateSetup{versions: map[int]files{1: filesA}, status: "archived", upstream: filesA}, []string{"pdf"}, `error: skill "pdf" is archived`},
		{"missing", updateSetup{versions: map[int]files{1: filesA}, upstream: filesA}, []string{"nope"}, `error: skill "nope" not found`},
		{"another repository", updateSetup{versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n")}, []string{"pdf", "other/repo"}, `error: source mismatch: skill comes from anthropics/skills/skills/pdf, not other/repo`},
		{"another ref", updateSetup{versions: map[int]files{1: filesA}, upstream: filesA}, []string{"pdf", "https://github.com/anthropics/skills/tree/main/skills/pdf"}, `error: source mismatch: skill comes from anthropics/skills/skills/pdf, not https://github.com/anthropics/skills/tree/main/skills/pdf`},
		{"renamed upstream", updateSetup{versions: map[int]files{1: filesA}, upstream: files{"SKILL.md": strings.Replace(updateMd, "name: pdf", "name: pdf2", 1)}}, []string{"pdf"}, `error: upstream renamed the skill to "pdf2"; update is not supported`},
		{"concurrent save", updateSetup{versions: map[int]files{1: filesA}, upstream: files{"SKILL.md": updateMd}, putStatus: 409}, []string{"pdf"}, `error: skill "pdf" changed while updating; run update again`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env, reg, _, _, stderr := updateEnv(t, c.p)
			if code := run(env, append([]string{"update"}, c.args...)...); code != 1 {
				t.Fatalf("exit %d", code)
			}
			if stderr.String() != c.want+"\n" {
				t.Errorf("stderr %q", stderr)
			}
			if c.p.putStatus == 0 && len(puts(reg)) != 0 {
				t.Errorf("puts %+v", puts(reg))
			}
		})
	}
	env, _, _, _, stderr := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: filesA})
	if code := run(env, "update", "pdf", "anthropics/skills"); code != 0 {
		t.Errorf("matching source: exit %d, stderr %q", code, stderr)
	}
	if code := run(env, "update", "pdf", "gitlab.com/x/y"); code != 2 {
		t.Errorf("invalid source: exit %d", code)
	}
	if code := run(env, "update"); code != 2 {
		t.Errorf("no slug: exit %d", code)
	}
}

// The registry's recorded source goes into GitHub API paths (with GITHUB_TOKEN): a hostile or
// broken value is refused before any GitHub request.
func TestUpdateRefusesAnInvalidRecordedSource(t *testing.T) {
	for _, c := range []struct {
		name string
		repo string
		ref  any
	}{
		{"repo climbing out", "../../user", nil},
		{"repo with a query", "o/r?per_page=1", nil},
		{"repo without owner", "skills", nil},
		{"ref climbing out", "anthropics/skills", "main/../../x"},
		{"ref with a control character", "anthropics/skills", "ma\nin"},
		{"empty ref", "anthropics/skills", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, reg, g, _, stderr := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n"), sourceRepo: c.repo, sourceRef: c.ref})
			if code := run(env, "update", "pdf"); code != 1 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if stderr.String() != "error: invalid source recorded for pdf\n" {
				t.Errorf("stderr %q", stderr)
			}
			if len(g.Requests()) != 0 || len(puts(reg)) != 0 {
				t.Errorf("github %+v, puts %+v", g.Requests(), puts(reg))
			}
		})
	}
}

func TestUpdateDryRun(t *testing.T) {
	versions := map[int]files{1: filesA, 2: with(filesA, "x.md", "x")}
	env, reg, _, stdout, stderr := updateEnv(t, updateSetup{versions: versions, synced: intp(1), upstream: files{"SKILL.md": updateMd}})
	if code := run(env, "update", "pdf", "--dry-run"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if len(puts(reg)) != 0 {
		t.Errorf("puts %+v", puts(reg))
	}
	if !strings.HasPrefix(stderr.String(), "warning: pdf has changes made in the registry since v1: v2 (Bob)\n") {
		t.Errorf("stderr %q", stderr)
	}
	if got := stdout.String(); got != "would update pdf v2 → v3 from "+updateLabel+"\n  - reference/old.md\n  - x.md\n" {
		t.Errorf("stdout %q", got)
	}
}

// A dry run into a folder that requires review says so, as import's dry run does.
func TestUpdateDryRunIntoAReviewFolder(t *testing.T) {
	env, reg, _, stdout, stderr := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n"), folder: "reviewed"})
	if code := run(env, "update", "pdf", "--dry-run"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := "would update pdf v1 → v2 from " + updateLabel + "\n  (folder reviewed requires review: a reviewer must approve the version)\n  + n.md\n"
	if got := stdout.String(); got != want {
		t.Errorf("stdout %q", got)
	}
	if len(puts(reg)) != 0 {
		t.Errorf("puts %+v", puts(reg))
	}
}

func TestUpdateWaitingForReview(t *testing.T) {
	commit := newCommit
	env, reg, g, stdout, stderr := updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n"), pending: &commit})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if stdout.String() != "pdf: update from "+updateLabel+" is waiting for review\n" || stderr.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
	if len(puts(reg)) != 0 || g.TarballRequests() != 0 {
		t.Errorf("%d downloads, puts %+v", g.TarballRequests(), puts(reg))
	}
	// "up to date" is checked first.
	env, _, _, stdout, _ = updateEnv(t, updateSetup{versions: map[int]files{1: filesA}, syncedCommit: newCommit, upstream: filesA, pending: &commit})
	if code := run(env, "update", "pdf"); code != 0 || stdout.String() != "pdf is up to date ("+updateLabel+")\n" {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
}

func TestUpdatePendingAnswer(t *testing.T) {
	env, reg, _, stdout, stderr := updateEnv(t, updateSetup{
		versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n"), putAnswer: "ArtifactVersionResponse.pending",
	})
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if got := stdout.String(); got != "submitted pdf v1 → pending review from "+updateLabel+"\n  + n.md\n" {
		t.Errorf("stdout %q", got)
	}
	if len(puts(reg)) != 1 {
		t.Errorf("puts %+v", puts(reg))
	}
}

func TestUpdateNeverPublished(t *testing.T) {
	other := oldCommit
	p := updateSetup{synced: intp(0), upstream: filesA, pending: &other, putAnswer: "ArtifactVersionResponse.pending"}
	env, reg, _, stdout, stderr := updateEnv(t, p)
	if code := run(env, "update", "pdf", "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d, stderr %q", code, stderr)
	}
	if got := stdout.String(); got != "would update pdf v0 → v1 from "+updateLabel+"\n  + SKILL.md\n  + reference/old.md\n" {
		t.Errorf("dry run stdout %q", got)
	}
	stdout.Reset()
	if code := run(env, "update", "pdf"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	put := puts(reg)[0]
	want := map[string]string{"baseVersion": "0", "keep": "[]", "sourceCommit": newCommit, "message": "update from " + updateLabel}
	if !maps.Equal(put.Fields, want) || len(put.Files) != 2 || string(put.Files["reference/old.md"]) != "old" {
		t.Errorf("fields %v files %q", put.Fields, put.Files)
	}
	if got := stdout.String(); got != "submitted pdf v0 → pending review from "+updateLabel+"\n  + SKILL.md\n  + reference/old.md\n" {
		t.Errorf("stdout %q", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr)
	}
	for _, r := range reg.Requests() {
		if strings.Contains(r.Path, "/versions/") {
			t.Errorf("read a version of a never-published skill: %s", r.Path)
		}
	}
}
