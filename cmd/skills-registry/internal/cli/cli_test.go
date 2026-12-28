package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

const usageFirstLine = "usage: skills-registry <command> [options]"

func TestRunPrintsUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"-h"}} {
		env, stdout, stderr := newTestEnv(t, nil)
		if code := Run(context.Background(), args, env); code != 0 {
			t.Fatalf("%v: exit %d", args, code)
		}
		if !strings.HasPrefix(stdout.String(), usageFirstLine+"\n") || stderr.Len() != 0 {
			t.Fatalf("%v: stdout %q, stderr %q", args, stdout, stderr)
		}
	}
}

func TestUsageNamesEveryCommandAndTheEnvironment(t *testing.T) {
	for _, want := range []string{
		"  logout                          forget the saved server and token\n  --version                       print the version\n",
		"  subagent list [--folder <slug>] [--installed] [-g] [-a <agent>]\n",
		"  self-update [--check] [--version <x.y.z>]\n",
		"  subagent uninstall <slug>... [--folder <slug>] [-g] [-a <agent>]...\n                                  remove installed subagents\n\n" +
			"  subagent <agent>: claude-code (the default), opencode, codex or cursor; '*' is all of them\n\n  <source>:",
		"  GITHUB_API_URL                               default https://api.github.com\n  SKILLS_REGISTRY_MAX_TARBALL_BYTES, SKILLS_REGISTRY_MAX_UNPACKED_BYTES  GitHub archive limits",
	} {
		if !strings.Contains(usageText, want) {
			t.Errorf("the usage lacks %q", want)
		}
	}
}

func TestRunUnknownCommand(t *testing.T) {
	env, stdout, stderr := newTestEnv(t, nil)
	if code := Run(context.Background(), []string{"nope"}, env); code != 2 {
		t.Fatalf("exit %d", code)
	}
	lines := strings.SplitN(stderr.String(), "\n", 2)
	if lines[0] != `error: unknown command "nope"` || !strings.HasPrefix(lines[1], usageFirstLine) || stdout.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
}

func TestRunVersion(t *testing.T) {
	env, stdout, _ := newTestEnv(t, nil)
	env.Version = "3.0.0"
	if code := Run(context.Background(), []string{"--version"}, env); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if stdout.String() != "skills-registry 3.0.0\n" {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestVersionAndHelpNeedNoHomeOrCwd(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"--help"}, {"nope"}} {
		env, _, _ := newTestEnv(t, nil)
		env.Home, env.Cwd = "", ""
		want := 0
		if args[0] == "nope" {
			want = 2
		}
		if code := Run(context.Background(), args, env); code != want {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

// withCommand registers a command for one test.
func withCommand(t *testing.T, name string, c command) {
	t.Helper()
	commands[name] = c
	t.Cleanup(func() { delete(commands, name) })
}

func TestRunPassesArgumentsAndTheCode(t *testing.T) {
	var got []string
	withCommand(t, "probe", func(_ context.Context, args []string, env *Env) (int, error) {
		got = args
		_, _ = env.Stdout.Write([]byte("ran\n"))
		return 3, nil
	})
	env, stdout, _ := newTestEnv(t, nil)
	if code := Run(context.Background(), []string{"probe", "a", "--b"}, env); code != 3 {
		t.Fatalf("exit %d", code)
	}
	if strings.Join(got, " ") != "a --b" || stdout.String() != "ran\n" {
		t.Fatalf("args %q, stdout %q", got, stdout)
	}
}

func TestRunTurnsAUsageErrorIntoTwo(t *testing.T) {
	withCommand(t, "probe", func(context.Context, []string, *Env) (int, error) {
		return 0, usage.Errorf("missing argument")
	})
	env, stdout, stderr := newTestEnv(t, nil)
	if code := Run(context.Background(), []string{"probe"}, env); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasPrefix(stderr.String(), "error: missing argument\n"+usageFirstLine) || stdout.Len() != 0 {
		t.Fatalf("stdout %q, stderr %q", stdout, stderr)
	}
}

func TestRunTurnsAnyOtherErrorIntoOneWithASafeMessage(t *testing.T) {
	withCommand(t, "probe", func(context.Context, []string, *Env) (int, error) {
		return 0, errors.New("server said \x1b[2Jno\nmore")
	})
	env, _, stderr := newTestEnv(t, nil)
	if code := Run(context.Background(), []string{"probe"}, env); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if stderr.String() != "error: server said ?[2Jno?more\n" {
		t.Fatalf("stderr %q", stderr)
	}
}
