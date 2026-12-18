package github

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

var maxLimits = Limits{CompressedBytes: 209715200, UnpackedBytes: 1073741824}

func skillMd(name string) string {
	return "---\nname: " + name + "\ndescription: About " + name + "\n---\n# " + name + "\n"
}

var anthropics = map[string]string{
	"README.md":                                "# skills",
	"skills/mcp-builder/SKILL.md":              skillMd("mcp-builder"),
	"skills/mcp-builder/reference/protocol.md": "protocol",
	"skills/mcp-builder/scripts/run.sh":        "#!/bin/sh",
	"skills/pdf/SKILL.md":                      skillMd("pdf"),
	"skills/pdf/forms.md":                      "forms",
}

const root = "anthropics-skills-c0ffee"

var link = &tar.Header{Typeflag: tar.TypeSymlink, Name: root + "/skills/mcp-builder/scripts/link", Linkname: "../reference"}

// fakeGitHub serves anthropics/skills (default branch main at sha) with the files and extra members.
func fakeGitHub(t *testing.T, files map[string]string, extra ...*tar.Header) (*clitest.GitHub, *Client) {
	t.Helper()
	g := clitest.NewGitHub(t)
	g.AddRepo("anthropics/skills", "main")
	g.AddCommit("anthropics/skills", "main", sha, clitest.Tarball(t, root, files, extra...))
	return g, NewClient(g.URL, "", userAgent, g.Client())
}

func source(t *testing.T, raw string) Target {
	t.Helper()
	target, err := ParseSource(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func at(path string) Target { return Target{Repo: "anthropics/skills", Path: &path} }

func TestFetchSkill(t *testing.T) {
	ctx := context.Background()

	t.Run("owner/repo and a name: the directory found by name, with subdirectories", func(t *testing.T) {
		g, _ := fakeGitHub(t, anthropics, link)
		c := NewClient(g.URL, "ghp_x", userAgent, g.Client())
		s, err := FetchSkill(ctx, c, source(t, "anthropics/skills"), "mcp-builder", maxLimits)
		if err != nil {
			t.Fatal(err)
		}
		if s.Repo != "anthropics/skills" || s.Ref != nil || s.Path != "skills/mcp-builder" || s.Commit != sha || s.Name != "mcp-builder" || s.Description != "About mcp-builder" {
			t.Fatalf("skill = %+v", s)
		}
		if !slices.Equal(s.Skipped, []string{"scripts/link"}) || !slices.Equal(keys(s.Files), []string{"SKILL.md", "reference/protocol.md", "scripts/run.sh"}) {
			t.Fatalf("files %q, skipped %q", keys(s.Files), s.Skipped)
		}
		var paths []string
		for _, r := range g.Requests() {
			paths = append(paths, r.Path)
		}
		if !slices.Equal(paths, []string{"/repos/anthropics/skills", "/repos/anthropics/skills/commits/main", "/repos/anthropics/skills/tarball/" + sha}) {
			t.Fatalf("requests = %q", paths)
		}
	})

	t.Run("a URL with a path reads exactly that directory at the ref", func(t *testing.T) {
		_, c := fakeGitHub(t, anthropics)
		s, err := FetchSkill(ctx, c, source(t, "https://github.com/anthropics/skills/tree/main/skills/pdf"), "", maxLimits)
		if err != nil || s.Path != "skills/pdf" || s.Ref == nil || *s.Ref != "main" || s.Name != "pdf" || !slices.Equal(keys(s.Files), []string{"SKILL.md", "forms.md"}) {
			t.Fatalf("= %+v, %v", s, err)
		}
	})

	t.Run("a repository URL takes the root SKILL.md and every file", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"SKILL.md": skillMd("root-skill"), "docs/a.md": "a"})
		s, err := FetchSkill(ctx, c, source(t, "https://github.com/anthropics/skills"), "", maxLimits)
		if err != nil || s.Path != "" || s.Name != "root-skill" || !slices.Equal(keys(s.Files), []string{"SKILL.md", "docs/a.md"}) {
			t.Fatalf("= %+v, %v", s, err)
		}
	})

	t.Run("a root skill found by name gets all files, from the one download", func(t *testing.T) {
		g, c := fakeGitHub(t, map[string]string{"SKILL.md": skillMd("root-skill"), "docs/a.md": "a"})
		s, err := FetchSkill(ctx, c, source(t, "anthropics/skills"), "root-skill", maxLimits)
		if err != nil || s.Path != "" || !slices.Equal(keys(s.Files), []string{"SKILL.md", "docs/a.md"}) {
			t.Fatalf("= %+v, %v", s, err)
		}
		if n := g.TarballRequests(); n != 1 {
			t.Fatalf("%d downloads", n)
		}
	})

	t.Run("ambiguous, not found, and no name", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"a/x/SKILL.md": skillMd("x"), "b/y/SKILL.md": skillMd("x")})
		target := source(t, "anthropics/skills")
		if _, err := FetchSkill(ctx, c, target, "x", maxLimits); err == nil || err.Error() != `skill "x" is ambiguous: a/x, b/y; pass a URL with the path` {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, target, "zzz", maxLimits); err == nil || err.Error() != `skill "zzz" not found in anthropics/skills` {
			t.Fatalf("err = %v", err)
		}
		var u *usage.Error
		if _, err := FetchSkill(ctx, c, target, "", maxLimits); !errors.As(err, &u) || u.Msg != "pass --skill <name> or a URL with the path to the skill" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a root skill and another with the same name", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"SKILL.md": skillMd("x"), "b/SKILL.md": skillMd("x")})
		if _, err := FetchSkill(ctx, c, source(t, "anthropics/skills"), "x", maxLimits); err == nil || err.Error() != `skill "x" is ambiguous: ., b; pass a URL with the path` {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a name matching only a directory hints the skill it holds", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"skills/react-best-practices/SKILL.md": skillMd("vercel-react-best-practices"), "skills/pdf/SKILL.md": skillMd("pdf")})
		hint := `skill "react-best-practices" not found in anthropics/skills; directory skills/react-best-practices holds skill "vercel-react-best-practices"; pass --skill vercel-react-best-practices`
		target := source(t, "anthropics/skills")
		if _, err := FetchSkill(ctx, c, target, "react-best-practices", maxLimits); err == nil || err.Error() != hint {
			t.Fatalf("err = %v", err)
		}
		got, err := FetchSkills(ctx, c, target, []string{"pdf", "react-best-practices"}, maxLimits)
		if err != nil || len(got) != 2 || got[0].Skill == nil || got[0].Skill.Name != "pdf" || got[1].Err == nil || got[1].Err.Error() != hint {
			t.Fatalf("= %+v, %v", got, err)
		}
	})

	t.Run("several directories matching the name, ignoring case, are all listed", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{
			"b/Deploy/SKILL.md":  skillMd("deploy-b"),
			"a/deploy/SKILL.md":  skillMd("deploy-a"),
			"c/deploy/README.md": "no skill",
			"deploy-x/SKILL.md":  skillMd("other"),
		})
		want := `skill "deploy" not found in anthropics/skills; directories a/deploy holds "deploy-a", b/Deploy holds "deploy-b"; pass --skill with one of these names`
		if _, err := FetchSkill(ctx, c, source(t, "anthropics/skills"), "deploy", maxLimits); err == nil || err.Error() != want {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("without a matching directory the message has no hint", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"SKILL.md": skillMd("root"), "skills/pdf/SKILL.md": skillMd("pdf"), "skills/broken/SKILL.md": "# no frontmatter"})
		got, err := FetchSkills(ctx, c, source(t, "anthropics/skills"), []string{"nope", "broken"}, maxLimits)
		if err != nil || got[0].Err.Error() != `skill "nope" not found in anthropics/skills` || got[1].Err.Error() != `skill "broken" not found in anthropics/skills` {
			t.Fatalf("= %+v, %v", got, err)
		}
	})

	t.Run("the registry limits, with the file path", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"s/SKILL.md": skillMd("s"), "s/huge.bin": strings.Repeat("x", 1048577)})
		if _, err := FetchSkill(ctx, c, source(t, "anthropics/skills"), "s", maxLimits); err == nil || err.Error() != "huge.bin is 1048577 bytes; the registry allows at most 1048576" {
			t.Fatalf("err = %v", err)
		}
		many := map[string]string{"s/SKILL.md": skillMd("s")}
		for i := range 500 {
			many[fmt.Sprintf("s/f%03d", i)] = "x"
		}
		_, c = fakeGitHub(t, many)
		if _, err := FetchSkill(ctx, c, at("s"), "", maxLimits); err == nil || err.Error() != "skill has 501 files; the registry allows at most 500" {
			t.Fatalf("err = %v", err)
		}
		big := map[string]string{"s/SKILL.md": skillMd("s")}
		for i := range 11 {
			big[fmt.Sprintf("s/f%d", i)] = strings.Repeat("x", 1000000)
		}
		_, c = fakeGitHub(t, big)
		if _, err := FetchSkill(ctx, c, at("s"), "", maxLimits); err == nil || !strings.HasPrefix(err.Error(), "skill is 110000") || !strings.HasSuffix(err.Error(), " bytes; the registry allows at most 10485760") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a directory without SKILL.md or frontmatter, or with another name", func(t *testing.T) {
		_, c := fakeGitHub(t, map[string]string{"empty/readme.md": "x", "bad/SKILL.md": "# no frontmatter", "other/SKILL.md": skillMd("other")})
		if _, err := FetchSkill(ctx, c, at("empty"), "", maxLimits); err == nil || err.Error() != "no SKILL.md in anthropics/skills/empty" {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, at(""), "", maxLimits); err == nil || err.Error() != "no SKILL.md in anthropics/skills" {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, at("bad"), "", maxLimits); err == nil || err.Error() != "SKILL.md in anthropics/skills/bad has no frontmatter with name and description" {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, at("other"), "pdf", maxLimits); err == nil || err.Error() != `the skill in anthropics/skills/other is named "other", not "pdf"` {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("GitHub failures pass on", func(t *testing.T) {
		_, c := fakeGitHub(t, anthropics)
		if _, err := FetchSkill(ctx, c, Target{Repo: "nobody/nothing"}, "x", maxLimits); err == nil || err.Error() != "repository or ref not found: nobody/nothing" {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, Target{Repo: "nobody/nothing", Path: ptr("")}, "", maxLimits); err == nil {
			t.Fatal("no error")
		}
		g := clitest.NewGitHub(t)
		g.AddRepo("o/r", "main")
		g.AddCommit("o/r", "main", sha, []byte("not a tarball"))
		c = NewClient(g.URL, "", userAgent, g.Client())
		if _, err := FetchSkills(ctx, c, Target{Repo: "o/r"}, []string{"x"}, maxLimits); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, Target{Repo: "o/r", Path: ptr("")}, "", maxLimits); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a download cut short", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/tarball/") {
				w.Header().Set("Content-Length", "1000")
				_, _ = w.Write([]byte("0123456789"))
				return
			}
			_, _ = w.Write([]byte(sha))
		}))
		t.Cleanup(srv.Close)
		c := NewClient(srv.URL, "", userAgent, srv.Client())
		if _, err := FetchSkills(ctx, c, Target{Repo: "o/r", Ref: ptr("main")}, []string{"x"}, maxLimits); err == nil || err.Error() != "invalid tarball: unexpected EOF" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("the download stops at the compressed limit and leaves no temporary file", func(t *testing.T) {
		tmp := t.TempDir()
		_, c := fakeGitHub(t, anthropics)
		c = c.WithTempDir(tmp)
		if _, err := FetchSkill(ctx, c, at("skills/pdf"), "", Limits{CompressedBytes: 100, UnpackedBytes: 1 << 30}); err == nil || err.Error() != "tarball exceeds 100 bytes" {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkill(ctx, c, at("skills/pdf"), "", maxLimits); err != nil {
			t.Fatal(err)
		}
		if _, err := FetchSkills(ctx, c, source(t, "anthropics/skills"), []string{"pdf"}, maxLimits); err != nil {
			t.Fatal(err)
		}
		left, _ := filepath.Glob(filepath.Join(tmp, "*"))
		if len(left) != 0 {
			t.Fatalf("left behind: %q", left)
		}
	})

	t.Run("an extraction failing after the download leaves no temporary file", func(t *testing.T) {
		tmp := t.TempDir()
		g := clitest.NewGitHub(t)
		g.AddRepo("o/r", "main")
		g.AddCommit("o/r", "main", sha, []byte("not a tarball"))
		c := NewClient(g.URL, "", userAgent, g.Client()).WithTempDir(tmp)
		if _, err := FetchSkill(ctx, c, Target{Repo: "o/r", Path: ptr("")}, "", maxLimits); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
		if _, err := FetchSkills(ctx, c, Target{Repo: "o/r"}, []string{"x"}, maxLimits); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
		if g.TarballRequests() != 2 {
			t.Fatalf("%d downloads", g.TarballRequests())
		}
		if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
			t.Fatalf("left behind: %q", left)
		}
	})

	// main cancels the context on Ctrl-C (signal.NotifyContext): a download in progress stops
	// and its temporary file is removed. The context is cancelled once the first bytes of the
	// tarball have been read, so the cancellation lands inside the copy to the temporary file. The
	// error is the cancellation itself, not an "invalid tarball". The temporary file goes to the
	// client's directory (cli.Env.TempDir), never to the process's TMPDIR.
	t.Run("a cancelled download stops and leaves no temporary file", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.URL.Path, "/tarball/") {
				_, _ = w.Write([]byte(sha))
				return
			}
			w.Header().Set("Content-Length", "1000000")
			_, _ = w.Write([]byte("0123456789"))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(release) }) // runs first: the handler returns before Close waits
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		hc := srv.Client()
		base := hc.Transport
		hc.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			res, err := base.RoundTrip(r)
			if err == nil && strings.Contains(r.URL.Path, "/tarball/") {
				res.Body = &cancelOnRead{ReadCloser: res.Body, cancel: cancel}
			}
			return res, err
		})
		c := NewClient(srv.URL, "", userAgent, hc).WithTempDir(tmp)
		_, err := FetchSkill(cctx, c, Target{Repo: "o/r", Ref: ptr("main"), Path: ptr("")}, "", maxLimits)
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "invalid tarball") {
			t.Fatalf("err = %v", err)
		}
		if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
			t.Fatalf("left behind: %q", left)
		}
	})

	t.Run("no temporary directory", func(t *testing.T) {
		_, c := fakeGitHub(t, anthropics)
		c = c.WithTempDir(filepath.Join(t.TempDir(), "missing"))
		if _, err := FetchSkill(ctx, c, at("skills/pdf"), "", maxLimits); err == nil {
			t.Fatal("no error")
		}
	})

	t.Run("the temporary file is made in the client's directory, whatever TMPDIR says", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
		tmp := t.TempDir()
		_, c := fakeGitHub(t, anthropics)
		if _, err := FetchSkill(ctx, c.WithTempDir(tmp), at("skills/pdf"), "", maxLimits); err != nil {
			t.Fatal(err)
		}
		if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
			t.Fatalf("left behind: %q", left)
		}
	})
}

func TestFetchSkillsDownloadsOnce(t *testing.T) {
	files := map[string]string{
		"skills/fe/SKILL.md":        skillMd("frontend-design"),
		"skills/fe/guide/colors.md": "colors",
		"skills/fe/LICENSE":         "MIT",
		"skills/ui/SKILL.md":        skillMd("ui-kit"),
		"skills/ui/a.md":            "a",
	}
	for p, c := range anthropics {
		files[p] = c
	}
	g, c := fakeGitHub(t, files, link)
	names := []string{"pdf", "frontend-design", "nope", "ui-kit", "mcp-builder"}
	got, err := FetchSkills(context.Background(), c, source(t, "anthropics/skills"), names, maxLimits)
	if err != nil {
		t.Fatal(err)
	}
	type view struct {
		Path, Commit string
		Files        []string
	}
	var views []any
	for _, r := range got {
		if r.Err != nil {
			views = append(views, r.Err.Error())
		} else {
			views = append(views, view{r.Skill.Path, r.Skill.Commit, keys(r.Skill.Files)})
		}
	}
	want := []any{
		view{"skills/pdf", sha, []string{"SKILL.md", "forms.md"}},
		view{"skills/fe", sha, []string{"LICENSE", "SKILL.md", "guide/colors.md"}},
		`skill "nope" not found in anthropics/skills`,
		view{"skills/ui", sha, []string{"SKILL.md", "a.md"}},
		view{"skills/mcp-builder", sha, []string{"SKILL.md", "reference/protocol.md", "scripts/run.sh"}},
	}
	if !reflect.DeepEqual(views, want) {
		t.Fatalf("got  %v\nwant %v", views, want)
	}
	if n := g.TarballRequests(); n != 1 {
		t.Fatalf("%d tarball downloads, want 1", n)
	}
	commits := 0
	for _, r := range g.Requests() {
		if strings.Contains(r.Path, "/commits/") {
			commits++
		}
	}
	if commits != 1 {
		t.Fatalf("%d commit lookups", commits)
	}
}

func TestFetchSkillSkipsPathsTheRegistryWouldChange(t *testing.T) {
	multibyte := strings.Repeat("é", 100)
	tgz := map[string]string{
		"skills/pdf/SKILL.md":                                skillMd("pdf"),
		"skills/pdf/ok/a.md":                                 "a",
		`skills/pdf/a\b`:                                     "b",
		"skills/pdf/x/./y":                                   "c",
		"skills/pdf/a//b.md":                                 "d",
		"skills/pdf/" + strings.Repeat("x", 101):             "e",
		"skills/pdf/cr\rname":                                "f",
		"skills/pdf/" + multibyte:                            "g",
		"skills/pdf/deep/" + strings.Repeat("p/", 125) + "q": "h",
	}
	_, c := fakeGitHub(t, tgz)
	s, err := FetchSkill(context.Background(), c, at("skills/pdf"), "", maxLimits)
	if err != nil {
		t.Fatal(err)
	}
	if k := keys(s.Files); !slices.Equal(k, []string{"SKILL.md", "ok/a.md", multibyte}) {
		t.Fatalf("files = %q", k)
	}
	skipped := slices.Sorted(slices.Values(s.Skipped))
	want := slices.Sorted(slices.Values([]string{`a\b`, "x/./y", "a//b.md", strings.Repeat("x", 101), "cr\rname", "deep/" + strings.Repeat("p/", 125) + "q"}))
	if !slices.Equal(skipped, want) {
		t.Fatalf("skipped = %q", skipped)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// cancelOnRead cancels a context once some bytes have been read.
type cancelOnRead struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnRead) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	if n > 0 {
		c.cancel()
	}
	return n, err
}
