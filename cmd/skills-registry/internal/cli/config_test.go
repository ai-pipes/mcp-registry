package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

// tsConfig is the config file exactly as the TypeScript CLI wrote it
// (JSON.stringify({url, token}, null, 2) + "\n").
const tsConfig = "{\n  \"url\": \"https://r.example\",\n  \"token\": \"sk_t\"\n}\n"

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestReadsConfigWrittenByTheTypeScriptCLI(t *testing.T) {
	xdg := t.TempDir()
	env, _, _ := newTestEnv(t, map[string]string{"XDG_CONFIG_HOME": xdg})
	dir := filepath.Join(xdg, "skills-registry")
	path := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // G301: the loose mode the test tightens, in a test's temporary directory
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(tsConfig), 0o644); err != nil { //nolint:gosec // G306: the loose mode is what the test tightens
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // G302: the loose mode the test tightens, in a test's temporary directory
		t.Fatal(err)
	}
	c, err := loadConnection(env)
	if err != nil || c == nil || *c != (Connection{URL: "https://r.example", Token: "sk_t"}) {
		t.Fatalf("loadConnection = %+v, %v", c, err)
	}
	if err := saveConnection(env, *c); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path) //nolint:gosec // G304: a test's temporary file
	if err != nil || string(b) != tsConfig {
		t.Fatalf("saved %q, %v; want the TypeScript CLI's bytes", b, err)
	}
	if m := mode(t, dir); m != 0o700 {
		t.Errorf("directory mode %o", m)
	}
	if m := mode(t, path); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
}

func TestSaveConnectionWritesNoHTMLEscapes(t *testing.T) {
	env, _, _ := newTestEnv(t, nil)
	if err := saveConnection(env, Connection{URL: "https://r.example/?a=1&b=<2>", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(env.Home, ".config", "skills-registry", "config.json"))
	if err != nil || string(b) != "{\n  \"url\": \"https://r.example/?a=1&b=<2>\",\n  \"token\": \"sk_t\"\n}\n" {
		t.Fatalf("saved %q, %v", b, err)
	}
}

func TestLoadConnection(t *testing.T) {
	conn := Connection{URL: "https://skills.example", Token: "sk_secret"}

	t.Run("saved under ~/.config without XDG_CONFIG_HOME, and loaded back", func(t *testing.T) {
		env, _, _ := newTestEnv(t, nil)
		if err := saveConnection(env, conn); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(env.Home, ".config", "skills-registry")
		if m := mode(t, dir); m != 0o700 {
			t.Errorf("directory mode %o", m)
		}
		if m := mode(t, filepath.Join(dir, "config.json")); m != 0o600 {
			t.Errorf("file mode %o", m)
		}
		if c, err := loadConnection(env); err != nil || c == nil || *c != conn {
			t.Fatalf("loadConnection = %+v, %v", c, err)
		}
	})

	t.Run("both variables win over the file", func(t *testing.T) {
		env, _, _ := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://ci.example", "SKILLS_REGISTRY_TOKEN": "sk_ci"})
		if err := saveConnection(env, conn); err != nil {
			t.Fatal(err)
		}
		if c, err := loadConnection(env); err != nil || *c != (Connection{URL: "https://ci.example", Token: "sk_ci"}) {
			t.Fatalf("loadConnection = %+v, %v", c, err)
		}
	})

	t.Run("one variable alone is a usage error", func(t *testing.T) {
		for _, name := range []string{"SKILLS_REGISTRY_URL", "SKILLS_REGISTRY_TOKEN"} {
			env, _, _ := newTestEnv(t, map[string]string{name: "x"})
			if err := saveConnection(env, conn); err != nil {
				t.Fatal(err)
			}
			_, err := loadConnection(env)
			var u *usage.Error
			if !errors.As(err, &u) || u.Msg != "set both SKILLS_REGISTRY_URL and SKILLS_REGISTRY_TOKEN, or neither" {
				t.Fatalf("%s: err = %v", name, err)
			}
		}
	})

	t.Run("no file", func(t *testing.T) {
		env, _, _ := newTestEnv(t, nil)
		if c, err := loadConnection(env); c != nil || err != nil {
			t.Fatalf("loadConnection = %+v, %v", c, err)
		}
		_, err := requireConnection(env)
		var u *usage.Error
		if !errors.As(err, &u) || u.Msg != "not logged in: run skills-registry login <url>" {
			t.Fatalf("requireConnection err = %v", err)
		}
	})

	t.Run("invalid files", func(t *testing.T) {
		for _, text := range []string{"{", `{"url":1,"token":"sk_t"}`, `{"url":"https://r.example"}`, `{"token":"sk_t"}`, `[]`, `null`, `{"URL":"https://r.example","Token":"sk_t"}`, `{"Url":"https://r.example","token":"sk_t"}`, `{"url":null,"token":"sk_t"}`} {
			env, _, _ := newTestEnv(t, nil)
			dir := filepath.Join(env.Home, ".config", "skills-registry")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "config.json")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := loadConnection(env)
			if err == nil || err.Error() != "invalid config file "+path+"; run login again" {
				t.Fatalf("%s: err = %v", text, err)
			}
		}
	})

	t.Run("an unreadable file is an error", func(t *testing.T) {
		env, _, _ := newTestEnv(t, nil)
		// a directory in place of the file
		if err := os.MkdirAll(filepath.Join(env.Home, ".config", "skills-registry", "config.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if c, err := loadConnection(env); c != nil || err == nil {
			t.Fatalf("loadConnection = %+v, %v", c, err)
		}
	})

	t.Run("no home", func(t *testing.T) {
		env, _, _ := newTestEnv(t, nil)
		env.Home = ""
		if _, err := loadConnection(env); err == nil || err.Error() != "cannot find the home directory (set HOME)" {
			t.Fatalf("err = %v", err)
		}
		if err := saveConnection(env, conn); err == nil {
			t.Fatal("saveConnection without a home must fail")
		}
		if _, err := deleteConnection(env); err == nil {
			t.Fatal("deleteConnection without a home must fail")
		}
	})
}

func TestDeleteConnection(t *testing.T) {
	env, _, _ := newTestEnv(t, nil)
	if ok, err := deleteConnection(env); ok || err != nil {
		t.Fatalf("delete without a file = %v, %v", ok, err)
	}
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_t"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := deleteConnection(env); !ok || err != nil {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if c, err := loadConnection(env); c != nil || err != nil {
		t.Fatalf("after delete: %+v, %v", c, err)
	}
}

func TestNormalizeServerURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://R.example/":         "https://r.example",
		"https://r.example:443/x//":  "https://r.example/x",
		"http://r.example:3000/":     "http://r.example:3000",
		"http://r.example:80":        "http://r.example",
		"HTTPS://r.example:8443/a/b": "https://r.example:8443/a/b",
		"http://[::1]:3000/":         "http://[::1]:3000",
	} {
		if got, err := normalizeServerURL(raw); err != nil || got != want {
			t.Errorf("normalizeServerURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for raw, want := range map[string]string{
		"ftp://x":        `invalid server URL "ftp://x": use http:// or https://`,
		"localhost:3000": `invalid server URL "localhost:3000": use http:// or https://`,
		"::":             `invalid server URL "::"`,
		"r.example":      `invalid server URL "r.example"`,
		"not a url":      `invalid server URL "not a url"`,
		"https://":       `invalid server URL "https://"`,
		"":               `invalid server URL ""`,
	} {
		_, err := normalizeServerURL(raw)
		var u *usage.Error
		if !errors.As(err, &u) || u.Msg != want {
			t.Errorf("normalizeServerURL(%q) err = %v; want usage %q", raw, err, want)
		}
	}
}

// The config is replaced through a temporary file renamed into place: the token is never written
// into an existing file (which may be looser than 0600, or linked elsewhere), and nothing else is
// left in the directory.
func TestSaveConnectionReplacesTheFileAtomically(t *testing.T) {
	env, _, _ := newTestEnv(t, nil)
	if err := saveConnection(env, Connection{URL: "https://old.example", Token: "sk_old"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(env.Home, ".config", "skills-registry")
	path := filepath.Join(dir, "config.json")
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Link(path, other); err != nil {
		t.Skip("no hard links here:", err)
	}
	if err := saveConnection(env, Connection{URL: "https://r.example", Token: "sk_new"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(other); strings.Contains(string(b), "sk_new") { //nolint:gosec // G304: a test's temporary file
		t.Fatalf("the new token was written into the existing file: %q", b)
	}
	if list, _ := os.ReadDir(dir); len(list) != 1 || list[0].Name() != "config.json" {
		t.Fatalf("directory holds %v", list)
	}
	if m := mode(t, path); m != 0o600 {
		t.Errorf("file mode %o", m)
	}
}
