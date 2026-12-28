# skills-registry: the client CLI

Imports skills from GitHub and installs skills and subagents for coding agents. It talks to the server only over REST with an `sk_` token and links nothing of `internal/` or `ee/` (checked on the binary for all platforms).

- `main.go` is the only place with process state (stdio, environment, directories, signals, terminal, HTTP client); it builds a `cli.Env`. Tests use `newTestEnv`: temporary directories, no network.
- Every package under `internal/` needs 85 % coverage; a new one is listed in `GatedCLIPackages`. `kit` is the leaf all may import: use its write policy (temporary file, then rename) and its JSON encoding instead of a private copy.
- **Stable surface:** commands, options, exit codes (0, 1 failed, 2 wrong invocation, 130 interrupted), `config.json` and the `.skills-registry.json` markers, which are the formats of the earlier TypeScript CLI. A 3.x CLI must work with any 3.x server, so a REST route it uses may not change incompatibly.
- Every string from the server or GitHub goes through `safe` before the terminal; `visible` shows hidden characters. Content checks print to stderr and never change the exit code.
- The token goes only to the registry and `GITHUB_TOKEN` only to GitHub; no redirect is followed with the token. A recorded `source.repo` is untrusted: it passes the rules of a user-named source before it enters an API path.
- Only files the CLI installed (ownership marker) are overwritten or removed.
- OpenCode subagents: the rendered `permission` map only narrows. An agent's `allow` there would skip the user's own confirmation, so only the read-only skill tools get it; a tool without an equivalent refuses the install.
- Codex subagents: Codex ignores a sandbox, approvals and MCP servers in an agent's file, so restricted tools are refused rather than dropped. `'*'` is older than this target, so what Codex refuses, and a foreign file (Codex's own import of Claude Code agents writes them), is a warning there, also with `--force`: nobody's script begins to fail.
- Cursor subagents: Cursor reads the frontmatter line by line, not as YAML, and shows a list of tools to the model without keeping to it, so restricted tools are refused as for Codex. It is as late under `'*'` as Codex.
- Ctrl-C cancels the context: exit 130, no per-item errors, no temporary files left.
- `self-update` never crosses the major version, verifies `SHA256SUMS`, and nothing checks for updates on its own. It shares `SKILLS_REGISTRY_CLI_BASE_URL` (tests only) with `scripts/install-cli.*`.
- Fixtures of `internal/clitest` are checked against `compat/schemas` from the server's side.
