package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

// answerChecks answers requests for content checks with the fixture, or with status when it is an
// error; next answers the rest.
func answerChecks(t *testing.T, status int, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.HasSuffix(r.URL.Path, "/checks"):
			next(w, r)
		case status != 200:
			clitest.Fail(w, status, "internal", "boom\x1b")
		default:
			clitest.JSON(w, 200, clitest.Fixture(t, "ContentChecks"))
		}
	}
}

// checksOf are the queries of the requests for content checks.
func checksOf(reg *clitest.Registry) []string {
	var out []string
	for _, r := range reg.Requests() {
		if strings.HasSuffix(r.Path, "/checks") {
			out = append(out, r.Path+"?"+r.RawQuery)
		}
	}
	return out
}

const wantChecks = "warning: content checks of x: 1 high, 11 warning(s); read the files before you use them\n" +
	"  high SKILL.md:7: text direction control (U+202E) (bidi-control)\n" +
	"  warning a[U+200B]b.txt: the file name has a zero-width character (U+200B) (zero-width)\n" +
	"  warning scripts/setup.sh:1: a download piped into a shell (download-to-shell)\n"

func TestInstallWarnsOfContentChecks(t *testing.T) {
	s := skillRegistry{versions: map[int]files{1: skillV1}}
	env, _, _, stderr := installEnv(t, s)
	reg := withRegistry(t, env, answerChecks(t, 200, s.handler(t)))
	if code := run(env, "install", "x"); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if got := stderr.String(); !strings.HasPrefix(got, wantChecks) || !strings.HasSuffix(got, "setup.sh:8: a download piped into a shell (download-to-shell)\n  and 2 more\n") {
		t.Errorf("stderr %q", got)
	}
	if got := checksOf(reg); len(got) != 1 || got[0] != "/api/artifacts/skill/x/checks?version=1" {
		t.Errorf("requests %q", got)
	}
	// what is installed already was warned of
	stderr.Reset()
	if code := run(env, "install", "x"); code != 0 || stderr.Len() != 0 || len(checksOf(reg)) != 1 {
		t.Errorf("again: exit %d, stderr %q", code, stderr)
	}
}

func TestInstallWithoutReadableChecks(t *testing.T) {
	s := skillRegistry{versions: map[int]files{1: skillV1}}
	for status, want := range map[int]string{
		404: "", // a registry older than the checks
		500: "warning: cannot read the content checks of x: boom?\n",
	} {
		env, _, stdout, stderr := installEnv(t, s)
		withRegistry(t, env, answerChecks(t, status, s.handler(t)))
		if code := run(env, "install", "x"); code != 0 || !strings.HasPrefix(stdout.String(), "installed x v1") {
			t.Errorf("%d: exit %d, stdout %q", status, code, stdout)
		}
		if got := stderr.String(); got != want {
			t.Errorf("%d: stderr %q", status, got)
		}
	}
}

func TestImportAndUpdateWarnOfContentChecks(t *testing.T) {
	const want = "warning: content checks of pdf: 0 high, 1 warning(s); read the files before you use them\n" +
		"  warning SKILL.md:3: asks to ignore earlier instructions (override-phrase)\n"
	env, _, _, stdout, stderr := importEnv(t, importRegistry{answer: "ArtifactVersionResponse.published.checks"}, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 0 || !strings.HasPrefix(stdout.String(), "created pdf v1") {
		t.Fatalf("import: exit %d, stdout %q", code, stdout)
	}
	if stderr.String() != want {
		t.Errorf("import: stderr %q", stderr)
	}
	env, _, _, stdout, stderr = updateEnv(t, updateSetup{
		versions: map[int]files{1: filesA}, upstream: with(filesA, "n.md", "n"), putAnswer: "ArtifactVersionResponse.published.checks",
	})
	if code := run(env, "update", "pdf"); code != 0 || !strings.HasPrefix(stdout.String(), "updated pdf v1") {
		t.Fatalf("update: exit %d, stdout %q", code, stdout)
	}
	if stderr.String() != want {
		t.Errorf("update: stderr %q", stderr)
	}
}

func TestImportShowsARefusalByTheChecks(t *testing.T) {
	env, _, _, _, stderr := importEnv(t, importRegistry{refuse: func(_ string, w http.ResponseWriter) bool {
		clitest.Fail(w, 422, "content_refused", "refused by the content checks: SKILL.md:7: U+202E (bidi-control)")
		return true
	}}, nil)
	if code := run(env, "import", "o/r", "--skill", "pdf"); code != 1 || !strings.Contains(stderr.String(), "refused by the content checks: SKILL.md:7: U+202E") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestPrintChecksSaysNothingWhenClean(t *testing.T) {
	env, stdout, stderr := newTestEnv(t, nil)
	printChecks(env, "x", nil)
	printChecks(env, "x", &registry.Checks{})
	if stdout.Len()+stderr.Len() != 0 {
		t.Errorf("printed %q %q", stdout, stderr)
	}
}

func TestVisible(t *testing.T) {
	if got := visible("a\u202E\U000E0041\uFE01\u2028\x1bb\u3164\u00E9"); got != "a[U+202E][U+E0041][U+FE01][U+2028]?b[U+3164]\u00E9" {
		t.Errorf("got %q", got)
	}
}

func TestSubagentInstallAndUpdateWarnOfContentChecks(t *testing.T) {
	h := newSubagentHarness(t, map[string]*agentDef{"x": agent("x")})
	h.reg = withRegistry(t, h.env, answerChecks(t, 200, h.fake.handler))
	h.mustRun(withA("install", "x")...)
	if got := h.stderr.String(); !strings.HasPrefix(got, wantChecks) {
		t.Errorf("install: stderr %q", got)
	}
	h.fake.agents["x"].version = 2
	h.mustRun("update")
	if got := h.stderr.String(); !strings.HasPrefix(got, wantChecks) {
		t.Errorf("update: stderr %q", got)
	}
	got := checksOf(h.reg)
	if len(got) != 2 || got[0] != "/api/artifacts/subagent/x/checks?version=1" || got[1] != "/api/artifacts/subagent/x/checks?version=2" {
		t.Errorf("requests %q", got)
	}
}
