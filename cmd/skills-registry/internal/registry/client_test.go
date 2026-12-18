package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/registry"
)

const userAgent = "skills-registry/3.0.0"

func newClient(reg *clitest.Registry) *registry.Client {
	// The trailing slashes of the base URL are dropped.
	return registry.New(reg.URL+"//", "sk_t", userAgent, reg.Client())
}

func TestClientSendsOnlyTheBearer(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.JSON(w, 200, clitest.FixtureList(t, "FolderView.list"))
	})
	hc := reg.Client()
	hc.Jar = cookieJar{} // a jar on the given client is not used: the registry gets no cookie
	c := registry.New(reg.URL, "sk_t", userAgent, hc)
	if _, err := c.ListFolders(context.Background(), "active"); err != nil {
		t.Fatal(err)
	}
	r := reg.Requests()[0]
	if got := r.Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer sk_t" {
		t.Errorf("Authorization = %q", got)
	}
	if got := r.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	if got := r.Header.Get("User-Agent"); got != userAgent {
		t.Errorf("User-Agent = %q", got)
	}
	for _, h := range []string{"Cookie", "Origin"} {
		if v, ok := r.Header[h]; ok {
			t.Errorf("%s sent: %q", h, v)
		}
	}
}

// cookieJar would give every request a cookie.
type cookieJar struct{}

func (cookieJar) SetCookies(*url.URL, []*http.Cookie) {}
func (cookieJar) Cookies(*url.URL) []*http.Cookie {
	return []*http.Cookie{{Name: "session", Value: "s", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}}
}

func TestListFolders(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.JSON(w, 200, clitest.FixtureList(t, "FolderView.list"))
	})
	got, err := newClient(reg).ListFolders(context.Background(), "active")
	if err != nil {
		t.Fatal(err)
	}
	want := []registry.Folder{
		{Slug: "general", Name: "General", Status: "active", Review: "none", CanPublish: true},
		{Slug: "reviewed", Name: "Reviewed", Status: "active", Review: "required", CanPublish: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("folders = %+v", got)
	}
	if r := reg.Requests()[0]; r.Method != "GET" || r.Path != "/api/folders" || r.RawQuery != "status=active" {
		t.Fatalf("request %s %s?%s", r.Method, r.Path, r.RawQuery)
	}
}

func TestList(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.JSON(w, 200, clitest.Fixture(t, "ArtifactList.skills"))
	})
	c := newClient(reg)
	got, err := c.List(context.Background(), registry.KindSkill, registry.ListQuery{Folder: "design", Q: "pdf tools", Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	three, score := 3, 0.42
	want := []registry.Summary{
		{Kind: registry.KindSkill, Slug: "pdf", Name: "pdf", Description: "Work with PDF files", Status: "active", Folder: registry.FolderRef{Slug: "general", Name: "General"}, Version: &three},
		{Kind: registry.KindSkill, Slug: "brand", Name: "brand", Description: "Brand guidelines", Status: "active", Folder: registry.FolderRef{Slug: "design", Name: "Design"}, HasPending: true, Score: &score},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries = %+v", got)
	}
	if _, err := c.List(context.Background(), registry.KindSubagent, registry.ListQuery{}); err != nil {
		t.Fatal(err)
	}
	reqs := reg.Requests()
	if reqs[0].Path != "/api/artifacts/skill" || reqs[0].RawQuery != "folder=design&q=pdf+tools&status=all" {
		t.Errorf("first request %s?%s", reqs[0].Path, reqs[0].RawQuery)
	}
	if reqs[1].Path != "/api/artifacts/subagent" || reqs[1].RawQuery != "limit=500" {
		t.Errorf("second request %s?%s", reqs[1].Path, reqs[1].RawQuery)
	}
}

func TestListFollowsCursorsToTheLastPage(t *testing.T) {
	pages := map[string]string{
		"":   `{"artifacts":[{"slug":"a"},{"slug":"b"}],"nextCursor":"c1"}`,
		"c1": `{"artifacts":[{"slug":"c"}],"nextCursor":"c2"}`,
		"c2": `{"artifacts":[{"slug":"d"}]}`,
	}
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		clitest.JSON(w, 200, json.RawMessage(pages[r.URL.Query().Get("cursor")]))
	})
	got, err := newClient(reg).List(context.Background(), registry.KindSkill, registry.ListQuery{Folder: "eng", Status: "all"})
	if err != nil || len(got) != 4 || got[0].Slug != "a" || got[3].Slug != "d" {
		t.Fatalf("list = %+v, %v", got, err)
	}
	var queries []string
	for _, r := range reg.Requests() {
		queries = append(queries, r.RawQuery)
	}
	want := []string{"folder=eng&limit=500&status=all", "cursor=c1&folder=eng&limit=500&status=all", "cursor=c2&folder=eng&limit=500&status=all"}
	if !reflect.DeepEqual(queries, want) {
		t.Fatalf("queries %q, want %q", queries, want)
	}
}

// A list is whole or an error, never what was read before something went wrong.
func TestListIsNeverCutShort(t *testing.T) {
	first := `{"artifacts":[{"slug":"a"}],"nextCursor":"c1"}`
	for name, second := range map[string]string{
		"the same page again":        first,
		"an empty page that goes on": `{"artifacts":[],"nextCursor":"c2"}`,
		"no page":                    `{}`,
		"a bare array":               `[{"slug":"b"}]`,
		"a refusal":                  "",
	} {
		t.Run(name, func(t *testing.T) {
			reg := clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Get("cursor") == "":
					clitest.JSON(w, 200, json.RawMessage(first))
				case second == "":
					clitest.Fail(w, 500, "internal", "Internal error")
				default:
					clitest.JSON(w, 200, json.RawMessage(second))
				}
			})
			got, err := newClient(reg).List(context.Background(), registry.KindSkill, registry.ListQuery{})
			if err == nil || got != nil {
				t.Fatalf("list = %+v, %v", got, err)
			}
			if n := len(reg.Requests()); n != 2 {
				t.Fatalf("%d requests", n)
			}
		})
	}
}

func TestGet(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/artifacts/skill/pdf":
			clitest.JSON(w, 200, clitest.Fixture(t, "ArtifactView.skill"))
		case "/api/artifacts/subagent/devops":
			clitest.JSON(w, 200, clitest.Fixture(t, "ArtifactView.subagent"))
		default:
			clitest.Fail(w, 404, "not_found", "no such artifact")
		}
	})
	c := newClient(reg)
	a, err := c.Get(context.Background(), registry.KindSkill, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	two := 2
	if a.Slug != "pdf" || *a.Version != 2 || a.Pending != nil || a.Current == nil || *a.Current.Number != 2 ||
		a.Current.State != "published" || a.Current.BaseVersion != 1 || *a.Current.SourceCommit != strings.Repeat("1", 40) ||
		*a.Current.AuthorName != "Ann" || *a.Current.Message != "update from upstream" {
		t.Fatalf("artifact = %+v, current %+v", a, a.Current)
	}
	if a.Entry == nil || a.Entry.Path != "SKILL.md" || !strings.HasPrefix(a.Entry.Content, "---\nname: pdf\n") {
		t.Fatalf("entry = %+v", a.Entry)
	}
	if want := (registry.Source{Host: "github.com", Repo: "acme/skills", Path: "skills/pdf", SyncedVersion: two}); !reflect.DeepEqual(*a.Source, want) {
		t.Fatalf("source = %+v", *a.Source)
	}
	if got := a.Current.Manifest(); len(got) != 2 || got["SKILL.md"] != a.Entry.SHA256 || got["scripts/fill.py"] == "" {
		t.Fatalf("manifest = %v", got)
	}
	if f := a.Current.Files[1]; f.Path != "scripts/fill.py" || f.Size != 120 || f.Binary {
		t.Fatalf("file = %+v", f)
	}

	s, err := c.Get(context.Background(), registry.KindSubagent, "devops")
	if err != nil {
		t.Fatal(err)
	}
	if s.Kind != registry.KindSubagent || s.Source != nil || s.Current.SourceCommit != nil || s.Current.Message != nil ||
		!reflect.DeepEqual(s.Current.Fields, map[string]any{"tools": []any{"Read", "Bash"}, "model": "sonnet", "skills": []any{"pdf"}}) {
		t.Fatalf("subagent = %+v, current %+v", s, s.Current)
	}

	missing, err := c.Get(context.Background(), registry.KindSkill, "a b")
	if missing != nil || err != nil {
		t.Fatalf("404 = %v, %v; want nil, nil", missing, err)
	}
	if p := reg.Requests()[2].Path; p != "/api/artifacts/skill/a b" {
		t.Fatalf("path %q", p)
	}
}

func TestVersionManifestOfAPendingVersion(t *testing.T) {
	v := registry.Version{Files: []registry.ManifestFile{{Path: "SKILL.md", SHA256: "a"}, {Path: "x/y", SHA256: "b"}}}
	if got := v.Manifest(); !reflect.DeepEqual(got, map[string]string{"SKILL.md": "a", "x/y": "b"}) {
		t.Fatalf("manifest = %v", got)
	}
}

func TestChecks(t *testing.T) {
	ctx := context.Background()
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.JSON(w, 200, clitest.Fixture(t, "ContentChecks"))
	})
	got, err := newClient(reg).Checks(ctx, registry.KindSubagent, "x", 3)
	if err != nil || got.High != 1 || got.Warnings != 11 || len(got.Findings) != 12 || *got.Findings[0].Line != 7 || got.Findings[1].Line != nil {
		t.Fatalf("%+v %v", got, err)
	}
	if r := reg.Requests()[0]; r.Path != "/api/artifacts/subagent/x/checks" || r.RawQuery != "version=3" {
		t.Fatalf("request %s?%s", r.Path, r.RawQuery)
	}
	reg = clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) { clitest.Fail(w, 404, "not_found", "no route") })
	if got, err := newClient(reg).Checks(ctx, registry.KindSkill, "x", 1); got != nil || err != nil {
		t.Fatalf("404: %+v %v", got, err)
	}
	reg = clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("null")) })
	if got, err := newClient(reg).Checks(ctx, registry.KindSkill, "x", 1); got != nil || err == nil {
		t.Fatalf("null: %+v %v", got, err)
	}
}

func TestClientErrors(t *testing.T) {
	ctx := context.Background()
	answer := func(t *testing.T, h http.HandlerFunc) (*clitest.Registry, error) {
		t.Helper()
		reg := clitest.NewRegistry(t, h)
		_, err := newClient(reg).ListFolders(ctx, "active")
		return reg, err
	}
	asError := func(t *testing.T, err error) *registry.Error {
		t.Helper()
		e, ok := err.(*registry.Error)
		if !ok {
			t.Fatalf("err = %T %v, want *registry.Error", err, err)
		}
		return e
	}

	t.Run("error body", func(t *testing.T) {
		reg, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { clitest.Fail(w, 403, "forbidden", "no") })
		e := asError(t, err)
		if e.Status != 403 || e.Code != "forbidden" || e.Message != "no" || e.Error() != "no" || e.URL != reg.URL {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("the contract's error body", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { clitest.JSON(w, 401, clitest.Fixture(t, "ErrorBody")) })
		if e := asError(t, err); e.Status != 401 || e.Code != "unauthenticated" || e.Message != "invalid token" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("text body", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "bad gateway", http.StatusBadGateway) })
		if e := asError(t, err); e.Status != 502 || e.Code != "http_502" || e.Message != "the registry answered HTTP 502" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("server not reached", func(t *testing.T) {
		reg := clitest.NewRegistry(t, func(http.ResponseWriter, *http.Request) {})
		url := reg.URL
		reg.Close()
		_, err := registry.New(url, "sk_t", userAgent, http.DefaultClient).ListFolders(ctx, "active")
		e := asError(t, err)
		if e.Status != 0 || e.Code != "network_error" || !strings.HasPrefix(e.Message, "cannot reach http://127.0.0.1:") || e.URL != url {
			t.Fatalf("err = %+v", e)
		}
		if strings.Contains(e.Message, "sk_t") {
			t.Fatalf("the token leaked: %q", e.Message)
		}
	})
	t.Run("bad JSON", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) })
		if e := asError(t, err); e.Status != 200 || e.Code != "bad_response" || e.Message != "unexpected response from the registry" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("an answer over 16 MiB", func(t *testing.T) {
		// valid JSON, but bigger than the client reads
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("[" + strings.Repeat(" ", 16<<20) + "]"))
		})
		if e := asError(t, err); e.Status != 200 || e.Code != "bad_response" || e.Message != "the registry's answer exceeds 16777216 bytes" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("an answer of exactly 16 MiB", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("[" + strings.Repeat(" ", 16<<20-2) + "]"))
		})
		if err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("wrong shape", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"slug":"x"}`)) })
		if e := asError(t, err); e.Code != "bad_response" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("redirect not followed", func(t *testing.T) {
		reg, err := answer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "https://r.example/api/folders")
			w.WriteHeader(http.StatusMovedPermanently)
		})
		e := asError(t, err)
		if e.Status != 301 || e.Code != "http_301" || e.Message != "the registry answered HTTP 301 (redirect to https://r.example/api/folders); log in with that URL" {
			t.Fatalf("err = %+v", e)
		}
		if n := len(reg.Requests()); n != 1 {
			t.Fatalf("%d requests, want 1: the redirect was followed", n)
		}
	})
	t.Run("redirect without a location", func(t *testing.T) {
		_, err := answer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusFound) })
		if e := asError(t, err); e.Status != 302 || e.Message != "the registry answered HTTP 302" {
			t.Fatalf("err = %+v", e)
		}
	})
	t.Run("Get passes other errors on", func(t *testing.T) {
		reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) { clitest.Fail(w, 403, "forbidden", "no") })
		a, err := newClient(reg).Get(ctx, registry.KindSkill, "pdf")
		if a != nil || asError(t, err).Status != 403 {
			t.Fatalf("Get = %v, %v", a, err)
		}
	})
	t.Run("Get of a null body", func(t *testing.T) {
		reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("null")) })
		a, err := newClient(reg).Get(ctx, registry.KindSkill, "pdf")
		if a != nil || asError(t, err).Code != "bad_response" {
			t.Fatalf("Get = %v, %v", a, err)
		}
	})
	t.Run("bad base URL", func(t *testing.T) {
		_, err := registry.New("http://[::1", "sk_t", userAgent, http.DefaultClient).ListFolders(ctx, "active")
		if e := asError(t, err); e.Code != "network_error" || !strings.HasPrefix(e.Message, "cannot reach http://[::1: ") {
			t.Fatalf("err = %+v", e)
		}
	})
}

// New does not change the client it is given.
func TestNewCopiesTheHTTPClient(t *testing.T) {
	hc := &http.Client{}
	registry.New("https://r.example", "sk_t", userAgent, hc)
	if hc.CheckRedirect != nil || hc.Jar != nil {
		t.Fatal("New changed the given client")
	}
}

func versionResponse(t *testing.T, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := 200
		if r.Method == http.MethodPost {
			status = 201
		}
		clitest.JSON(w, status, clitest.Fixture(t, name))
	}
}

func TestCreate(t *testing.T) {
	reg := clitest.NewRegistry(t, versionResponse(t, "ArtifactVersionResponse.published"))
	ref := "v1"
	got, err := newClient(reg).Create(context.Background(), registry.KindSkill, registry.CreateInput{
		Slug: "pdf", Folder: "docs", Message: "import from o/r@abc1234",
		Source: &registry.SourceInput{Host: "github.com", Repo: "o/r", Path: "skills/pdf", Ref: &ref, Commit: strings.Repeat("a", 40)},
		Files:  map[string][]byte{"SKILL.md": []byte("md"), "ref/a.md": []byte("a")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != registry.KindSkill || got.Slug != "pdf" || got.Version.State != "published" || *got.Version.Number != 3 {
		t.Fatalf("got %+v", got)
	}
	r := reg.Requests()[0]
	if r.Method != http.MethodPost || r.Path != "/api/artifacts/skill" || !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
		t.Fatalf("request %s %s %q", r.Method, r.Path, r.Header.Get("Content-Type"))
	}
	if r.Header.Get("Authorization") != "Bearer sk_t" || r.Header.Get("Accept") != "application/json" || r.Header.Get("User-Agent") != userAgent {
		t.Fatalf("headers %v", r.Header)
	}
	wantFields := map[string]string{
		"slug": "pdf", "folder": "docs", "message": "import from o/r@abc1234", "sourceHost": "github.com",
		"sourceRepo": "o/r", "sourcePath": "skills/pdf", "sourceRef": "v1", "sourceCommit": strings.Repeat("a", 40),
	}
	if !reflect.DeepEqual(r.Fields, wantFields) {
		t.Errorf("fields %v", r.Fields)
	}
	if string(r.Files["SKILL.md"]) != "md" || string(r.Files["ref/a.md"]) != "a" || len(r.Files) != 2 {
		t.Errorf("files %q", r.Files)
	}
	if r.FileNames["SKILL.md"] != "SKILL.md" || r.FileNames["ref/a.md"] != "a.md" {
		t.Errorf("file names %q", r.FileNames)
	}
}

func TestCreateWithoutFolderSourceOrRef(t *testing.T) {
	reg := clitest.NewRegistry(t, versionResponse(t, "ArtifactVersionResponse.pending"))
	got, err := newClient(reg).Create(context.Background(), registry.KindSubagent, registry.CreateInput{
		Slug: "rev", Message: "m", Files: map[string][]byte{"SUBAGENT.md": []byte("x")},
	})
	if err != nil || got.Version.State != "pending" || got.Version.Number != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	r := reg.Requests()[0]
	if r.Path != "/api/artifacts/subagent" || !reflect.DeepEqual(r.Fields, map[string]string{"slug": "rev", "message": "m"}) {
		t.Fatalf("request %s %v", r.Path, r.Fields)
	}
	reg = clitest.NewRegistry(t, versionResponse(t, "ArtifactVersionResponse.published"))
	if _, err := newClient(reg).Create(context.Background(), registry.KindSkill, registry.CreateInput{
		Slug: "pdf", Message: "m", Source: &registry.SourceInput{Host: "github.com", Repo: "o/r", Path: "", Commit: "c"},
	}); err != nil {
		t.Fatal(err)
	}
	f := reg.Requests()[0].Fields
	if _, ok := f["sourceRef"]; ok || f["sourcePath"] != "" || len(f) != 6 {
		t.Fatalf("fields %v", f)
	}
}

func TestPublish(t *testing.T) {
	reg := clitest.NewRegistry(t, versionResponse(t, "ArtifactVersionResponse.pending"))
	got, err := newClient(reg).Publish(context.Background(), registry.KindSkill, "p f", registry.PublishInput{
		BaseVersion: 0, Message: "update from o/r@abc1234", SourceCommit: strings.Repeat("b", 40),
		Files: map[string][]byte{"SKILL.md": []byte("md")},
	})
	if err != nil || got.Version.State != "pending" {
		t.Fatalf("got %+v, %v", got, err)
	}
	r := reg.Requests()[0]
	if r.Method != http.MethodPut || r.Path != "/api/artifacts/skill/p f" {
		t.Fatalf("request %s %s", r.Method, r.Path)
	}
	want := map[string]string{"baseVersion": "0", "message": "update from o/r@abc1234", "keep": "[]", "sourceCommit": strings.Repeat("b", 40)}
	if !reflect.DeepEqual(r.Fields, want) || string(r.Files["SKILL.md"]) != "md" {
		t.Fatalf("fields %v files %q", r.Fields, r.Files)
	}
	reg = clitest.NewRegistry(t, versionResponse(t, "ArtifactVersionResponse.published"))
	if _, err := newClient(reg).Publish(context.Background(), registry.KindSkill, "pdf", registry.PublishInput{BaseVersion: 2, Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if f := reg.Requests()[0].Fields; !reflect.DeepEqual(f, map[string]string{"baseVersion": "2", "message": "m", "keep": "[]"}) {
		t.Fatalf("fields %v", f)
	}
}

func TestUploadRefusal(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		clitest.Fail(w, 409, "version_conflict", "stale")
	})
	_, err := newClient(reg).Publish(context.Background(), registry.KindSkill, "pdf", registry.PublishInput{BaseVersion: 1})
	var e *registry.Error
	if !errors.As(err, &e) || e.Status != 409 || e.Code != "version_conflict" || e.Message != "stale" {
		t.Fatalf("err = %#v", err)
	}
	reg = clitest.NewRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(201)
		_, _ = w.Write([]byte("null"))
	})
	_, err = newClient(reg).Create(context.Background(), registry.KindSkill, registry.CreateInput{Slug: "pdf"})
	if !errors.As(err, &e) || e.Code != "bad_response" {
		t.Fatalf("null answer: err = %#v", err)
	}
}

func TestVersionAndHistory(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/artifacts/skill/pdf/versions/2":
			clitest.JSON(w, 200, clitest.FixtureList(t, "VersionView.list.history")[0])
		case "/api/artifacts/skill/pdf/history":
			clitest.JSON(w, 200, clitest.FixtureList(t, "VersionView.list.history"))
		case "/api/artifacts/skill/pdf/versions/7":
			clitest.Fail(w, 404, "not_found", "no such version")
		default:
			clitest.Fail(w, 500, "internal", "boom")
		}
	})
	c := newClient(reg)
	ctx := context.Background()
	v, err := c.Version(ctx, registry.KindSkill, "pdf", 2)
	if err != nil || v == nil || *v.Number != 2 || *v.SourceCommit != strings.Repeat("1", 40) {
		t.Fatalf("Version = %+v, %v", v, err)
	}
	if v, err := c.Version(ctx, registry.KindSkill, "pdf", 7); v != nil || err != nil {
		t.Fatalf("missing version = %+v, %v", v, err)
	}
	if _, err := c.Version(ctx, registry.KindSkill, "pdf", 8); err == nil || err.Error() != "boom" {
		t.Fatalf("err = %v", err)
	}
	h, err := c.History(ctx, registry.KindSkill, "pdf")
	if err != nil || len(h) != 2 || *h[1].Number != 1 || h[1].AuthorName != nil || *h[0].AuthorName != "Ann" {
		t.Fatalf("History = %+v, %v", h, err)
	}
}

func TestFile(t *testing.T) {
	reg := clitest.NewRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/api/artifacts/skill/pdf/file" && q.Get("path") == "ref/a b.md" && q.Get("version") == "3":
			_, _ = w.Write([]byte("\x00bytes"))
		case r.URL.Path == "/api/artifacts/skill/pdf/file" && q.Get("path") == "big":
			_, _ = w.Write(make([]byte, 16<<20+1))
		default:
			clitest.Fail(w, 404, "not_found", "no such file")
		}
	})
	c := newClient(reg)
	ctx := context.Background()
	b, err := c.File(ctx, registry.KindSkill, "pdf", "ref/a b.md", 3)
	if err != nil || string(b) != "\x00bytes" {
		t.Fatalf("File = %q, %v", b, err)
	}
	if got := reg.Requests()[0]; got.RawQuery != "path=ref%2Fa+b.md&version=3" || got.Header.Get("Authorization") != "Bearer sk_t" {
		t.Fatalf("request %+v", got)
	}
	var e *registry.Error
	if _, err := c.File(ctx, registry.KindSkill, "pdf", "gone", 3); !errors.As(err, &e) || e.Status != 404 || e.Message != "no such file" {
		t.Fatalf("missing file err = %v", err)
	}
	if _, err := c.File(ctx, registry.KindSkill, "pdf", "big", 3); !errors.As(err, &e) || e.Code != "bad_response" {
		t.Fatalf("oversized file err = %v", err)
	}
}
