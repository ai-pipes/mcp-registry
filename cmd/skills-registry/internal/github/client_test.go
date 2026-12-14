package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

const (
	sha       = "c0ffee0000000000000000000000000000000000"
	userAgent = "skills-registry/3.0.0"
)

func TestResolveCommit(t *testing.T) {
	ctx := context.Background()

	t.Run("the default branch, with the token", func(t *testing.T) {
		g := clitest.NewGitHub(t)
		g.AddRepo("o/r", "main")
		g.AddCommit("o/r", "main", sha, nil)
		got, err := NewClient(g.URL+"/", "gh_t", userAgent, g.Client()).ResolveCommit(ctx, "o/r", nil)
		if err != nil || got != sha {
			t.Fatalf("ResolveCommit = %q, %v", got, err)
		}
		reqs := g.Requests()
		if len(reqs) != 2 || reqs[0].Path != "/repos/o/r" || reqs[1].Path != "/repos/o/r/commits/main" {
			t.Fatalf("requests = %+v", reqs)
		}
		for i, r := range reqs {
			if v := r.Header.Values("Authorization"); len(v) != 1 || v[0] != "Bearer gh_t" {
				t.Errorf("request %d Authorization = %q", i, v)
			}
			if v := r.Header.Get("X-GitHub-Api-Version"); v != "2022-11-28" {
				t.Errorf("request %d X-GitHub-Api-Version = %q", i, v)
			}
			if v := r.Header.Get("User-Agent"); v != userAgent {
				t.Errorf("request %d User-Agent = %q", i, v)
			}
		}
		if v := reqs[0].Header.Get("Accept"); v != "application/vnd.github+json" {
			t.Errorf("Accept = %q", v)
		}
		if v := reqs[1].Header.Get("Accept"); v != "application/vnd.github.sha" {
			t.Errorf("Accept = %q", v)
		}
	})

	t.Run("a ref, anonymous", func(t *testing.T) {
		g := clitest.NewGitHub(t)
		g.AddRepo("o/r", "main")
		g.AddCommit("o/r", "feature/x y", sha, nil)
		got, err := NewClient(g.URL, "", userAgent, g.Client()).ResolveCommit(ctx, "o/r", ptr("feature/x y"))
		if err != nil || got != sha {
			t.Fatalf("ResolveCommit = %q, %v", got, err)
		}
		reqs := g.Requests()
		if len(reqs) != 1 || reqs[0].Path != "/repos/o/r/commits/feature/x y" {
			t.Fatalf("requests = %+v", reqs)
		}
		if _, ok := reqs[0].Header["Authorization"]; ok {
			t.Error("Authorization sent without a token")
		}
	})

	t.Run("not found", func(t *testing.T) {
		g := clitest.NewGitHub(t)
		g.AddRepo("o/r", "main")
		c := NewClient(g.URL, "", userAgent, g.Client())
		if _, err := c.ResolveCommit(ctx, "o/r", nil); err == nil || err.Error() != "repository or ref not found: o/r@main" {
			t.Fatalf("err = %v", err)
		}
		if _, err := c.ResolveCommit(ctx, "no/body", nil); err == nil || err.Error() != "repository or ref not found: no/body" {
			t.Fatalf("err = %v", err)
		}
	})

	answer := func(t *testing.T, h http.HandlerFunc, ref *string) error {
		t.Helper()
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		_, err := NewClient(srv.URL, "gh_t", userAgent, srv.Client()).ResolveCommit(ctx, "o/r", ref)
		return err
	}
	main := ptr("main")
	failures := []struct {
		name string
		h    http.HandlerFunc
		ref  *string
		want string
	}{
		{"rate limit 403", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(403)
		}, main, "GitHub rate limit; set GITHUB_TOKEN"},
		{"rate limit 429", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(429)
		}, nil, "GitHub rate limit; set GITHUB_TOKEN"},
		{"403 with requests left", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }, main, "GitHub answered HTTP 403 for o/r@main"},
		{"401", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }, main, "GitHub rejected GITHUB_TOKEN"},
		{"500", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }, main, "GitHub answered HTTP 500 for o/r@main"},
		{"not a sha", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("not-a-sha")) }, main, "unexpected GitHub answer for o/r@main"},
		{"an upper-case sha", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(strings.ToUpper(sha))) }, main, "unexpected GitHub answer for o/r@main"},
		{"a huge answer", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(sha + strings.Repeat(" ", 1<<20))) }, main, "unexpected GitHub answer for o/r@main"},
		{"no default branch", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }, nil, "unexpected GitHub answer for o/r"},
		{"an empty default branch", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"default_branch":""}`)) }, nil, "unexpected GitHub answer for o/r"},
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`<html>`)) }, nil, "unexpected GitHub answer for o/r"},
	}
	for _, f := range failures {
		t.Run(f.name, func(t *testing.T) {
			if err := answer(t, f.h, f.ref); err == nil || err.Error() != f.want {
				t.Fatalf("err = %v, want %q", err, f.want)
			}
		})
	}
	t.Run("a sha with a trailing newline", func(t *testing.T) {
		if err := answer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(sha + "\n")) }, main); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		_, err := NewClient(srv.URL, "gh_t", userAgent, http.DefaultClient).ResolveCommit(ctx, "o/r", main)
		if err == nil || !strings.HasPrefix(err.Error(), "cannot reach GitHub: ") || strings.Contains(err.Error(), "gh_t") {
			t.Fatalf("err = %v", err)
		}
		_, err = NewClient("http://[::1", "", userAgent, http.DefaultClient).ResolveCommit(ctx, "o/r", main)
		if err == nil || !strings.HasPrefix(err.Error(), "cannot reach GitHub: ") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestTarballGoesThroughCodeloadWithoutTheToken(t *testing.T) {
	g := clitest.NewGitHub(t)
	g.AddRepo("o/r", "main")
	tgz := clitest.Tarball(t, "o-r-c0ffee", map[string]string{"SKILL.md": "x"})
	g.AddCommit("o/r", "main", sha, tgz)
	body, err := NewClient(g.URL, "gh_t", userAgent, g.Client()).tarball(context.Background(), "o/r", sha)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	_ = body.Close()
	if string(got) != string(tgz) {
		t.Fatal("the tarball is not codeload's")
	}
	api, codeload := g.Requests(), g.CodeloadRequests()
	if len(api) != 1 || api[0].Path != "/repos/o/r/tarball/"+sha || api[0].Header.Get("Authorization") != "Bearer gh_t" {
		t.Fatalf("API requests = %+v", api)
	}
	if len(codeload) != 1 || codeload[0].Path != "/o/r/legacy.tar.gz/"+sha {
		t.Fatalf("codeload requests = %+v", codeload)
	}
	if v, ok := codeload[0].Header["Authorization"]; ok {
		t.Fatalf("the token went to codeload: %q", v)
	}
	if v := codeload[0].Header.Get("User-Agent"); v != userAgent {
		t.Errorf("codeload User-Agent = %q", v)
	}
}

func TestRedirectWithinTheAPIKeepsTheToken(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.URL.Path == "/repos/o/r/commits/main" {
			http.Redirect(w, r, "/repos/o/r/commits/moved", http.StatusMovedPermanently)
			return
		}
		_, _ = w.Write([]byte(sha))
	}))
	t.Cleanup(srv.Close)
	hc := srv.Client()
	if _, err := NewClient(srv.URL, "gh_t", userAgent, hc).ResolveCommit(context.Background(), "o/r", ptr("main")); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 2 || auth[0] != "Bearer gh_t" || auth[1] != "Bearer gh_t" {
		t.Fatalf("Authorization = %q", auth)
	}
	if hc.CheckRedirect != nil {
		t.Fatal("NewClient changed the given client")
	}
}

func TestTarballFailures(t *testing.T) {
	g := clitest.NewGitHub(t)
	g.AddRepo("o/r", "main")
	_, err := NewClient(g.URL, "", userAgent, g.Client()).tarball(context.Background(), "o/r", sha)
	if err == nil || err.Error() != "repository or ref not found: o/r@"+sha {
		t.Fatalf("err = %v", err)
	}
}

func TestRedirectLoopStops(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, err := NewClient(srv.URL, "", userAgent, srv.Client()).ResolveCommit(context.Background(), "o/r", ptr("main"))
	if err == nil || err.Error() != "cannot reach GitHub: stopped after 10 redirects" {
		t.Fatalf("err = %v", err)
	}
}
