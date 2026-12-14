package registry_test

import (
	"context"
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
		clitest.JSON(w, 200, clitest.FixtureList(t, "ArtifactSummary.list.skills"))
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
	if reqs[1].Path != "/api/artifacts/subagent" || reqs[1].RawQuery != "" {
		t.Errorf("second request %s?%s", reqs[1].Path, reqs[1].RawQuery)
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
