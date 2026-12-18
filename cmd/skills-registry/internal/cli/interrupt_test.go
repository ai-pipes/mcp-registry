package cli

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

// main cancels the context on Ctrl-C. Whatever the command, Run then exits 130 (128 + SIGINT, as
// TS under Node's default SIGINT did) and prints nothing about the cancellation: no per-target
// "context canceled", no "invalid tarball".
func TestCtrlCExits130WithoutPerTargetErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
	}{
		{"install", []string{"install", "x", "y", "z"}},
		{"list", []string{"list"}},
		{"update", []string{"update", "pdf"}},
		{"import of several skills", []string{"import", "o/r", "--skill", "pdf", "--skill", "mcp-builder"}},
		{"subagent install", []string{"subagent", "install", "a", "b", "-a", "claude-code"}},
		{"subagent list", []string{"subagent", "list"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, stdout, stderr := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://r.example", "SKILLS_REGISTRY_TOKEN": "sk_t"})
			ctx, cancel := context.WithCancel(context.Background())
			var requests atomic.Int32
			withRegistry(t, env, func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				cancel() // Ctrl-C while the first request is in flight
				clitest.Fail(w, 404, "not_found", "gone")
			})
			if code := Run(ctx, c.args, env); code != 130 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if strings.Contains(stderr.String(), "error:") || strings.Contains(stderr.String(), "canceled") {
				t.Errorf("stderr %q", stderr)
			}
			if n := requests.Load(); n > 1 {
				t.Errorf("%d registry requests after Ctrl-C, want the loop to stop", n)
			}
		})
	}
}

// A download cut short by Ctrl-C exits 130 and leaves no temporary file in Env.TempDir.
func TestCtrlCDuringATarballDownload(t *testing.T) {
	env, _, _, stdout, stderr := importEnv(t, importRegistry{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	base := env.HTTP.Transport
	env.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res, err := base.RoundTrip(r)
		if err == nil && strings.Contains(r.URL.Path, "/legacy.tar.gz/") {
			res.Body = &cancelOnRead{ReadCloser: res.Body, cancel: cancel}
		}
		return res, err
	})}
	if code := Run(ctx, []string{"import", "o/r", "--skill", "pdf"}, env); code != 130 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q", stderr)
	}
	if left, _ := filepath.Glob(filepath.Join(env.TempDir, "*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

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

// A refusal that arrives together with Ctrl-C is not reported either: the transport here ignores
// the cancellation, as a real one does when the answer is already there.
func TestCtrlCTogetherWithARefusal(t *testing.T) {
	for _, args := range [][]string{{"install", "x", "y"}, {"update", "pdf"}, {"subagent", "install", "a", "b", "-a", "claude-code"}} {
		env, stdout, stderr := newTestEnv(t, map[string]string{"SKILLS_REGISTRY_URL": "https://r.example", "SKILLS_REGISTRY_TOKEN": "sk_t"})
		ctx, cancel := context.WithCancel(context.Background())
		env.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			cancel()
			body := `{"error":{"code":"not_found","message":"gone"}}`
			return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if code := Run(ctx, args, env); code != 130 || stderr.Len() != 0 {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}
