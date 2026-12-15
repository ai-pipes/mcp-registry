package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

// loggedIn is a test env with a saved connection to https://r.example and a fake registry
// answering h.
func loggedIn(t *testing.T, h http.HandlerFunc) (env *Env, reg *clitest.Registry, stdout, stderr *bytes.Buffer) {
	t.Helper()
	env, stdout, stderr = newTestEnv(t, nil)
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	return env, withRegistry(t, env, h), stdout, stderr
}

func summaries(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		page := clitest.Fixture(t, "ArtifactList.skills")
		list := clitest.Items(t, page)
		list[0]["description"] = "evil \x1b[31mred\nline\tend"
		list[1]["slug"] = "br\u009band"
		clitest.JSON(w, 200, page)
	}
}

func TestList(t *testing.T) {
	env, reg, stdout, stderr := loggedIn(t, summaries(t))
	if code := Run(context.Background(), []string{"list"}, env); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	want := "pdf\tv3\tgeneral\tevil ?[31mred?line?end\n" + "br?and\t-\tdesign\tBrand guidelines\n"
	if stdout.String() != want {
		t.Fatalf("stdout %q, want %q", stdout, want)
	}
	if code := Run(context.Background(), []string{"list", "--folder", "eng"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	reqs := reg.Requests()
	if reqs[0].Path != "/api/artifacts/skill" || reqs[0].RawQuery != "limit=500" || reqs[1].RawQuery != "folder=eng&limit=500" {
		t.Fatalf("requests %+v", reqs)
	}
	if code := Run(context.Background(), []string{"list", "x"}, env); code != 2 {
		t.Fatalf("list x: exit %d", code)
	}
}

func TestListWithTheEnvironmentConnection(t *testing.T) {
	env, stdout, stderr := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://ci.example/", "SKILLS_REGISTRY_TOKEN": "sk_ci"})
	reg := withRegistry(t, env, summaries(t))
	if code := Run(context.Background(), []string{"list"}, env); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if r := reg.Requests()[0]; r.Header.Get("Authorization") != "Bearer sk_ci" || r.Path != "/api/artifacts/skill" {
		t.Fatalf("request %+v", r)
	}
	if !strings.HasPrefix(stdout.String(), "pdf\tv3\t") {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestListWithoutALogin(t *testing.T) {
	for _, args := range [][]string{{"list"}, {"search", "pdf"}} {
		env, _, stderr := newTestEnv(t, nil)
		if code := Run(context.Background(), args, env); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
		if !strings.HasPrefix(stderr.String(), "error: not logged in: run skills-registry login <url>\n"+usageFirstLine) {
			t.Fatalf("%v: stderr %q", args, stderr)
		}
	}
}

func TestSearch(t *testing.T) {
	env, reg, stdout, stderr := loggedIn(t, summaries(t))
	if code := Run(context.Background(), []string{"search", "a", "b", "--folder", "eng"}, env); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	r := reg.Requests()[0]
	q, _ := url.ParseQuery(r.RawQuery)
	if r.Path != "/api/artifacts/skill" || q.Get("q") != "a b" || q.Get("folder") != "eng" || len(q) != 2 {
		t.Fatalf("request %s?%s", r.Path, r.RawQuery)
	}
	if !strings.HasPrefix(stdout.String(), "pdf\tv3\tgeneral\t") {
		t.Fatalf("stdout %q", stdout)
	}
	for _, args := range [][]string{{"search"}, {"search", "  "}, {"search", " ", ""}} {
		stderr.Reset()
		if code := Run(context.Background(), args, env); code != 2 {
			t.Fatalf("%q: exit %d", args, code)
		}
		if len(args) > 1 && !strings.HasPrefix(stderr.String(), "error: missing search query\n") {
			t.Fatalf("%q: stderr %q", args, stderr)
		}
	}
	if n := len(reg.Requests()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
}

// An old token after the cutover (Review Focus 2): the server's text, a hint to log in again,
// exit 1, and the config untouched.
func TestUnauthorizedHint(t *testing.T) {
	env, _, stdout, stderr := loggedIn(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.Fail(w, 401, "unauthenticated", "invalid token")
	})
	before, err := os.ReadFile(configFile(env))
	if err != nil {
		t.Fatal(err)
	}
	if code := Run(context.Background(), []string{"list"}, env); code != 1 {
		t.Fatalf("exit %d", code)
	}
	want := "error: invalid token\nhint: run skills-registry login https://r.example again with a token from this server\n"
	if stderr.String() != want || stdout.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
	after, err := os.ReadFile(configFile(env))
	if err != nil || string(after) != string(before) {
		t.Fatalf("the config changed: %q, %v", after, err)
	}
}

// Only a 401 gets the hint; other refusals are printed as sent.
func TestOtherRefusalsGetNoHint(t *testing.T) {
	env, _, _, stderr := loggedIn(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.Fail(w, 403, "forbidden", "not \x1b[1myours")
	})
	if code := Run(context.Background(), []string{"list"}, env); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "error: not ?[1myours\n" {
		t.Fatalf("stderr %q", stderr)
	}
}
