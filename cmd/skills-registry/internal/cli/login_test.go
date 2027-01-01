package cli

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

// withRegistry points env at a fake registry: every request goes to it whatever the URL's host.
func withRegistry(t *testing.T, env *Env, h http.HandlerFunc) *clitest.Registry {
	t.Helper()
	reg := clitest.NewRegistry(t, h)
	env.HTTP = reg.AnyHostClient()
	return reg
}

func folders(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		clitest.JSON(w, 200, clitest.FixtureList(t, "FolderView.list"))
	}
}

func configFile(env *Env) string {
	return filepath.Join(env.Home, ".config", "skills-registry", "config.json")
}

func TestLogin(t *testing.T) {
	t.Run("checks the token and saves the connection", func(t *testing.T) {
		env, stdout, stderr := newTestEnv(t, nil)
		var prompts []string
		env.ReadSecret = func(prompt string) (string, error) {
			prompts = append(prompts, prompt)
			return " sk_t\n", nil
		}
		reg := withRegistry(t, env, folders(t))
		if code := Run(context.Background(), []string{"login", "https://R.example/"}, env); code != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if len(prompts) != 1 || prompts[0] != "Token: " {
			t.Errorf("prompts %q", prompts)
		}
		reqs := reg.Requests()
		if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/api/folders" || reqs[0].RawQuery != "status=active" ||
			reqs[0].Header.Get("Authorization") != "Bearer sk_t" || reqs[0].Header.Get("User-Agent") != "skills-registry/test" {
			t.Fatalf("requests %+v", reqs)
		}
		if c, err := loadConnection(env); err != nil || *c != (Connection{URL: "https://r.example", Token: "sk_t"}) {
			t.Fatalf("saved %+v, %v", c, err)
		}
		if stdout.String() != "logged in to https://r.example\n" || stderr.Len() != 0 {
			t.Fatalf("stdout %q, stderr %q", stdout, stderr)
		}
	})

	t.Run("refuses a token that is not an API token", func(t *testing.T) {
		env, stdout, stderr := newTestEnv(t, nil)
		env.ReadSecret = func(string) (string, error) { return "oat_x", nil }
		reg := withRegistry(t, env, folders(t))
		if code := Run(context.Background(), []string{"login", "https://r.example"}, env); code != 2 {
			t.Fatalf("exit %d", code)
		}
		if !strings.HasPrefix(stderr.String(), "error: expected an API token (sk_...) from the My agents page\n"+usageFirstLine) || stdout.Len() != 0 {
			t.Fatalf("stdout %q, stderr %q", stdout, stderr)
		}
		if strings.Contains(stderr.String(), "oat_x") {
			t.Fatal("the secret was printed")
		}
		if n := len(reg.Requests()); n != 0 {
			t.Fatalf("%d requests", n)
		}
	})

	t.Run("an empty token", func(t *testing.T) {
		env, _, stderr := newTestEnv(t, nil)
		env.ReadSecret = func(string) (string, error) { return "  \n", nil }
		if code := Run(context.Background(), []string{"login", "https://r.example"}, env); code != 2 {
			t.Fatalf("exit %d", code)
		}
		if !strings.HasPrefix(stderr.String(), "error: no token given\n") {
			t.Fatalf("stderr %q", stderr)
		}
	})

	t.Run("a rejected token saves nothing", func(t *testing.T) {
		env, stdout, stderr := newTestEnv(t, nil)
		env.ReadSecret = func(string) (string, error) { return "sk_old", nil }
		withRegistry(t, env, func(w http.ResponseWriter, _ *http.Request) {
			clitest.Fail(w, 401, "unauthenticated", "invalid token")
		})
		if code := Run(context.Background(), []string{"login", "https://r.example"}, env); code != 1 {
			t.Fatalf("exit %d", code)
		}
		want := "error: invalid token\nhint: run skills-registry login https://r.example again with a token from this server\n"
		if stderr.String() != want || stdout.Len() != 0 {
			t.Fatalf("stdout %q, stderr %q", stdout, stderr)
		}
		if _, err := os.Stat(configFile(env)); !os.IsNotExist(err) {
			t.Fatalf("the config was written: %v", err)
		}
	})

	t.Run("a failed read of the token", func(t *testing.T) {
		env, _, stderr := newTestEnv(t, nil)
		if code := Run(context.Background(), []string{"login", "https://r.example"}, env); code != 1 {
			t.Fatalf("exit %d", code)
		}
		if stderr.String() != "error: newTestEnv: no secret to read\n" {
			t.Fatalf("stderr %q", stderr)
		}
	})

	t.Run("wrong invocations read no token", func(t *testing.T) {
		for _, args := range [][]string{{"login"}, {"login", "ftp://x"}, {"login", "not a url"}, {"login", "https://a", "b"}} {
			env, _, stderr := newTestEnv(t, nil)
			env.ReadSecret = func(string) (string, error) {
				t.Fatalf("%v: the token was read", args)
				return "", nil
			}
			if code := Run(context.Background(), args, env); code != 2 {
				t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
			}
		}
	})
}

func TestLogout(t *testing.T) {
	env, stdout, _ := newTestEnv(t, nil)
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if code := Run(context.Background(), []string{"logout"}, env); code != 0 {
			t.Fatalf("exit %d", code)
		}
	}
	if stdout.String() != "logged out\nnot logged in\n" {
		t.Fatalf("stdout %q", stdout)
	}
	if c, err := loadConnection(env); c != nil || err != nil {
		t.Fatalf("after logout: %+v, %v", c, err)
	}
	if code := Run(context.Background(), []string{"logout", "x"}, env); code != 2 {
		t.Fatalf("logout x: exit %d", code)
	}
	env.Home = ""
	if code := Run(context.Background(), []string{"logout"}, env); code != 1 {
		t.Fatalf("logout without a home: exit %d", code)
	}
}
