package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"runtime"
	"testing"
)

// newTestEnv is an Env that touches nothing real: home and cwd are two fresh temporary
// directories, the environment is vars, the HTTP client refuses every request (a test that talks
// to a fake sets env.HTTP itself) and there is no secret to read.
func newTestEnv(t *testing.T, vars map[string]string) (env *Env, stdout, stderr *bytes.Buffer) {
	t.Helper()
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	env = &Env{
		Stdout: stdout,
		Stderr: stderr,
		ReadSecret: func(string) (string, error) {
			return "", errors.New("newTestEnv: no secret to read")
		},
		Getenv:  func(key string) string { return vars[key] },
		Home:    t.TempDir(),
		Cwd:     t.TempDir(),
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		TempDir: t.TempDir(),
		HTTP:    &http.Client{Transport: refuseNetwork{}},
		Version: "test",
		Executable: func() (string, error) {
			return "", errors.New("newTestEnv: no executable")
		},
	}
	return env, stdout, stderr
}

// refuseNetwork fails every request: unit tests touch no network.
type refuseNetwork struct{}

func (refuseNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("newTestEnv: no network in unit tests (" + r.URL.String() + ")")
}

func TestNewTestEnvTouchesNothingReal(t *testing.T) {
	env, _, _ := newTestEnv(t, map[string]string{"A": "1"})
	if env.Getenv("A") != "1" || env.Getenv("HOME") != "" {
		t.Fatal("Getenv must read only the given variables")
	}
	if home, _ := os.UserHomeDir(); env.Home == home || env.Home == env.Cwd {
		t.Fatalf("Home %q and Cwd %q must be two fresh directories", env.Home, env.Cwd)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://example.com", nil)
	if resp, err := env.HTTP.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the HTTP client must refuse every request")
	}
	if _, err := env.ReadSecret("token: "); err == nil {
		t.Fatal("ReadSecret must fail")
	}
}

// main leaves Home or Cwd empty when the process cannot tell them; only a command that needs one
// fails, through homeDir or workDir.
func TestHomeAndWorkDirFailOnlyWhenAsked(t *testing.T) {
	env, _, _ := newTestEnv(t, nil)
	if h, err := env.homeDir(); err != nil || h != env.Home {
		t.Fatalf("homeDir = %q, %v", h, err)
	}
	if c, err := env.workDir(); err != nil || c != env.Cwd {
		t.Fatalf("workDir = %q, %v", c, err)
	}
	env.Home, env.Cwd = "", ""
	if _, err := env.homeDir(); err == nil || err.Error() != "cannot find the home directory (set HOME)" {
		t.Fatalf("homeDir err = %v", err)
	}
	if _, err := env.workDir(); err == nil || err.Error() != "cannot find the current directory" {
		t.Fatalf("workDir err = %v", err)
	}
}
