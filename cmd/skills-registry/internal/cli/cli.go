// Package cli is the client CLI skills-registry: the dispatcher, the argument parser and the
// commands. It talks to the registry only over REST and touches the outside world only through
// Env.
package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/usage"
)

const subagentUsage = `  subagent list [--folder <slug>] [--installed] [-g] [-a <agent>]
                                  list active subagents, or the installed ones with their state
  subagent install <slug>... [--folder <slug>] [-g] [-a <agent>]... [--mcp-server <name>] [--force] [--yes]
                                  install subagents for Claude Code (.claude/agents), OpenCode (.opencode/agents),
                                  Codex (.codex/agents) or Cursor (.cursor/agents)
  subagent update [<slug>...] [-g] [-a <agent>]... [--yes]
                                  update installed subagents; --yes accepts changed tools
  subagent uninstall <slug>... [--folder <slug>] [-g] [-a <agent>]...
                                  remove installed subagents

  subagent <agent>: claude-code (the default), opencode, codex or cursor; '*' is all of them`

const usageText = `usage: skills-registry <command> [options]

  login <url>                     save the server and an API token (read from stdin)
  logout                          forget the saved server and token
  --version                       print the version
  list [--folder <slug>]          list active skills
  search <query> [--folder <slug>]
                                  search active skills
  import <source> [--skill <name>]... [--folder <slug>] [--ref <ref>] [--dry-run]
                                  import skills from a public GitHub repository
  update <slug> [<source>] [--dry-run]
                                  update an imported skill from its GitHub source
  install <slug>[@<version>]... [-g] [-a <agent>]... [--copy] [--dir <path>] [--force]
                                  install skills for coding agents
  uninstall <slug>... [-g] [-a <agent>]... [--dir <path>]
                                  remove installed skills
  self-update [--check] [--version <x.y.z>]
                                  replace this binary with the newest release of its major
                                  (or exactly --version); --check only reports and exits 3
                                  when an update is available

` + subagentUsage + `

  <source>: owner/repo or https://github.com/owner/repo[/tree/<ref>/<path>]

environment:
  SKILLS_REGISTRY_URL, SKILLS_REGISTRY_TOKEN   override the saved login
  GITHUB_TOKEN                                 GitHub API token (optional)
  GITHUB_API_URL                               default https://api.github.com
  SKILLS_REGISTRY_MAX_TARBALL_BYTES, SKILLS_REGISTRY_MAX_UNPACKED_BYTES  GitHub archive limits`

// command runs one subcommand: (exit code, nil), or an error that Run turns into a code.
type command func(ctx context.Context, args []string, env *Env) (int, error)

// commands are the subcommands by name.
var commands = map[string]command{
	"login":  loginCmd,
	"logout": logoutCmd,
	"list":   listCmd,
	"search": searchCmd,
	"import": importCmd,
	"update": updateCmd,

	"install":   installCmd,
	"uninstall": uninstallCmd,
	"subagent":  subagentCmd,

	"self-update": selfUpdateCmd,
}

// exitInterrupted is 128 + SIGINT, as a shell reports an interrupted program.
const exitInterrupted = 130

// Run runs one invocation. Exit codes: 0 success, 1 the operation failed, 2 wrong invocation, 3
// an update is available (self-update --check), 130 interrupted (ctx cancelled).
func Run(ctx context.Context, args []string, env *Env) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, _ = fmt.Fprintln(env.Stdout, usageText)
		return 0
	}
	if args[0] == "--version" {
		_, _ = fmt.Fprintf(env.Stdout, "skills-registry %s\n", env.Version)
		return 0
	}
	run, ok := commands[args[0]]
	if !ok {
		return report(env, usage.Errorf("unknown command \"%s\"", args[0]))
	}
	code, err := run(ctx, args[1:], env)
	if ctx.Err() != nil {
		// Ctrl-C (main cancels ctx): stop as TS did under Node's default SIGINT, without reporting
		// what the cancellation broke.
		return exitInterrupted
	}
	if err != nil {
		return report(env, err)
	}
	return code
}

// report prints a command's error and gives its exit code: a usage error with the usage (2), any
// other error made terminal-safe, since it may carry server or GitHub text (1). A registry's 401
// (an old or revoked token, e.g. after the cutover) adds a hint to log in again to that server.
func report(env *Env, err error) int {
	var u *usage.Error
	if errors.As(err, &u) {
		_, _ = fmt.Fprintf(env.Stderr, "error: %s\n%s\n", u.Msg, usageText)
		return 2
	}
	_, _ = fmt.Fprintf(env.Stderr, "error: %s\n", safe(err.Error()))
	loginHint(env, err)
	return 1
}
